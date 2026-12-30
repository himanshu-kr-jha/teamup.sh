package mailimport

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailhost"
)

// A file brought in (mail stage 10, slice 10c): an .mbox (mboxrd or mboxo),
// Google Takeout's archive, a .zip of .eml files, or a .zip TeamUp's own
// export made. It is read from the bucket as a stream with limits, one
// message at a time, and every message ends in the same writer as any other
// source. Nothing in a file is executed or opened as anything but mail.

// ImportedFiles is the folder files' mail goes under, unless the file says
// where each message goes (Takeout's labels, TeamUp's own manifest).
const ImportedFiles = "Imported files"

// errZipBomb is an entry that holds more than it declared.
var errZipBomb = errors.New("mailimport: a zip entry is larger than it declared")

// errTooManyMessages is a file past maxFileMessages.
var errTooManyMessages = errors.New("mailimport: the file holds too many messages")

// errBadManifest is a manifest.json TeamUp cannot use.
var errBadManifest = errors.New("mailimport: the manifest is not one TeamUp wrote")

// maxFileMessages is MaxFileMessages, a variable so a test can lower it.
var maxFileMessages = MaxFileMessages

// maxFileFolders is the most folders one file makes.
var maxFileFolders = 10_000

const (
	// maxZipDirectory and maxZipEntries bound a zip's central directory,
	// read from its end record before the directory is parsed: a million
	// .eml files take about 100 MB of it.
	maxZipDirectory = 256 << 20
	maxZipEntries   = MaxFileMessages + 1<<16
	// manifestMaxBytes is the largest manifest.json read or written, about
	// 400,000 messages (the owner's decision of 30 December 2026); a larger
	// manifest is split into parts of at most this size. Each is decoded as
	// a stream into an index a few times its size at most.
	manifestMaxBytes = 64 << 20
	// maxManifestParts is the most parts of a manifest read, and their
	// sum is at most that many times the cap: about 1,600,000 messages,
	// past the 1,000,000 a file may hold.
	maxManifestParts = 4
	// maxManifestFolders and maxManifestKeywords are the most one message
	// of a manifest is put in, and carries.
	maxManifestFolders  = 64
	maxManifestKeywords = 32
)

// fileEntry is one thing to read in a file: an mbox, or the .eml files of
// one directory.
type fileEntry struct {
	// name is its name in the report: the path in a zip, the directory of
	// its .eml files, or the file's name.
	name string
	kind string // "mbox" or "eml"
	zf   *zip.File
	// emls are a directory's .eml entries, in order.
	emls []*zip.File
	// plain is the folder its messages go to when nothing says otherwise.
	plain []string
	// raw is a file that is not a zip: the whole object is the mbox or the
	// one message.
	raw bool
}

// fileRun is what one run over a file keeps.
type fileRun struct {
	have     []mailhost.Folder
	loaded   bool
	ids      map[string]string
	manifest *manifestIndex
	// made counts the folders this run made, against maxFileFolders.
	made int
}

// A file's folder, made when it is first needed.
type fileTarget struct {
	role string
	// under names a role folder the path goes below (a manifest's
	// "Archive/2024").
	under string
	path  []string
}

// cursor is the entry's row in mail_import_folders, named by its kind so an
// mbox "x.mbox" and a directory "x.mbox/" keep their own.
func (e fileEntry) cursor() string { return e.kind + ":" + e.name }

func (t fileTarget) key() string {
	return t.role + "\x00" + t.under + "\x00" + strings.Join(t.path, "\x00")
}

func notArchive() error { return &sourceError{state: StateFailed, sentence: SentenceNotAnArchive} }

func tooManyMessages() error {
	return &sourceError{state: StateFailed, sentence: SentenceTooManyMessages}
}

// archiveErr turns what a damaged or lying archive does to a reader into
// the sentence; anything else (a connection to storage) is tried again.
func archiveErr(err error) error {
	var corrupt flate.CorruptInputError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errZipBomb), errors.Is(err, zip.ErrFormat), errors.Is(err, zip.ErrChecksum),
		errors.Is(err, zip.ErrAlgorithm), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, errNotMbox),
		errors.As(err, &corrupt):
		return notArchive()
	}
	return err
}

// boundedReader reads no more than an entry declared; one byte more is a
// zip bomb.
type boundedReader struct {
	r    io.Reader
	left int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.left <= 0 {
		var one [1]byte
		n, err := b.r.Read(one[:])
		if n > 0 {
			return 0, errZipBomb
		}
		if err == nil {
			err = io.ErrNoProgress
		}
		return 0, err
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// runFile reads the import's staged file to its end, from the cursors.
func (s *Service) runFile(ctx context.Context, r *run) error {
	if s.staging == nil || r.uploadKey == "" {
		return &sourceError{state: StateFailed, sentence: SentenceFileExpired}
	}
	f, err := s.staging.OpenMailImportFile(ctx, r.uploadKey)
	if errors.Is(err, files.ErrStoredFileMissing) {
		return &sourceError{state: StateFailed, sentence: SentenceFileExpired}
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	entries, manifest, err := s.planFile(f, r)
	if err != nil {
		return err
	}
	// The screen measures the copy against the mail inside, which a .zip
	// holds packed: the estimate becomes what its mail entries expand to.
	if _, err := s.db.Exec(ctx, `UPDATE mail_imports SET estimate_bytes = $2 WHERE id = $1`, r.id, mailBytes(f, entries)); err != nil {
		return err
	}
	fr := &fileRun{ids: map[string]string{}, manifest: manifest}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch e.kind {
		case "mbox":
			err = s.readMbox(ctx, r, fr, f, e)
		default:
			err = s.readEML(ctx, r, fr, f, e)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// mailBytes is how much mail the entries hold, as they expand.
func mailBytes(f files.StoredFile, entries []fileEntry) int64 {
	var n uint64
	for _, e := range entries {
		switch {
		case e.raw:
			n += uint64(f.Size())
		case e.zf != nil:
			n += e.zf.UncompressedSize64
		}
		for _, zf := range e.emls {
			n += zf.UncompressedSize64
		}
	}
	return int64(min(n, uint64(MaxFileBytes)))
}

var headerStart = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*:`)

// planFile says what is in the file and checks its limits before a byte of
// mail is read.
func (s *Service) planFile(f files.StoredFile, r *run) ([]fileEntry, *manifestIndex, error) {
	head := make([]byte, 512)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	head = head[:n]
	base := strings.TrimSuffix(r.address, path.Ext(r.address))
	switch {
	case strings.HasPrefix(string(head), "PK\x03\x04"), strings.HasPrefix(string(head), "PK\x05\x06"):
		return s.planZip(f, base, r.options)
	case isFromLine(head):
		return []fileEntry{{name: r.address, kind: "mbox", raw: true, plain: []string{ImportedFiles, cut(base, 200)}}}, nil, nil
	case headerStart.Match(head):
		return []fileEntry{{name: r.address, kind: "eml", raw: true, plain: []string{ImportedFiles}}}, nil, nil
	}
	return nil, nil, notArchive()
}

// planZip lists a zip's mail: its .mbox entries, its .eml entries by
// directory, and its manifest, refusing a zip whose entries expand more
// than 100 to 1, or past the file limit, before reading any of them.
func (s *Service) planZip(f files.StoredFile, base string, opts Options) ([]fileEntry, *manifestIndex, error) {
	if err := checkZipDirectory(f); err != nil {
		return nil, nil, err
	}
	zr, err := zip.NewReader(f, f.Size())
	if err != nil || len(zr.File) > maxZipEntries {
		return nil, nil, notArchive()
	}
	list := slices.Clone(zr.File)
	sort.SliceStable(list, func(i, j int) bool { return cleanName(list[i].Name) < cleanName(list[j].Name) })
	var mboxes []fileEntry
	dirs := map[string]*fileEntry{}
	var order []string
	manifests := map[string]*zip.File{}
	var total, packed uint64
	for _, zf := range list {
		name := cleanName(zf.Name)
		if name == "" || strings.HasSuffix(name, "/") || zf.FileInfo().IsDir() || strings.HasPrefix(name, "__MACOSX/") ||
			strings.HasPrefix(path.Base(name), ".") {
			continue
		}
		kind := ""
		switch strings.ToLower(path.Ext(name)) {
		case ".mbox", ".mbx":
			kind = "mbox"
		case ".eml":
			kind = "eml"
		case ".json":
			if !manifestPart.MatchString(name) {
				continue
			}
			manifests[name] = zf
		default:
			continue
		}
		// The limits are over every entry read, the manifest too, and the
		// ratio over their sum as well as each: many small entries are a
		// bomb as much as one large one.
		total += zf.UncompressedSize64
		packed += zf.CompressedSize64
		if total > uint64(MaxFileBytes) || overRatio(zf.UncompressedSize64, zf.CompressedSize64) || overRatio(total, packed) {
			return nil, nil, notArchive()
		}
		if kind == "" {
			continue
		}
		if kind == "mbox" {
			mboxes = append(mboxes, fileEntry{name: name, kind: "mbox", zf: zf,
				plain: []string{ImportedFiles, cut(strings.TrimSuffix(path.Base(name), path.Ext(name)), 200)}})
			continue
		}
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		e := dirs[dir]
		if e == nil {
			plain := []string{ImportedFiles}
			if dir == "" {
				plain = append(plain, cut(base, 200))
			} else {
				for _, seg := range strings.Split(dir, "/") {
					plain = append(plain, cut(seg, 200))
				}
			}
			label := dir
			if label == "" {
				label = "/"
			}
			e = &fileEntry{name: label, kind: "eml", plain: plain}
			dirs[dir] = e
			order = append(order, dir)
		}
		e.emls = append(e.emls, zf)
	}
	if len(mboxes)+len(order) > maxFileFolders {
		return nil, nil, notArchive()
	}
	var index *manifestIndex
	if len(manifests) > 0 {
		if index, err = readManifest(manifests, s.manifestCap()); err != nil {
			return nil, nil, manifestErr(err)
		}
	}
	out := mboxes
	sort.Strings(order)
	for _, d := range order {
		out = append(out, *dirs[d])
	}
	if index == nil {
		// Without a manifest, the folders' names say what they are: Junk
		// and Spam are never brought, Trash only when ticked (owner
		// decision 4). With one, each message's own folders decide.
		out = slices.DeleteFunc(out, func(e fileEntry) bool { return leftOut(e.name, opts) })
	}
	if len(out) == 0 {
		return nil, nil, notArchive()
	}
	return out, index, nil
}

// overRatio is a size past maxZipRatio to 1 of what it was packed into,
// above the floor.
func overRatio(size, packedSize uint64) bool {
	return size > zipRatioFloor && (packedSize == 0 || size/packedSize > maxZipRatio)
}

// leftOut says whether an entry of a zip without a manifest is in a Junk or
// Spam folder, or in Trash when Trash was not asked for, by its path.
func leftOut(name string, opts Options) bool {
	for _, seg := range strings.Split(name, "/") {
		switch usualRole(strings.TrimSuffix(seg, path.Ext(seg))) {
		case "junk":
			return true
		case "trash":
			if !opts.Trash {
				return true
			}
		}
	}
	return false
}

// manifestErr is what a manifest that could not be read does to the import.
func manifestErr(err error) error {
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.Is(err, errTooManyMessages):
		return tooManyMessages()
	case errors.Is(err, errBadManifest), errors.Is(err, io.EOF), errors.As(err, &syntax), errors.As(err, &typ):
		return notArchive()
	}
	return archiveErr(err)
}

// checkZipDirectory reads a zip's end record, and its zip64 record when it
// has one, and refuses a central directory too large or with too many
// entries before archive/zip parses it into memory.
func checkZipDirectory(f files.StoredFile) error {
	const endLen, locatorLen, end64Len = 22, 20, 56
	size := f.Size()
	if size < endLen {
		return notArchive()
	}
	tailLen := min(size, endLen+0xFFFF)
	tail := make([]byte, tailLen)
	if err := readFull(f, tail, size-tailLen); err != nil {
		return err
	}
	i := bytes.LastIndex(tail, []byte("PK\x05\x06"))
	if i < 0 || len(tail)-i < endLen {
		return notArchive()
	}
	rec := tail[i:]
	entries := uint64(binary.LittleEndian.Uint16(rec[10:]))
	dirSize := uint64(binary.LittleEndian.Uint32(rec[12:]))
	if entries == 0xFFFF || binary.LittleEndian.Uint16(rec[8:]) == 0xFFFF || dirSize == 0xFFFFFFFF ||
		binary.LittleEndian.Uint32(rec[16:]) == 0xFFFFFFFF {
		at := size - tailLen + int64(i) - locatorLen
		if at < 0 {
			return notArchive()
		}
		loc := make([]byte, locatorLen)
		if err := readFull(f, loc, at); err != nil {
			return err
		}
		if string(loc[:4]) != "PK\x06\x07" {
			return notArchive()
		}
		off := binary.LittleEndian.Uint64(loc[8:])
		if off > uint64(size-end64Len) {
			return notArchive()
		}
		rec64 := make([]byte, end64Len)
		if err := readFull(f, rec64, int64(off)); err != nil {
			return err
		}
		if string(rec64[:4]) != "PK\x06\x06" {
			return notArchive()
		}
		entries = binary.LittleEndian.Uint64(rec64[32:])
		dirSize = binary.LittleEndian.Uint64(rec64[40:])
	}
	if entries > maxZipEntries || dirSize > maxZipDirectory {
		return notArchive()
	}
	return nil
}

// readFull fills p from off; a file shorter than that is not an archive.
func readFull(f io.ReaderAt, p []byte, off int64) error {
	n, err := f.ReadAt(p, off)
	switch {
	case n == len(p):
		return nil
	case err == nil, errors.Is(err, io.EOF):
		return notArchive()
	}
	return err
}

// cleanName is a zip entry's name with the separators of every system made
// "/" and no leading "./" or "/".
func cleanName(n string) string {
	n = strings.ReplaceAll(n, "\\", "/")
	for strings.HasPrefix(n, "./") || strings.HasPrefix(n, "/") {
		n = strings.TrimPrefix(strings.TrimPrefix(n, "./"), "/")
	}
	return n
}

// entryOffset makes the entry's cursor row and answers where it stands.
func (s *Service) entryOffset(ctx context.Context, r *run, name string) (int64, error) {
	if _, err := s.db.Exec(ctx, `INSERT INTO mail_import_folders (import_id, source_name, target_ids) VALUES ($1, $2, ARRAY[]::text[])
		ON CONFLICT (import_id, source_name) DO NOTHING`, r.id, name); err != nil {
		return 0, err
	}
	var off int64
	err := s.db.QueryRow(ctx, `SELECT COALESCE(file_offset, 0) FROM mail_import_folders WHERE import_id = $1 AND source_name = $2`, r.id, name).Scan(&off)
	return off, err
}

// readMbox writes the messages of one mbox from its cursor.
func (s *Service) readMbox(ctx context.Context, r *run, fr *fileRun, f files.StoredFile, e fileEntry) error {
	off, err := s.entryOffset(ctx, r, e.cursor())
	if err != nil {
		return err
	}
	var src io.Reader
	if e.raw {
		if off >= f.Size() {
			return nil
		}
		src = io.NewSectionReader(f, off, f.Size()-off)
	} else {
		rc, err := e.zf.Open()
		if err != nil {
			return archiveErr(err)
		}
		defer func() { _ = rc.Close() }()
		bounded := &boundedReader{r: rc, left: int64(e.zf.UncompressedSize64)}
		if off > 0 {
			if _, err := io.CopyN(io.Discard, bounded, off); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return archiveErr(err)
			}
		}
		src = bounded
	}
	rd := newMboxReader(src, off)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, err := rd.next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if e.raw && !errors.Is(err, errNotMbox) {
				return err
			}
			return archiveErr(err)
		}
		if r.found >= maxFileMessages {
			return tooManyMessages()
		}
		msg := message{folder: e.name, cursor: e.cursor(), offset: m.end, receivedAt: m.receivedAt, size: m.size, subject: m.subject}
		if m.raw == nil {
			if err := s.write(ctx, r, msg); err != nil {
				return err
			}
			continue
		}
		raw := m.raw
		var targets []fileTarget
		keywords := []string{"$seen"}
		skip := false
		switch stripped, labels, takeout := takeoutHeaders(raw); {
		case fr.manifest != nil:
			me, covered := fr.manifest.lookup(e.name, m.start, raw)
			switch {
			case covered:
				skip = true
			case me != nil:
				targets, skip = me.targets(r.options)
				keywords = me.keywords
				if me.received != 0 {
					msg.receivedAt = time.Unix(me.received, 0).UTC()
				}
			default:
				targets = []fileTarget{{path: e.plain}}
			}
		case takeout:
			raw = stripped
			plan := takeoutPlan(labels, r.options)
			skip = plan.skip
			keywords = plan.keywords
			for _, t := range plan.targets {
				targets = append(targets, fileTarget{role: t.role, path: t.path})
			}
		default:
			targets = []fileTarget{{path: e.plain}}
		}
		if skip {
			continue
		}
		ids, err := s.resolve(ctx, r, fr, targets)
		if err != nil {
			return err
		}
		msg.raw, msg.size, msg.keywords, msg.targets = raw, int64(len(raw)), keywords, ids
		if err := s.write(ctx, r, msg); err != nil {
			return err
		}
	}
}

// readEML writes the .eml files of one directory of a zip, or the one
// message of a file that is a single .eml, from its cursor.
func (s *Service) readEML(ctx context.Context, r *run, fr *fileRun, f files.StoredFile, e fileEntry) error {
	off, err := s.entryOffset(ctx, r, e.cursor())
	if err != nil {
		return err
	}
	ids, err := s.resolve(ctx, r, fr, []fileTarget{{path: e.plain}})
	if err != nil {
		return err
	}
	if e.raw {
		if off > 0 {
			return nil
		}
		var raw []byte
		size := f.Size()
		if size <= MaxMessageBytes {
			if raw, err = io.ReadAll(io.NewSectionReader(f, 0, size)); err != nil {
				return err
			}
		}
		return s.writeEML(ctx, r, e, 1, raw, size, ids, time.Time{})
	}
	for i, zf := range e.emls {
		if int64(i) < off {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.found >= maxFileMessages {
			return tooManyMessages()
		}
		size := int64(zf.UncompressedSize64)
		var raw []byte
		if size <= MaxMessageBytes {
			rc, err := zf.Open()
			if err != nil {
				return archiveErr(err)
			}
			raw, err = io.ReadAll(&boundedReader{r: rc, left: size})
			_ = rc.Close()
			if err != nil {
				return archiveErr(err)
			}
		}
		if err := s.writeEML(ctx, r, e, int64(i+1), raw, size, ids, zf.Modified); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) writeEML(ctx context.Context, r *run, e fileEntry, offset int64, raw []byte, size int64, ids []string, modified time.Time) error {
	msg := message{folder: e.name, cursor: e.cursor(), offset: offset, size: size, keywords: []string{"$seen"}, targets: ids}
	if size > MaxMessageBytes {
		return s.write(ctx, r, msg)
	}
	if len(raw) == 0 {
		return s.commit(ctx, r, msg, outUnreadable, "")
	}
	raw = crlf(raw)
	msg.raw, msg.size = raw, int64(len(raw))
	if dateOf(raw).IsZero() && !modified.IsZero() {
		msg.receivedAt = modified.UTC()
	}
	return s.write(ctx, r, msg)
}

// resolve is the engine's folders the targets name, made when they are not
// there yet.
func (s *Service) resolve(ctx context.Context, r *run, fr *fileRun, targets []fileTarget) ([]string, error) {
	var out []string
	for _, t := range targets {
		id, ok := fr.ids[t.key()]
		if !ok {
			var err error
			if id, err = s.makeTarget(ctx, r, fr, t); err != nil {
				return nil, err
			}
			fr.ids[t.key()] = id
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *Service) makeTarget(ctx context.Context, r *run, fr *fileRun, t fileTarget) (string, error) {
	if !fr.loaded {
		have, err := s.engine.Folders(ctx, r.accountID)
		if err != nil {
			return "", err
		}
		fr.have, fr.loaded = have, true
	}
	parent := ""
	if role := cmpRole(t.role, t.under); role != "" {
		id, made, err := s.targetFolder(ctx, r.accountID, fr.have, sourceFolder{role: role})
		if err != nil {
			return "", err
		}
		fr.have = append(fr.have, made...)
		parent = id
	}
	for _, name := range t.path {
		if name = folderName(name); name == "" {
			continue
		}
		found := ""
		for _, x := range fr.have {
			if x.ParentID == parent && x.Name == name {
				found = x.ID
				break
			}
		}
		if found == "" {
			if fr.made++; fr.made > maxFileFolders {
				return "", notArchive()
			}
			id, err := s.engine.MakeFolderUnder(ctx, r.accountID, name, parent)
			if err != nil {
				return "", err
			}
			fr.have = append(fr.have, mailhost.Folder{ID: id, Name: name, ParentID: parent})
			found = id
		}
		parent = found
	}
	return parent, nil
}

// folderName is a folder's name from a file with what is not a name taken
// out: control characters, spaces at its ends, and "." or "..".
func folderName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, name))
	if name == "." || name == ".." {
		return ""
	}
	return cut(name, 200)
}

func cmpRole(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// TeamUp's own export (slice 10e): manifest.json lists each message once,
// with the file it is first in (the offset of its "From " line there), its
// Message-ID, date, keywords and every folder it is in.

// manifestMessage is one message as manifest.json writes it.
type manifestMessage struct {
	File       string   `json:"file"`
	Offset     int64    `json:"offset"`
	MessageID  string   `json:"messageId"`
	ReceivedAt string   `json:"receivedAt"`
	Keywords   []string `json:"keywords"`
	Folders    []string `json:"folders"`
}

// manifestEntry is one message as the index keeps it: its file and its
// lists shared with every message that has the same ones, so the index is
// a few times the manifest's size at most.
type manifestEntry struct {
	file     string
	received int64
	keywords []string
	// folders are paths of cleaned names joined by "/".
	folders []string
}

type manifestPos struct {
	file   string
	offset int64
}

type manifestIndex struct {
	byPos   map[manifestPos]*manifestEntry
	byID    map[string]*manifestEntry
	strs    map[string]string
	lists   map[string][]string
	folders map[string]bool
	count   int
}

func (x *manifestIndex) str(s string) string {
	if v, ok := x.strs[s]; ok {
		return v
	}
	x.strs[s] = s
	return s
}

func (x *manifestIndex) list(l []string) []string {
	if len(l) == 0 {
		return nil
	}
	k := strings.Join(l, "\x00")
	if v, ok := x.lists[k]; ok {
		return v
	}
	x.lists[k] = l
	return l
}

// add indexes one decoded message.
func (x *manifestIndex) add(m *manifestMessage) error {
	if x.count++; x.count > maxFileMessages {
		return errTooManyMessages
	}
	e := &manifestEntry{file: x.str(cleanName(m.File))}
	if t, err := time.Parse(time.RFC3339, m.ReceivedAt); err == nil {
		e.received = t.Unix()
	}
	var kw []string
	for _, k := range m.Keywords {
		if len(kw) < maxManifestKeywords && keywordSyntax.MatchString(k) && k != mailhost.KeywordImported && !slices.Contains(kw, k) {
			kw = append(kw, x.str(k))
		}
	}
	e.keywords = x.list(kw)
	var fs []string
	for _, f := range m.Folders {
		var names []string
		for _, seg := range strings.Split(f, "/") {
			if seg = folderName(seg); seg != "" {
				names = append(names, seg)
			}
		}
		p := strings.Join(names, "/")
		if p == "" || slices.Contains(fs, p) || len(fs) >= maxManifestFolders {
			continue
		}
		if !x.folders[p] {
			if len(x.folders) >= maxFileFolders {
				return errBadManifest
			}
			x.folders[p] = true
		}
		fs = append(fs, x.str(p))
	}
	e.folders = x.list(fs)
	x.byPos[manifestPos{e.file, m.Offset}] = e
	if id := cut(normalID(m.MessageID), 998); id != "" {
		if _, dup := x.byID[id]; !dup {
			x.byID[id] = e
		}
	}
	return nil
}

// manifestPart is the name of a manifest's part at the zip's root:
// manifest.json, then manifest-2.json and on when it is split.
var manifestPart = regexp.MustCompile(`^manifest(-[1-9][0-9]{0,8})?\.json$`)

// readManifest decodes a manifest, every part of it, as a stream one
// message at a time, within its limits: manifest.json says how many parts
// there are, and a part missing, extra or out of place makes it one TeamUp
// did not write.
func readManifest(parts map[string]*zip.File, limit int64) (*manifestIndex, error) {
	idx := &manifestIndex{byPos: map[manifestPos]*manifestEntry{}, byID: map[string]*manifestEntry{},
		strs: map[string]string{}, lists: map[string][]string{}, folders: map[string]bool{}}
	first := parts[manifestPartName(1)]
	if first == nil {
		return nil, errBadManifest
	}
	head, err := readManifestPart(first, limit, idx)
	if err != nil {
		return nil, err
	}
	count := max(head.parts, 1)
	if head.part > 1 || (head.parts > 0 && head.part != 1) || count > maxManifestParts || len(parts) != count {
		return nil, errBadManifest
	}
	sum := first.UncompressedSize64
	for n := 2; n <= count; n++ {
		zf := parts[manifestPartName(n)]
		if zf == nil {
			return nil, errBadManifest
		}
		if sum += zf.UncompressedSize64; sum > uint64(limit)*maxManifestParts {
			return nil, errBadManifest
		}
		h, err := readManifestPart(zf, limit, idx)
		if err != nil {
			return nil, err
		}
		if h.part != n || h.parts != count {
			return nil, errBadManifest
		}
	}
	return idx, nil
}

// manifestHead is what a manifest's part says of itself.
type manifestHead struct {
	part, parts int
}

// readManifestPart decodes one part of a manifest into idx.
func readManifestPart(zf *zip.File, limit int64, idx *manifestIndex) (manifestHead, error) {
	var head manifestHead
	if zf.UncompressedSize64 > uint64(limit) {
		return head, errBadManifest
	}
	rc, err := zf.Open()
	if err != nil {
		return head, err
	}
	defer func() { _ = rc.Close() }()
	dec := json.NewDecoder(&boundedReader{r: rc, left: int64(zf.UncompressedSize64)})
	if err := delim(dec, '{'); err != nil {
		return head, err
	}
	version := 0
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return head, err
		}
		switch tok {
		case "version":
			if err := dec.Decode(&version); err != nil {
				return head, err
			}
		case "part":
			if err := dec.Decode(&head.part); err != nil {
				return head, err
			}
		case "parts":
			if err := dec.Decode(&head.parts); err != nil {
				return head, err
			}
		case "messages":
			if err := delim(dec, '['); err != nil {
				return head, err
			}
			for dec.More() {
				var m manifestMessage
				if err := dec.Decode(&m); err != nil {
					return head, err
				}
				if err := idx.add(&m); err != nil {
					return head, err
				}
			}
			if err := delim(dec, ']'); err != nil {
				return head, err
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return head, err
			}
		}
	}
	if version != 1 {
		return head, errBadManifest
	}
	return head, nil
}

// delim reads the next token, which must be d.
func delim(dec *json.Decoder, d json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != d {
		return errBadManifest
	}
	return nil
}

// lookup finds the manifest's entry for the message of file at offset.
// covered says the message is a copy of one the manifest lists in another
// file, written from there with all its folders.
func (x *manifestIndex) lookup(file string, offset int64, raw []byte) (entry *manifestEntry, covered bool) {
	if m := x.byPos[manifestPos{file, offset}]; m != nil {
		return m, false
	}
	head, _ := splitHeader(raw)
	id := normalID(firstID(headerFields(head)["message-id"]))
	m := x.byID[cut(id, 998)]
	if id == "" || m == nil {
		return nil, false
	}
	return m, m.file != file
}

var keywordSyntax = regexp.MustCompile(`^[A-Za-z0-9$_.:-]{1,255}$`)

// targets are the folders the entry lists: the standard ones by their names
// and the rest at their own paths, Junk and Spam never and Trash only when
// asked (owner decision 4); a message in none is archived, and one only in
// folders left out is skipped.
func (m *manifestEntry) targets(opts Options) (out []fileTarget, skip bool) {
	leftOut := false
	for _, f := range m.folders {
		names := strings.Split(f, "/")
		role := roleByName(names[0])
		if role == "junk" || (role == "trash" && !opts.Trash) {
			leftOut = true
			continue
		}
		switch {
		case role != "" && len(names) == 1:
			out = append(out, fileTarget{role: role})
		case role != "":
			out = append(out, fileTarget{under: role, path: names[1:]})
		default:
			out = append(out, fileTarget{path: names})
		}
	}
	if len(out) == 0 {
		if leftOut {
			return nil, true
		}
		out = append(out, fileTarget{role: "archive"})
	}
	return out, false
}

func roleByName(name string) string {
	if strings.EqualFold(strings.TrimSpace(name), "inbox") {
		return "inbox"
	}
	return usualRole(name)
}
