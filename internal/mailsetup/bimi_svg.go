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
// (draft-svg-tiny-ps-abrotman-13, 31 October 2026, its schema in section 7,
// and the BIMI Group's "Creating BIMI SVG Logo Files"; see the spec's facts
// table): the root <svg> says baseProfile="tiny-ps" and version="1.2", has no
// x or y, holds one non-empty <title>, and is square; nothing in it runs,
// moves, links or reaches outside the file; and it is at most 32 KB.
//
// ValidateBIMILogo checks it against an allowlist: only the profile's
// elements, each with only the profile's attributes, and inside <metadata>
// only RDF, Dublin Core and Creative Commons. Anything else is refused, with
// one sentence saying the first thing that is wrong. Two things outside the
// schema are taken because design programs write them and they load
// nothing when checked as here: a style sheet (<style>, style=) with no @
// rules, escapes, image-set(), src() or url() other than url(#id), and an
// href (or xlink:href) to #id on <use> and gradients.
//
// The allowlist is what keeps the file from carrying script; the route
// serves it with a sandboxing Content-Security-Policy besides, which a
// browser honours when the logo is opened on its own, but a mail client
// that draws it inline never sees.

// MaxBIMILogoBytes is the largest logo taken: the profile's 32 kilobytes.
const MaxBIMILogoBytes = 32 * 1024

const (
	svgNamespace     = "http://www.w3.org/2000/svg"
	xlinkNamespace   = "http://www.w3.org/1999/xlink"
	xmlNamespace     = "http://www.w3.org/XML/1998/namespace"
	rdfNamespace     = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	xmlnsNamespace   = "xmlns"
	utf8ByteOrderMrk = "\xef\xbb\xbf"
)

// SentenceBIMIUnreadable is the refusal of a file that is not SVG at all.
const SentenceBIMIUnreadable = "This is not an SVG file TeamUp can read. Save the logo as SVG Tiny PS (UTF-8) and choose it again."

// bimiElements are the elements a logo may have: the profile's schema, and
// <style> (see above).
var bimiElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "desc": true, "title": true, "metadata": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"solidColor": true, "linearGradient": true, "radialGradient": true, "stop": true, "use": true,
	"text": true, "tspan": true, "textArea": true, "tbreak": true, "style": true,
}

// bimiHrefElements may point at another element of the file, by #id only.
var bimiHrefElements = map[string]bool{"use": true, "linearGradient": true, "radialGradient": true}

// bimiAttributes are the attributes without a namespace an element may have:
// the profile's core, presentation, geometry and root attributes.
var bimiAttributes = map[string]bool{}

func init() {
	for _, a := range strings.Fields(`
		id class role rel rev typeof content datatype resource about property
		fill fill-opacity fill-rule stroke stroke-dasharray stroke-dashoffset stroke-linecap stroke-linejoin
		stroke-miterlimit stroke-opacity stroke-width color color-rendering opacity solid-color solid-opacity
		stop-color stop-opacity vector-effect direction unicode-bidi font-family font-size font-style font-variant
		font-weight text-anchor text-align display-align line-increment visibility display shape-rendering
		text-rendering buffered-rendering viewport-fill viewport-fill-opacity
		d pathLength x y width height rx ry cx cy r fx fy x1 y1 x2 y2 points rotate transform offset
		gradientUnits gradientTransform spreadMethod requiredFonts requiredFeatures systemLanguage editable focusable
		viewBox baseProfile version preserveAspectRatio externalResourcesRequired playbackOrder snapshotTime
		timelineBegin zoomAndPan contentScriptType style`) {
		bimiAttributes[a] = true
	}
}

// bimiFixed are attributes the profile allows with one value only.
var bimiFixed = map[string]string{
	"externalResourcesRequired": "false", "zoomAndPan": "disable", "editable": "none", "focusable": "false",
	"snapshotTime": "none", "playbackOrder": "all", "timelineBegin": "onLoad",
}

// bimiMetadataNamespaces are what <metadata> may hold: RDF, Dublin Core and
// Creative Commons, as editors write a logo's licence and authorship.
var bimiMetadataNamespaces = map[string]bool{
	rdfNamespace:                       true,
	"http://purl.org/dc/elements/1.1/": true,
	"http://purl.org/dc/terms/":        true,
	"http://creativecommons.org/ns#":   true,
	"http://web.resource.org/cc/":      true,
}

// bimiRDFAttributes are the RDF attributes metadata may carry.
var bimiRDFAttributes = map[string]bool{"about": true, "resource": true, "parseType": true, "datatype": true, "nodeID": true}

// Elements the profile leaves out that have a sentence of their own
// (draft-svg-tiny-ps-abrotman section 2.3: pictures, switch, multimedia,
// interactivity, linking, scripting and animation).
var bimiAnimation = map[string]bool{
	"animate": true, "animateColor": true, "animateMotion": true, "animateTransform": true,
	"set": true, "discard": true, "mpath": true,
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

// scriptAddress says whether a value names a script or an inline document.
func scriptAddress(value string) bool {
	v := strings.ToLower(strings.Join(strings.Fields(value), ""))
	return strings.Contains(v, "javascript:") || strings.Contains(v, "vbscript:")
}

// checkCSS refuses a style or presentation value that could load something,
// or hide what it loads: an escape, image-set(), src(), expression(), and a
// url() other than url(#id).
func checkCSS(value string) error {
	lower := strings.ToLower(value)
	switch {
	case strings.Contains(value, `\`):
		return refuse("The logo's styles contain a backslash, which can hide what they load. Write them plainly, without escapes.")
	case scriptAddress(value):
		return bimiRefuse("The logo has a script address (%s), which BIMI does not allow. Remove it.", shorten(value))
	case strings.Contains(lower, "image-set"):
		return refuse("The logo's styles load a picture with image-set(), which BIMI does not allow. Use a plain colour.")
	case strings.Contains(lower, "src("):
		return refuse("The logo's styles load something with src(), which BIMI does not allow. Remove it.")
	case strings.Contains(lower, "expression("):
		return refuse("The logo's styles run an expression(), a kind of script, which BIMI does not allow. Remove it.")
	}
	if refs := outsideRefs(value); len(refs) > 0 {
		return refusedOutside(refs[0])
	}
	return nil
}

// checkStyleSheet refuses a style sheet with an @ rule, or anything
// checkCSS refuses.
func checkStyleSheet(css string) error {
	if strings.Contains(css, `\`) {
		return checkCSS(css)
	}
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
	if strings.Contains(css, "@") {
		return refuse("The logo's style sheet has an @ rule, which a BIMI logo does not need. Keep only plain rules such as .a{fill:#000}.")
	}
	return checkCSS(css)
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

// isDeclaration says whether an attribute declares a namespace.
func isDeclaration(a xml.Attr) bool {
	return a.Name.Space == xmlnsNamespace || (a.Name.Space == "" && a.Name.Local == "xmlns")
}

func refusedHandler(name string) error {
	return bimiRefuse("The logo has an event handler (%s), a kind of script, which BIMI does not allow. Remove it.", name)
}

// checkMetadata is an element inside <metadata>: RDF, Dublin Core or
// Creative Commons, with RDF's own attributes and nothing that names a
// script.
func checkMetadata(el xml.StartElement) error {
	if !bimiMetadataNamespaces[el.Name.Space] {
		return bimiRefuse("The logo's metadata contains <%s>, which is not RDF, Dublin Core or Creative Commons. Remove it.", el.Name.Local)
	}
	for _, a := range el.Attr {
		if isDeclaration(a) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(a.Name.Local), "on") {
			return refusedHandler(a.Name.Local)
		}
		allowed := (a.Name.Space == rdfNamespace && bimiRDFAttributes[a.Name.Local]) || (a.Name.Space == xmlNamespace && a.Name.Local == "lang")
		if !allowed {
			return bimiRefuse("The logo's metadata has %s on <%s>, which RDF metadata does not need. Remove it.", a.Name.Local, el.Name.Local)
		}
		if scriptAddress(a.Value) {
			return bimiRefuse("The logo has a script address (%s), which BIMI does not allow. Remove it.", shorten(a.Value))
		}
	}
	return nil
}

// checkElement is any element outside <metadata>: one of the profile's,
// with only the profile's attributes, each checked for what it could load.
func checkElement(el xml.StartElement) error {
	name := el.Name.Local
	if el.Name.Space != svgNamespace {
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
	case !bimiElements[name]:
		return bimiRefuse("The logo contains <%s>, which SVG Tiny PS does not allow. Remove it.", name)
	}
	for _, a := range el.Attr {
		if isDeclaration(a) {
			continue
		}
		local := a.Name.Local
		if strings.HasPrefix(strings.ToLower(local), "on") {
			return refusedHandler(local)
		}
		href := local == "href" && (a.Name.Space == "" || a.Name.Space == xlinkNamespace)
		switch {
		case href:
			if !bimiHrefElements[name] {
				return bimiRefuse("The logo's <%s> has href, which SVG Tiny PS does not allow there. Remove it.", name)
			}
			if v := strings.TrimSpace(a.Value); !strings.HasPrefix(v, "#") || strings.ContainsAny(v, `\ `) {
				return refusedOutside(a.Value)
			}
			continue
		case a.Name.Space == xmlNamespace && (local == "id" || local == "lang" || local == "space" || local == "base"):
			if local == "base" {
				return refuse("The logo sets xml:base, which can point outside the file. Remove it.")
			}
			continue
		case a.Name.Space != "" || !bimiAttributes[local] || (local == "contentScriptType" && name != "svg"):
			return bimiRefuse("The logo's <%s> has %s, an attribute SVG Tiny PS does not allow. Remove it.", name, local)
		}
		if want, fixed := bimiFixed[local]; fixed && strings.TrimSpace(a.Value) != want {
			return bimiRefuse("The logo's %s must be %q, or left out.", local, want)
		}
		var err error
		if local == "style" {
			err = checkStyleSheet(a.Value)
		} else {
			err = checkCSS(a.Value)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// CleanBIMILogo is a logo as it is kept: without the byte order mark some
// editors put first, and checked against BIMI's SVG profile. A refusal is a
// 400 that says in one sentence what is wrong.
func CleanBIMILogo(svg []byte) ([]byte, error) {
	svg = bytes.TrimPrefix(svg, []byte(utf8ByteOrderMrk))
	return svg, ValidateBIMILogo(svg)
}

// ValidateBIMILogo checks a logo against BIMI's SVG profile, answering a
// refusal (400) that says in one sentence what is wrong. A leading UTF-8
// byte order mark is ignored.
func ValidateBIMILogo(svg []byte) error {
	svg = bytes.TrimPrefix(svg, []byte(utf8ByteOrderMrk))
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
			if metadataDepth > 0 {
				if err := checkMetadata(t); err != nil {
					return err
				}
			} else if err := checkElement(t); err != nil {
				return err
			}
			if inStyle {
				return refuse("The logo's style sheet contains an element, which a style sheet cannot hold. Keep only plain rules.")
			}
			depth++
			if t.Name.Space == svgNamespace && metadataDepth == 0 {
				switch t.Name.Local {
				case "metadata":
					metadataDepth = depth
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
			if t.Name.Space == svgNamespace && metadataDepth == 0 {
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
