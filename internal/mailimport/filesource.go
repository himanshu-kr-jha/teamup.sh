package mailimport

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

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

// fileEntry is one thing to read in a file: an mbox, or the .eml files of
// one directory.
type fileEntry struct {
	// name is its cursor's name in mail_import_folders: the path in a zip,
	// the directory of its .eml files, or the file's name.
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
}

// A file's folder, made when it is first needed.
type fileTarget struct {
	role string
	// under names a role folder the path goes below (a manifest's
	// "Archive/2024").
	under string
	path  []string
}

func (t fileTarget) key() string {
	return t.role + "\x00" + t.under + "\x00" + strings.Join(t.path, "\x00")
}

func notArchive() error { return &sourceError{state: StateFailed, sentence: SentenceNotAnArchive} }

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
		return s.planZip(f, base)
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
func (s *Service) planZip(f files.StoredFile, base string) ([]fileEntry, *manifestIndex, error) {
	zr, err := zip.NewReader(f, f.Size())
	if err != nil || len(zr.File) > 2*MaxFileMessages {
		return nil, nil, notArchive()
	}
	list := slices.Clone(zr.File)
	sort.SliceStable(list, func(i, j int) bool { return cleanName(list[i].Name) < cleanName(list[j].Name) })
	var mboxes []fileEntry
	dirs := map[string]*fileEntry{}
	var order []string
	var manifestFile *zip.File
	var total uint64
	for _, zf := range list {
		name := cleanName(zf.Name)
		if name == "" || strings.HasSuffix(name, "/") || zf.FileInfo().IsDir() || strings.HasPrefix(name, "__MACOSX/") ||
			strings.HasPrefix(path.Base(name), ".") {
			continue
		}
		var kind string
		switch strings.ToLower(path.Ext(name)) {
		case ".mbox", ".mbx":
			kind = "mbox"
		case ".eml":
			kind = "eml"
		case ".json":
			if name == "manifest.json" {
				manifestFile = zf
			}
			continue
		default:
			continue
		}
		total += zf.UncompressedSize64
		if total > uint64(MaxFileBytes) {
			return nil, nil, notArchive()
		}
		if zf.UncompressedSize64 > zipRatioFloor && (zf.CompressedSize64 == 0 || zf.UncompressedSize64/zf.CompressedSize64 > maxZipRatio) {
			return nil, nil, notArchive()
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
	var index *manifestIndex
	if manifestFile != nil {
		if index, err = readManifest(manifestFile); err != nil {
			return nil, nil, notArchive()
		}
	}
	out := mboxes
	sort.Strings(order)
	for _, d := range order {
		out = append(out, *dirs[d])
	}
	if len(out) == 0 {
		return nil, nil, notArchive()
	}
	return out, index, nil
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
	off, err := s.entryOffset(ctx, r, e.name)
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
		if r.found >= MaxFileMessages {
			return notArchive()
		}
		msg := message{folder: e.name, offset: m.end, receivedAt: m.receivedAt, size: m.size, subject: m.subject}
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
				targets, keywords = me.targets(), me.keywordList()
				if at := me.received(); !at.IsZero() {
					msg.receivedAt = at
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
	off, err := s.entryOffset(ctx, r, e.name)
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
		if r.found >= MaxFileMessages {
			return notArchive()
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
	msg := message{folder: e.name, offset: offset, size: size, keywords: []string{"$seen"}, targets: ids}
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
		found := ""
		for _, x := range fr.have {
			if x.ParentID == parent && x.Name == name {
				found = x.ID
				break
			}
		}
		if found == "" {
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

func cmpRole(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// TeamUp's own export (slice 10e): manifest.json lists each message once,
// with the file it is first in (the offset of its "From " line there), its
// Message-ID, date, keywords and every folder it is in.

type manifestMessage struct {
	File       string   `json:"file"`
	Offset     int64    `json:"offset"`
	MessageID  string   `json:"messageId"`
	ReceivedAt string   `json:"receivedAt"`
	Keywords   []string `json:"keywords"`
	Folders    []string `json:"folders"`
}

type manifestIndex struct {
	byPos map[string]*manifestMessage
	byID  map[string]*manifestMessage
}

const manifestMaxBytes = 1 << 30

func readManifest(zf *zip.File) (*manifestIndex, error) {
	if zf.UncompressedSize64 > manifestMaxBytes {
		return nil, errZipBomb
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	var doc struct {
		Version  int               `json:"version"`
		Messages []manifestMessage `json:"messages"`
	}
	if err := json.NewDecoder(&boundedReader{r: rc, left: int64(zf.UncompressedSize64)}).Decode(&doc); err != nil {
		return nil, err
	}
	if doc.Version != 1 || len(doc.Messages) > MaxFileMessages {
		return nil, fmt.Errorf("manifest version %d", doc.Version)
	}
	idx := &manifestIndex{byPos: map[string]*manifestMessage{}, byID: map[string]*manifestMessage{}}
	for i := range doc.Messages {
		m := &doc.Messages[i]
		m.File = cleanName(m.File)
		idx.byPos[fmt.Sprintf("%s\x00%d", m.File, m.Offset)] = m
		if id := normalID(m.MessageID); id != "" {
			if _, dup := idx.byID[id]; !dup {
				idx.byID[id] = m
			}
		}
	}
	return idx, nil
}

// lookup finds the manifest's entry for the message of file at offset. covered
// says the message is the copy of one that another file carries and its entry
// is processed there.
func (x *manifestIndex) lookup(file string, offset int64, raw []byte) (entry *manifestMessage, covered bool) {
	if m := x.byPos[fmt.Sprintf("%s\x00%d", file, offset)]; m != nil {
		return m, false
	}
	head, _ := splitHeader(raw)
	id := normalID(firstID(headerFields(head)["message-id"]))
	m := x.byID[id]
	if id == "" || m == nil {
		return nil, false
	}
	if m.File == file {
		return m, false
	}
	here := strings.TrimSuffix(file, path.Ext(file))
	if slices.ContainsFunc(m.Folders, func(f string) bool { return strings.EqualFold(strings.Trim(f, "/"), here) }) {
		return m, true
	}
	return nil, false
}

var keywordSyntax = regexp.MustCompile(`^[A-Za-z0-9$_.:-]{1,255}$`)

func (m *manifestMessage) keywordList() []string {
	var out []string
	for _, k := range m.Keywords {
		if keywordSyntax.MatchString(k) && k != mailhost.KeywordImported && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func (m *manifestMessage) received() time.Time {
	t, err := time.Parse(time.RFC3339, m.ReceivedAt)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// targets are the folders the entry lists: the standard ones by their names
// and the rest at their own paths; a message in none is archived.
func (m *manifestMessage) targets() []fileTarget {
	var out []fileTarget
	for _, f := range m.Folders {
		var names []string
		for _, seg := range strings.Split(strings.Trim(f, "/"), "/") {
			if seg = strings.TrimSpace(seg); seg != "" {
				names = append(names, cut(seg, 200))
			}
		}
		if len(names) == 0 {
			continue
		}
		role := roleByName(names[0])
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
		out = append(out, fileTarget{role: "archive"})
	}
	return out
}

func roleByName(name string) string {
	switch strings.ToLower(name) {
	case "inbox":
		return "inbox"
	case "sent":
		return "sent"
	case "drafts":
		return "drafts"
	case "archive":
		return "archive"
	case "trash":
		return "trash"
	}
	return ""
}
