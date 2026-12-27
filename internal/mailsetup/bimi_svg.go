package mailsetup

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// BIMI's logo is an SVG of the SVG Tiny Portable/Secure profile
// (draft-svg-tiny-ps-abrotman-13, 31 October 2026, and the BIMI Group's
// "Creating BIMI SVG Logo Files"; see the spec's facts table): the root
// <svg> says baseProfile="tiny-ps" and version="1.2", has no x or y, holds
// one non-empty <title>, and is square; nothing in it runs, moves, links or
// reaches outside the file; and it is at most 32 KB. ValidateBIMILogo checks
// exactly that and says, in one sentence, the first thing that is wrong.
//
// The file is served from TeamUp's own origin, so what this refuses is also
// what keeps it from carrying script there; the route serves it sandboxed
// besides.

// MaxBIMILogoBytes is the largest logo taken: the profile's 32 kilobytes.
const MaxBIMILogoBytes = 32 * 1024

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
)

// SentenceBIMIUnreadable is the refusal of a file that is not SVG at all.
const SentenceBIMIUnreadable = "This is not an SVG file TeamUp can read. Save the logo as SVG Tiny PS (UTF-8) and choose it again."

// Elements the profile leaves out (draft-svg-tiny-ps-abrotman section 2.3:
// pictures, switch, multimedia, interactivity, linking, scripting and
// animation), each with what to say about it.
var bimiAnimation = map[string]bool{
	"animate": true, "animateColor": true, "animateMotion": true, "animateTransform": true,
	"set": true, "discard": true, "mpath": true,
}

var bimiForbidden = map[string]bool{
	"foreignObject": true, "switch": true, "audio": true, "video": true, "handler": true,
	"listener": true, "prefetch": true, "iframe": true, "canvas": true, "cursor": true,
}

func bimiRefuse(format string, args ...any) error { return refuse(fmt.Sprintf(format, args...)) }

// shorten keeps a quoted value readable in a sentence.
func shorten(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if len(v) > 60 {
		return v[:57] + "..."
	}
	return v
}

// outsideRefs is every url(...) of a value that does not point inside the
// file (#id).
func outsideRefs(value string) []string {
	var out []string
	rest := value
	for {
		i := strings.Index(strings.ToLower(rest), "url(")
		if i < 0 {
			return out
		}
		rest = rest[i+4:]
		end := strings.IndexByte(rest, ')')
		arg := rest
		if end >= 0 {
			arg = rest[:end]
		}
		arg = strings.Trim(strings.TrimSpace(arg), `'"`)
		if !strings.HasPrefix(arg, "#") {
			out = append(out, arg)
		}
		if end < 0 {
			return out
		}
		rest = rest[end:]
	}
}

func refusedOutside(ref string) error {
	return bimiRefuse("The logo refers to something outside itself (%s), which BIMI does not allow. Keep everything inside the file.", shorten(ref))
}

// checkStyleSheet refuses a style sheet that imports or refers outside.
func checkStyleSheet(css string) error {
	lower := strings.ToLower(css)
	if i := strings.Index(lower, "@import"); i >= 0 {
		ref := strings.TrimSpace(css[i+len("@import"):])
		if refs := outsideRefs(ref); len(refs) > 0 {
			ref = refs[0]
		} else if end := strings.IndexAny(ref, ";\n"); end >= 0 {
			ref = strings.Trim(ref[:end], ` '"`)
		}
		return bimiRefuse("The logo's style sheet imports something from outside (%s), which BIMI does not allow. Put the styles in the file.", shorten(ref))
	}
	if refs := outsideRefs(css); len(refs) > 0 {
		return refusedOutside(refs[0])
	}
	return nil
}

// numbers reads a viewBox's four numbers.
func numbers(v string) ([]float64, bool) {
	fields := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r' })
	out := make([]float64, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// length reads a width or height in user units ("512", "512px").
func length(v string) (float64, bool) {
	n, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "px"), 64)
	return n, err == nil && n > 0
}

func trimNumber(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// checkSquare is the root's shape: by its viewBox, or by its width and
// height when it has none.
func checkSquare(attrs map[string]string) error {
	if vb, ok := attrs["viewBox"]; ok {
		n, ok := numbers(vb)
		if !ok || len(n) != 4 || n[2] <= 0 || n[3] <= 0 {
			return bimiRefuse("The logo's viewBox %q cannot be read. Give it a square one, such as viewBox=\"0 0 100 100\".", shorten(vb))
		}
		if n[2] != n[3] {
			return bimiRefuse("The logo must be square, and its viewBox is %s by %s. Make the viewBox square.", trimNumber(n[2]), trimNumber(n[3]))
		}
		return nil
	}
	w, okW := length(attrs["width"])
	h, okH := length(attrs["height"])
	if !okW || !okH {
		return refuse("The logo needs a square viewBox, such as viewBox=\"0 0 100 100\".")
	}
	if w != h {
		return bimiRefuse("The logo must be square, and it is %s by %s. Make it square.", trimNumber(w), trimNumber(h))
	}
	return nil
}

// checkRoot is the <svg> element's own attributes.
func checkRoot(el xml.StartElement) error {
	if el.Name.Local != "svg" {
		return bimiRefuse("The file's top element must be <svg>, and this one is <%s>.", el.Name.Local)
	}
	if el.Name.Space != svgNamespace {
		return refuse("The <svg> element must be in the SVG namespace: add xmlns=\"http://www.w3.org/2000/svg\" to it.")
	}
	attrs := map[string]string{}
	for _, a := range el.Attr {
		if a.Name.Space == "" {
			attrs[a.Name.Local] = a.Value
		}
	}
	switch p, ok := attrs["baseProfile"]; {
	case !ok:
		return refuse("The <svg> element needs baseProfile=\"tiny-ps\", BIMI's SVG Tiny PS profile, and it has none.")
	case strings.TrimSpace(p) != "tiny-ps":
		return bimiRefuse("The <svg> element needs baseProfile=\"tiny-ps\", BIMI's SVG Tiny PS profile, and it says %q.", shorten(p))
	}
	switch v, ok := attrs["version"]; {
	case !ok:
		return refuse("The <svg> element needs version=\"1.2\", and it has none.")
	case strings.TrimSpace(v) != "1.2":
		return bimiRefuse("The <svg> element needs version=\"1.2\", and it says %q.", shorten(v))
	}
	_, x := attrs["x"]
	_, y := attrs["y"]
	if x || y {
		return refuse("The <svg> element must not have x or y attributes. Remove them (design programs add x=\"0px\" y=\"0px\" when they save).")
	}
	return checkSquare(attrs)
}

// checkElement is any element's name and attributes.
func checkElement(el xml.StartElement, inMetadata bool) error {
	name := el.Name.Local
	if el.Name.Space != svgNamespace {
		if inMetadata {
			return nil
		}
		return bimiRefuse("The logo contains <%s>, which belongs to the program that made it, not to SVG. Save it as plain SVG.", name)
	}
	switch {
	case name == "script":
		return refuse("The logo contains a script, which BIMI does not allow. Remove it.")
	case name == "image":
		return refuse("The logo contains a picture (<image>); a BIMI logo must be drawn in SVG alone, with no picture inside it.")
	case name == "a":
		return refuse("The logo contains a link (<a>), which BIMI does not allow. Remove it.")
	case bimiAnimation[name]:
		return bimiRefuse("The logo is animated (<%s>), which BIMI does not allow. Save a still version.", name)
	case bimiForbidden[name]:
		return bimiRefuse("The logo contains <%s>, which SVG Tiny PS does not allow. Remove it.", name)
	}
	for _, a := range el.Attr {
		local := a.Name.Local
		if a.Name.Space == "xmlns" || (a.Name.Space == "" && local == "xmlns") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(local), "on") {
			return bimiRefuse("The logo has an event handler (%s), a kind of script, which BIMI does not allow. Remove it.", local)
		}
		if local == "href" && (a.Name.Space == "" || a.Name.Space == xlinkNamespace) && !strings.HasPrefix(strings.TrimSpace(a.Value), "#") {
			return refusedOutside(a.Value)
		}
		if local == "externalResourcesRequired" && strings.TrimSpace(a.Value) != "false" {
			return refuse("The logo asks for outside resources (externalResourcesRequired), which BIMI does not allow. Remove the attribute.")
		}
		if local == "style" {
			if err := checkStyleSheet(a.Value); err != nil {
				return err
			}
		} else if refs := outsideRefs(a.Value); len(refs) > 0 {
			return refusedOutside(refs[0])
		}
	}
	return nil
}

// ValidateBIMILogo checks a logo against BIMI's SVG profile, answering a
// refusal (400) that says in one sentence what is wrong.
func ValidateBIMILogo(svg []byte) error {
	if len(svg) > MaxBIMILogoBytes {
		return bimiRefuse("The logo is %d KB, and BIMI allows at most 32 KB. Simplify it or save it smaller.", (len(svg)+1023)/1024)
	}
	if len(bytes.TrimSpace(svg)) == 0 {
		return refuse(SentenceBIMIUnreadable)
	}
	d := xml.NewDecoder(bytes.NewReader(svg))
	d.Strict = true
	depth := 0
	rootSeen := false
	metadataDepth := 0 // inside <metadata> from this depth, 0 when not
	titles, emptyTitle := 0, false
	inTitle := false
	var title, style strings.Builder
	inStyle := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return refuse(SentenceBIMIUnreadable)
		}
		switch t := tok.(type) {
		case xml.ProcInst:
			if t.Target != "xml" {
				return bimiRefuse("The logo asks for something outside itself (<?%s ...?>), which BIMI does not allow. Remove that line.", t.Target)
			}
		case xml.Directive:
			return refuse("The logo has a DOCTYPE or entity declarations, which SVG Tiny PS does not allow. Remove the <!DOCTYPE ...> part.")
		case xml.StartElement:
			if depth == 0 {
				if rootSeen {
					return refuse(SentenceBIMIUnreadable)
				}
				rootSeen = true
				if err := checkRoot(t); err != nil {
					return err
				}
			}
			if err := checkElement(t, metadataDepth > 0); err != nil {
				return err
			}
			depth++
			if t.Name.Space == svgNamespace {
				switch t.Name.Local {
				case "metadata":
					if metadataDepth == 0 {
						metadataDepth = depth
					}
				case "title":
					if depth == 2 {
						titles++
						inTitle = true
						title.Reset()
					}
				case "style":
					inStyle = true
					style.Reset()
				}
			}
		case xml.CharData:
			if !rootSeen && len(bytes.TrimSpace(t)) > 0 {
				return refuse(SentenceBIMIUnreadable)
			}
			if inTitle {
				title.Write(t)
			}
			if inStyle {
				style.Write(t)
			}
		case xml.EndElement:
			if t.Name.Space == svgNamespace {
				switch {
				case t.Name.Local == "title" && inTitle && depth == 2:
					inTitle = false
					if strings.TrimSpace(title.String()) == "" {
						emptyTitle = true
					}
				case t.Name.Local == "style" && inStyle:
					inStyle = false
					if err := checkStyleSheet(style.String()); err != nil {
						return err
					}
				}
			}
			if metadataDepth == depth {
				metadataDepth = 0
			}
			depth--
		}
	}
	if !rootSeen {
		return refuse(SentenceBIMIUnreadable)
	}
	if titles != 1 || emptyTitle {
		return refuse("The logo needs one <title> right inside <svg> with your organization's name, such as <title>Example Ltd</title>.")
	}
	return nil
}
