package webmail

import (
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Cleaning HTML mail (spec, "Safety"): every HTML body is cleaned here
// before it leaves the server, with an allow-list (bluemonday's UGC policy,
// plus tables and inline styles limited to colour, font and spacing), so no
// script, form, event attribute or stylesheet reaches the browser, which
// still shows the result in a sandboxed iframe.
//
// Pictures from outside tell the sender the mail was opened, so they are
// held back, each replaced by an empty <span data-outside-picture>, unless
// the person asked for them; pictures attached to the message (cid:) point
// at the attachment route and show at once.

// CleanOptions is how one message is cleaned.
type CleanOptions struct {
	// Pictures shows pictures from outside.
	Pictures bool
	// Attached answers the address of a picture attached to the message by
	// its Content-ID, and whether there is one.
	Attached func(cid string) (string, bool)
}

// OutsidePictureAttr marks where a picture from outside was held back.
const OutsidePictureAttr = "data-outside-picture"

var (
	sizeValue  = regexp.MustCompile(`^[0-9]{1,5}(%|px)?$`)
	alignValue = regexp.MustCompile(`^(?i)(left|right|center|justify|top|middle|bottom|baseline)$`)
	colorValue = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|[a-zA-Z]{1,20})$`)
	faceValue  = regexp.MustCompile(`^[a-zA-Z0-9 ,'"-]{1,100}$`)

	policy = newPolicy()
)

func newPolicy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowTables()
	p.AllowElements("center", "font", "span", "div")
	p.AllowAttrs("width", "height").Matching(sizeValue).OnElements("table", "td", "th", "img", "col", "colgroup")
	p.AllowAttrs("align", "valign").Matching(alignValue).OnElements("table", "tr", "td", "th", "div", "p", "img", "tbody", "thead", "tfoot")
	p.AllowAttrs("border", "cellpadding", "cellspacing").Matching(sizeValue).OnElements("table")
	p.AllowAttrs("bgcolor").Matching(colorValue).OnElements("table", "tr", "td", "th")
	p.AllowAttrs("color").Matching(colorValue).OnElements("font")
	p.AllowAttrs("face").Matching(faceValue).OnElements("font")
	p.AllowAttrs(OutsidePictureAttr).Matching(regexp.MustCompile(`^$`)).OnElements("span")
	p.AllowStyles(
		"color", "background-color",
		"font", "font-family", "font-size", "font-style", "font-weight", "text-align", "text-decoration", "line-height", "letter-spacing",
		"padding", "padding-top", "padding-right", "padding-bottom", "padding-left",
		"margin", "margin-top", "margin-right", "margin-bottom", "margin-left",
	).Globally()
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}

// Clean answers the message's HTML made safe to show, and whether a picture
// from outside was held back.
func Clean(raw string, o CleanOptions) (string, bool) {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return policy.Sanitize(raw), false
	}
	held := false
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode {
				dropAttrs(c, "srcset", "background")
				if c.DataAtom == atom.Img {
					switch src := strings.TrimSpace(attr(c, "src")); {
					case hasPrefixFold(src, "cid:"):
						if u, ok := attached(o, src[len("cid:"):]); ok {
							setAttr(c, "src", u)
						} else {
							n.RemoveChild(c)
						}
					case hasPrefixFold(src, "http://"), hasPrefixFold(src, "https://"), strings.HasPrefix(src, "//"):
						if !o.Pictures {
							held = true
							span := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
								Attr: []html.Attribute{{Key: OutsidePictureAttr}}}
							n.InsertBefore(span, c)
							n.RemoveChild(c)
						}
					default:
						// A picture with no address a mail can mean (a
						// relative path, data:) is left out.
						n.RemoveChild(c)
					}
				}
			}
			walk(c)
			c = next
		}
	}
	walk(doc)
	// Only what is inside the body is the message; the head's title and
	// styles are not.
	var b strings.Builder
	if body := find(doc, atom.Body); body != nil {
		for c := body.FirstChild; c != nil; c = c.NextSibling {
			_ = html.Render(&b, c)
		}
	}
	return strings.TrimSpace(policy.Sanitize(b.String())), held
}

func attached(o CleanOptions, cid string) (string, bool) {
	if o.Attached == nil {
		return "", false
	}
	return o.Attached(strings.Trim(strings.TrimSpace(cid), "<>"))
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, val string) {
	for i, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func dropAttrs(n *html.Node, keys ...string) {
	kept := n.Attr[:0]
	for _, a := range n.Attr {
		drop := false
		for _, k := range keys {
			if strings.EqualFold(a.Key, k) {
				drop = true
			}
		}
		if !drop {
			kept = append(kept, a)
		}
	}
	n.Attr = kept
}

func find(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, a); f != nil {
			return f
		}
	}
	return nil
}
