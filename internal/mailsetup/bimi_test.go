package mailsetup

// BIMI, the organization's logo in its recipients' inboxes
// (.scratch/mail/spec.md, "Sender pictures and BIMI", criteria BI-1 to BI-9):
// the logo checked against SVG Tiny Portable/Secure, served at a public
// address, the record to publish, and its check.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// goodLogo is a logo as BIMI's profile wants it: tiny-ps, 1.2, a title, square.
const goodLogo = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" version="1.2" baseProfile="tiny-ps" viewBox="0 0 100 100">
  <title>Example Ltd</title>
  <desc>The Example Ltd mark</desc>
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#4f46e5"/><stop offset="1" stop-color="#312e81"/></linearGradient>
    <circle id="dot" cx="0" cy="0" r="8"/>
  </defs>
  <rect width="100" height="100" fill="url(#g)"/>
  <circle cx="50" cy="50" r="30" fill="#ffffff" style="stroke:#312e81;stroke-width:2"/>
  <use xlink:href="#dot" x="50" y="50" fill="#4f46e5"/>
  <use href="#dot" x="20" y="80" fill="#4f46e5"/>
</svg>`

// BI-1: a logo made as the profile says is taken, with or without the XML
// declaration, and with a size given as width and height alone.
func TestBIMILogoGood(t *testing.T) {
	for name, svg := range map[string]string{
		"with gradients, uses and a description": goodLogo,
		"without the declaration":                strings.SplitN(goodLogo, "\n", 2)[1],
		"square by width and height": `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" width="512" height="512">` +
			`<title>Example</title><rect width="512" height="512" fill="#fff"/><path d="M10 10h100v100z" fill="#000"/></svg>`,
		// A byte order mark, as some editors save one, is not a reason to refuse.
		"with a UTF-8 byte order mark": "\uFEFF" + goodLogo,
		// Licence and authorship in RDF, Dublin Core and Creative Commons, as editors write them.
		"with RDF metadata": strings.Replace(goodLogo, "<defs>", `<metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" `+
			`xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:cc="http://creativecommons.org/ns#"><cc:Work rdf:about="">`+
			`<dc:title>Example Ltd</dc:title><cc:license rdf:resource="https://creativecommons.org/licenses/by/4.0/"/></cc:Work></rdf:RDF></metadata><defs>`, 1),
		"with a plain style sheet": strings.Replace(goodLogo, "</defs>", `<style>.a{fill:#4f46e5}</style></defs>`, 1),
	} {
		if err := ValidateBIMILogo([]byte(svg)); err != nil {
			t.Errorf("BI-1 %s: refused: %v", name, err)
		}
	}
}

// BI-2: everything the profile forbids is refused with one plain sentence
// saying what is wrong.
func TestBIMILogoRefused(t *testing.T) {
	swap := func(old, new string) string {
		if !strings.Contains(goodLogo, old) {
			t.Fatalf("the good logo has no %q", old)
		}
		return strings.Replace(goodLogo, old, new, 1)
	}
	root := `xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" version="1.2" baseProfile="tiny-ps" viewBox="0 0 100 100"`
	cases := []struct {
		name, svg string
		say       string // in the sentence
	}{
		{"a script", swap("</svg>", `<script>alert(1)</script></svg>`), "script"},
		{"an event handler", swap(`<rect width`, `<rect onclick="alert(1)" width`), "onclick"},
		{"an onload on the root", swap(`viewBox="0 0 100 100">`, `viewBox="0 0 100 100" onload="alert(1)">`), "onload"},
		{"an outside picture", swap("</svg>", `<image width="10" height="10" xlink:href="https://cdn.example.com/a.png"/></svg>`), "picture"},
		{"an embedded picture", swap("</svg>", `<image width="10" height="10" href="data:image/png;base64,iVBORw0KGgo="/></svg>`), "picture"},
		{"an outside reference in a use", swap(`xlink:href="#dot"`, `xlink:href="https://evil.example/sprite.svg#dot"`), "https://evil.example/sprite.svg#dot"},
		{"an outside reference in a fill", swap(`fill="url(#g)"`, `fill="url(https://evil.example/p.svg#g)"`), "evil.example"},
		{"an outside reference in a style", swap(`style="stroke:#312e81;stroke-width:2"`, `style="fill:url('https://evil.example/x.svg#a')"`), "evil.example"},
		{"an import in a style sheet", swap("</defs>", `<style>@import url(https://evil.example/s.css);</style></defs>`), "evil.example"},
		{"a link", swap("</svg>", `<a xlink:href="https://example.com"><rect width="1" height="1"/></a></svg>`), "link"},
		{"an animation", swap("</svg>", `<animate attributeName="r" from="1" to="9" dur="1s"/></svg>`), "animat"},
		{"a motion", swap("</svg>", `<animateMotion path="M0 0L10 10" dur="1s"/></svg>`), "animat"},
		{"a set", swap("</svg>", `<set attributeName="fill" to="red" begin="1s"/></svg>`), "animat"},
		{"a foreign object", swap("</svg>", `<foreignObject width="10" height="10"><p xmlns="http://www.w3.org/1999/xhtml">hi</p></foreignObject></svg>`), "foreignObject"},
		{"the plain tiny profile", swap(`baseProfile="tiny-ps"`, `baseProfile="tiny"`), "tiny-ps"},
		{"no profile", swap(` baseProfile="tiny-ps"`, ``), "tiny-ps"},
		{"version 1.1", swap(`version="1.2"`, `version="1.1"`), "1.2"},
		{"not square", swap(`viewBox="0 0 100 100"`, `viewBox="0 0 200 100"`), "square"},
		{"no size at all", swap(` viewBox="0 0 100 100"`, ``), "square"},
		{"x and y on the root", swap(`viewBox="0 0 100 100">`, `viewBox="0 0 100 100" x="0px" y="0px">`), "x"},
		{"no title", swap("<title>Example Ltd</title>", ""), "title"},
		{"an empty title", swap("<title>Example Ltd</title>", "<title>  </title>"), "title"},
		{"a title only inside a group", swap("<title>Example Ltd</title>", "<g><title>Example Ltd</title></g>"), "title"},
		{"two titles", swap("<title>Example Ltd</title>", "<title>Example</title><title>Ltd</title>"), "title"},
		{"too big", swap("</svg>", "<!--"+strings.Repeat("x", MaxBIMILogoBytes)+"--></svg>"), "32 KB"},
		{"a doctype with an entity", `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY a "aaaa">]><svg ` + root + `><title>X</title><text>&a;</text></svg>`, "DOCTYPE"},
		{"a style sheet instruction", `<?xml version="1.0"?><?xml-stylesheet href="https://evil.example/s.css"?><svg ` + root + `><title>X</title></svg>`, "outside"},
		{"an editor's own element", swap("</svg>", `<sodipodi:namedview xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd"/></svg>`), "namedview"},
		{"not SVG at all", "\x89PNG\r\n\x1a\nnot a picture", "SVG"},
		{"not well formed", `<svg ` + root + `><title>X</title><rect></svg>`, "SVG"},
		{"another top element", `<html xmlns="http://www.w3.org/1999/xhtml"><title>X</title></html>`, "<svg>"},
		{"svg outside the SVG namespace", `<svg version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>X</title></svg>`, "namespace"},
		{"empty", "", "SVG"},

		// Anything inside <metadata> but RDF, Dublin Core and Creative Commons
		// (review of 28 December 2026: it used to pass unchecked).
		{"an XHTML script in the metadata", swap("<defs>", `<metadata><h:script xmlns:h="http://www.w3.org/1999/xhtml">alert(1)</h:script></metadata><defs>`), "metadata"},
		{"an XHTML picture with onerror in the metadata", swap("<defs>", `<metadata><h:img xmlns:h="http://www.w3.org/1999/xhtml" src="x" onerror="alert(1)"/></metadata><defs>`), "metadata"},
		{"an XHTML style sheet in the metadata", swap("<defs>", `<metadata><h:style xmlns:h="http://www.w3.org/1999/xhtml">@import url(https://evil.example/s.css);</h:style></metadata><defs>`), "metadata"},
		{"an XHTML link in the metadata", swap("<defs>", `<metadata><h:link xmlns:h="http://www.w3.org/1999/xhtml" rel="stylesheet" href="https://evil.example/s.css"/></metadata><defs>`), "metadata"},
		{"an SVG script in the metadata", swap("<defs>", `<metadata><script>alert(1)</script></metadata><defs>`), "script"},
		{"an event handler on RDF in the metadata", swap("<defs>", `<metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" onload="alert(1)"/></metadata><defs>`), "onload"},
		{"a script address in RDF", swap("<defs>", `<metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="javascript:alert(1)"/></rdf:RDF></metadata><defs>`), "javascript"},
		// Only the profile's elements and attributes.
		{"an element outside the profile", swap("</defs>", `<filter id="f"/></defs>`), "filter"},
		{"a clip path", swap("</defs>", `<clipPath id="c"><rect width="1" height="1"/></clipPath></defs>`), "clipPath"},
		{"an editor's attribute", swap(`<rect width`, `<rect xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" inkscape:label="bg" width`), "label"},
		{"an attribute outside the profile", swap(`<rect width`, `<rect requiredExtensions="https://evil.example/ext" width`), "requiredExtensions"},
		{"a reference from an element that takes none", swap(`<rect width`, `<rect href="#g" width`), "href"},
		{"a script address in a use", swap(`xlink:href="#dot"`, `xlink:href="javascript:alert(1)"`), "javascript"},
		// CSS that hides what it loads.
		{"an escaped url in a style", swap(`style="stroke:#312e81;stroke-width:2"`, `style="fill:u\72l(https://evil.example/x.svg#a)"`), "backslash"},
		{"an escaped import", swap("</defs>", `<style>@\69mport "https://evil.example/s.css";</style></defs>`), "backslash"},
		{"an import by a plain string", swap("</defs>", `<style>@import "https://evil.example/s.css";</style></defs>`), "evil.example"},
		{"another @ rule", swap("</defs>", `<style>@font-face{font-family:x;src:local(y)}</style></defs>`), "@"},
		{"image-set in a style", swap(`style="stroke:#312e81;stroke-width:2"`, `style="fill:image-set('https://evil.example/a.png' 1x)"`), "image-set"},
		{"src() in a fill", swap(`fill="#ffffff"`, `fill="src(https://evil.example/a.png)"`), "src("},
		{"an escape in a presentation attribute", swap(`fill="#ffffff"`, `fill="u\72l(https://evil.example/a.svg#a)"`), "backslash"},
		{"an import split by CDATA", swap("</defs>", `<style><![CDATA[@imp]]><![CDATA[ort url(https://evil.example/s.css);]]></style></defs>`), "evil.example"},
		{"an import split by a comment", swap("</defs>", `<style>@imp<!-- x -->ort url(https://evil.example/s.css);</style></defs>`), "evil.example"},
		{"a url split by a CSS comment", swap("</defs>", `<style>.a{fill:url(/**/https://evil.example/p.svg#g)}</style></defs>`), "evil.example"},
		// UTF-16, which the profile's readers need not take.
		{"UTF-16", string(utf16le("\uFEFF" + goodLogo)), "SVG"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateBIMILogo([]byte(c.svg))
			if err == nil {
				t.Fatalf("BI-2: %s is refused", c.name)
			}
			var refused *apperrors.AppError
			if !errors.As(err, &refused) || refused.Code != apperrors.CodeBadRequest {
				t.Fatalf("BI-2: a refusal is a 400 with a sentence: %v", err)
			}
			sentence := refused.Message
			if !strings.Contains(strings.ToLower(sentence), strings.ToLower(c.say)) {
				t.Errorf("BI-2: the refusal of %s says %q: %q", c.name, c.say, sentence)
			}
			if !strings.HasSuffix(strings.TrimSpace(sentence), ".") || strings.Contains(sentence, "xml:") || len(sentence) > 300 {
				t.Errorf("BI-2: one plain sentence: %q", sentence)
			}
		})
	}
}

// utf16le is s in UTF-16, little end first.
func utf16le(s string) []byte {
	var out []byte
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

// bimiTargetOf is the test target with a logo served at its address.
func bimiTargetOf(cert string) target {
	t := testTarget()
	t.BIMI = &bimiTarget{LogoURL: "https://" + ownHost + "/bimi/example.test.svg", CertificateURL: cert}
	return t
}

// BI-6, BI-7: the record is checked against fake DNS: it must point at the
// served logo (and the certificate, when there is one), and DMARC must be at
// quarantine or reject at 100 per cent, on the domain and its organizational
// domain.
func TestBIMICheck(t *testing.T) {
	logo := "https://" + ownHost + "/bimi/example.test.svg"
	cert := "https://certs.example.net/example.pem"
	record := func(d *dnstest.Server, values ...string) { d.SetTXT("default._bimi.example.test", values...) }
	strong := func(d *dnstest.Server) {
		d.SetTXT("_dmarc.example.test", "v=DMARC1; p=quarantine; rua=mailto:x@example.test")
	}
	cases := []struct {
		name    string
		records func(d *dnstest.Server)
		target  target
		want    CheckState
		say     string
	}{
		{"ok", func(d *dnstest.Server) { record(d, "v=BIMI1; l="+logo+"; a="); strong(d) }, bimiTargetOf(""), StateOK, ""},
		{"ok with no a= tag", func(d *dnstest.Server) { record(d, "v=BIMI1; l="+logo); strong(d) }, bimiTargetOf(""), StateOK, ""},
		{"ok with the certificate", func(d *dnstest.Server) { record(d, "v=BIMI1; l="+logo+"; a="+cert); strong(d) }, bimiTargetOf(cert), StateOK, ""},
		{"ok with reject", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l="+logo+";")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
		}, bimiTargetOf(""), StateOK, ""},
		// Google asks for pct=100 whatever the policy (B-9).
		{"reject at a fifth", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l="+logo+";")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject; pct=20")
		}, bimiTargetOf(""), StateWrong, "pct=100"},
		{"missing", strong, bimiTargetOf(""), StateMissing, ""},
		{"not a BIMI record", func(d *dnstest.Server) { record(d, "l="+logo+"; v=BIMI1"); strong(d) }, bimiTargetOf(""), StateMissing, ""},
		{"pointing elsewhere", func(d *dnstest.Server) { record(d, "v=BIMI1; l=https://cdn.example.net/logo.svg; a="); strong(d) }, bimiTargetOf(""), StateWrong, logo},
		{"without the certificate", func(d *dnstest.Server) { record(d, "v=BIMI1; l="+logo+"; a="); strong(d) }, bimiTargetOf(cert), StateWrong, cert},
		{"an old certificate", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l="+logo+"; a=https://certs.example.net/old.pem")
			strong(d)
		}, bimiTargetOf(""), StateWrong, "a="},
		{"two records", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l="+logo+"; a=", "v=BIMI1; l=https://cdn.example.net/logo.svg")
			strong(d)
		}, bimiTargetOf(""), StateWrong, "only one"},
		{"DMARC p=none", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l="+logo+"; a=")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=none")
		}, bimiTargetOf(""), StateWrong, "p=quarantine or p=reject"},
		{"DMARC quarantine at half", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l="+logo+"; a=")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=quarantine; pct=50")
		}, bimiTargetOf(""), StateWrong, "pct=100"},
		{"no DMARC", func(d *dnstest.Server) { record(d, "v=BIMI1; l="+logo+"; a=") }, bimiTargetOf(""), StateWrong, "DMARC"},
		{"a TeamUp address without https", func(d *dnstest.Server) {
			record(d, "v=BIMI1; l=http://"+ownHost+"/bimi/example.test.svg; a=")
			strong(d)
		}, func() target {
			tg := bimiTargetOf("")
			tg.BIMI.LogoURL = "http://" + ownHost + "/bimi/example.test.svg"
			return tg
		}(), StateWrong, "https"},
	}
	// A subdomain: its organizational domain's policy counts too.
	sub := func(cert string) target {
		tg := bimiTargetOf(cert)
		tg.Domain = "mail.example.test"
		tg.BIMI.LogoURL = "https://" + ownHost + "/bimi/mail.example.test.svg"
		return tg
	}
	subLogo := "https://" + ownHost + "/bimi/mail.example.test.svg"
	cases = append(cases,
		struct {
			name    string
			records func(d *dnstest.Server)
			target  target
			want    CheckState
			say     string
		}{"a subdomain under the organization's policy", func(d *dnstest.Server) {
			d.SetTXT("default._bimi.mail.example.test", "v=BIMI1; l="+subLogo+"; a=")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject; sp=quarantine")
		}, sub(""), StateOK, ""},
		struct {
			name    string
			records func(d *dnstest.Server)
			target  target
			want    CheckState
			say     string
		}{"a subdomain whose organization says sp=none", func(d *dnstest.Server) {
			d.SetTXT("default._bimi.mail.example.test", "v=BIMI1; l="+subLogo+"; a=")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject; sp=none")
		}, sub(""), StateWrong, "sp=none"},
		struct {
			name    string
			records func(d *dnstest.Server)
			target  target
			want    CheckState
			say     string
		}{"a strong subdomain under a weak organization", func(d *dnstest.Server) {
			d.SetTXT("default._bimi.mail.example.test", "v=BIMI1; l="+subLogo+"; a=")
			d.SetTXT("_dmarc.mail.example.test", "v=DMARC1; p=reject")
			d.SetTXT("_dmarc.example.test", "v=DMARC1; p=none")
		}, sub(""), StateWrong, "example.test"},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := dnstest.Start(t)
			tc.records(d)
			r := NewResolver([]string{d.Addr()})
			r.Timeout = 2 * time.Second
			c := checkBIMI(context.Background(), r, tc.target)
			if c.Record != "bimi" || c.State != tc.want {
				t.Errorf("BI-6: %s: %s %s, want %s (found %q, fix %q)", tc.name, c.Record, c.State, tc.want, c.Found, c.Fix)
			}
			wantRecord := "TXT " + BIMIName(tc.target.Domain) + " = v=BIMI1; l=" + tc.target.BIMI.LogoURL + "; a=" + tc.target.BIMI.CertificateURL
			if c.Expected != wantRecord {
				t.Errorf("BI-6: expects %q, got %q", wantRecord, c.Expected)
			}
			if c.State != StateOK && c.Fix == "" {
				t.Errorf("BI-6: says how to fix it: %+v", c)
			}
			if tc.say != "" && !strings.Contains(c.Found+" "+c.Fix+" "+c.Note, tc.say) {
				t.Errorf("BI-6: says %q: %+v", tc.say, c)
			}
		})
	}

	// A question nobody answers is "error", never red.
	d := dnstest.Start(t)
	d.Drop("default._bimi.example.test")
	r := NewResolver([]string{d.Addr()})
	r.Timeout = 500 * time.Millisecond
	if c := checkBIMI(context.Background(), r, bimiTargetOf("")); c.State != StateError {
		t.Errorf("BI-6: a timeout is error: %+v", c)
	}

	// Seen by one DNS server and not yet by the other: still spreading, OK.
	fresh, stale := dnstest.Start(t), dnstest.Start(t)
	fresh.SetTXT("default._bimi.example.test", "v=BIMI1; l="+logo+"; a=")
	fresh.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
	stale.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
	both := NewResolver([]string{stale.Addr(), fresh.Addr()})
	both.Timeout = 2 * time.Second
	if c := withSpreading(checkBIMI)(context.Background(), both, bimiTargetOf("")); c.State != StateOK || !strings.Contains(c.Note, SentenceSpreading) {
		t.Errorf("BI-6: a record some servers have is still spreading: %+v", c)
	}
}

// bimiBody is the body PUT /domains/:id/bimi takes.
func bimiBody(svg, cert string) map[string]any {
	b := map[string]any{"certificateUrl": cert}
	if svg != "" {
		b["svg"] = svg
	}
	return b
}

// BI-3, BI-4: an administrator uploads the logo for a proved domain and is
// shown the record to publish; anybody else is refused, and so is a bad file
// or a certificate address that is not HTTPS.
func TestBIMIUpload(t *testing.T) {
	w := newWorld(t, false)
	id := w.domainRow("bimi-"+strings.ToLower(w.org.ID.String()[:8])+".example.test", true, nil)
	var name string
	if err := w.pool.QueryRow(w.ctx(), `SELECT name FROM mail_domains WHERE id = $1`, id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	path := "/domains/" + id.String() + "/bimi"

	if code, _ := w.call(w.as(w.sam), http.MethodPut, path, bimiBody(goodLogo, "")); code != http.StatusForbidden {
		t.Errorf("BI-3: without mail.manage the upload answers 403, got %d", code)
	}
	code, out := w.call(w.as(w.mia), http.MethodPut, path, bimiBody(strings.Replace(goodLogo, `baseProfile="tiny-ps"`, `baseProfile="tiny"`, 1), ""))
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "tiny-ps") {
		t.Errorf("BI-2: a wrong profile answers 400 with the sentence, got %d %v", code, out)
	}
	if code, _ := w.call(w.as(w.mia), http.MethodPut, path, bimiBody("", "")); code != http.StatusBadRequest {
		t.Errorf("BI-3: the first save needs a logo, got %d", code)
	}
	if code, out := w.call(w.as(w.mia), http.MethodPut, path, bimiBody(goodLogo, "http://certs.example.net/a.pem")); code != http.StatusBadRequest ||
		!strings.Contains(out["error"].(string), "https://") {
		t.Errorf("BI-4: a certificate address must be HTTPS, got %d %v", code, out)
	}

	d := w.must(http.StatusOK, w.as(w.mia), http.MethodPut, path, bimiBody(goodLogo, ""))
	b, _ := d["bimi"].(map[string]any)
	logoURL := "https://" + ownHost + "/bimi/" + name + ".svg"
	if b == nil || b["logoUrl"] != logoURL || b["recordName"] != "default._bimi."+name ||
		b["recordValue"] != "v=BIMI1; l="+logoURL+"; a=" || b["certificateUrl"] != "" {
		t.Fatalf("BI-3: the domain shows the logo's address and the record to add: %v", b)
	}
	if !strings.HasPrefix(b["previewUrl"].(string), "/bimi/"+name+".svg") {
		t.Errorf("BI-3: the screen previews the served file: %v", b["previewUrl"])
	}

	// The certificate alone can be changed later; the logo stays.
	cert := "https://certs.example.net/example.pem"
	d = w.must(http.StatusOK, w.as(w.mia), http.MethodPut, path, bimiBody("", cert))
	b = d["bimi"].(map[string]any)
	if b["recordValue"] != "v=BIMI1; l="+logoURL+"; a="+cert || b["certificateUrl"] != cert {
		t.Errorf("BI-4: the record names the certificate: %v", b)
	}

	var actions []string
	rows, err := w.pool.Query(w.ctx(), `SELECT action FROM audit_logs WHERE org_id = $1 AND action LIKE 'mail.bimi%' ORDER BY created_at`, w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	if len(actions) != 2 || actions[0] != "mail.bimi_changed" || actions[1] != "mail.bimi_changed" {
		t.Errorf("BI-3: each change writes one audit row: %v", actions)
	}

	// A domain not yet proved takes no logo.
	var unproved uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO mail_domains (org_id, name, verify_token) VALUES ($1, 'unproved-bimi.example.test', 'tok') RETURNING id`, w.org.ID).Scan(&unproved); err != nil {
		t.Fatal(err)
	}
	if code, _ := w.call(w.as(w.mia), http.MethodPut, "/domains/"+unproved.String()+"/bimi", bimiBody(goodLogo, "")); code != http.StatusBadRequest {
		t.Errorf("BI-3: an unproved domain takes no logo, got %d", code)
	}
}

// publicRouter is the router as cmd/teamup mounts the public logo: outside
// /api, with no session.
func publicRouter(svc *Service) *gin.Engine {
	r := gin.New()
	RegisterPublic(r, svc)
	return r
}

func fetchLogo(svc *Service, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	publicRouter(svc).ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// BI-5: the logo is served to anybody, with no session, as SVG that can be
// cached, and nothing else is.
func TestBIMIServedPublicly(t *testing.T) {
	w := newWorld(t, false)
	name := "served-" + strings.ToLower(w.org.ID.String()[:8]) + ".example.test"
	id := w.domainRow(name, true, nil)
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Code != http.StatusNotFound {
		t.Errorf("BI-5: no logo yet is 404, got %d", rec.Code)
	}
	w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody(goodLogo, ""))

	rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg")
	if rec.Code != http.StatusOK || rec.Body.String() != goodLogo {
		t.Fatalf("BI-5: the logo is served as uploaded: %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "image/svg+xml" {
		t.Errorf("BI-5: served as image/svg+xml, got %q", h.Get("Content-Type"))
	}
	if cc := h.Get("Cache-Control"); !strings.Contains(cc, "public") || !strings.Contains(cc, "max-age=") {
		t.Errorf("BI-5: cacheable by anybody, got %q", cc)
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("BI-5: an SVG of this origin is sandboxed: %v", h)
	}
	if h.Get("ETag") == "" {
		t.Errorf("BI-5: it carries an ETag")
	}
	again := httptest.NewRequest(http.MethodGet, "/bimi/"+name+".svg", nil)
	again.Header.Set("If-None-Match", h.Get("ETag"))
	rec2 := httptest.NewRecorder()
	publicRouter(w.svc).ServeHTTP(rec2, again)
	if rec2.Code != http.StatusNotModified {
		t.Errorf("BI-5: an unchanged logo answers 304, got %d", rec2.Code)
	}
	if rec := fetchLogo(w.svc, http.MethodHead, "/bimi/"+name+".svg"); rec.Code != http.StatusOK {
		t.Errorf("BI-5: HEAD answers too, got %d", rec.Code)
	}
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+strings.ToUpper(name)+".svg"); rec.Code != http.StatusOK {
		t.Errorf("BI-5: a domain is a domain in any case, got %d", rec.Code)
	}
	for _, p := range []string{"/bimi/" + name, "/bimi/" + name + ".png", "/bimi/nobody.example.test.svg", "/bimi/..%2f..%2fetc.svg"} {
		if rec := fetchLogo(w.svc, http.MethodGet, p); rec.Code != http.StatusNotFound {
			t.Errorf("BI-5: %s is 404, got %d", p, rec.Code)
		} else if !strings.Contains(p, "%2f") && !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("BI-5: a 404 is not kept by anybody: %q", rec.Header().Get("Cache-Control"))
		}
	}
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg?v=anything"); rec.Code != http.StatusOK || rec.Body.String() != goodLogo {
		t.Errorf("BI-5: a query string changes nothing, got %d", rec.Code)
	}

	// BI-13: the logo is kept in memory once read: a change made behind
	// TeamUp's back is not seen, and a change through it is seen at once.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_bimi SET svg = 'changed behind its back' WHERE domain_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Body.String() != goodLogo {
		t.Errorf("BI-13: the logo is served from memory, not read again: %q", rec.Body.String())
	}
	replaced := strings.Replace(goodLogo, "Example Ltd</title>", "Example Group</title>", 1)
	w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody("\uFEFF"+replaced, ""))
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Body.String() != replaced {
		t.Errorf("BI-13: a new logo is served at once, without its byte order mark: %q", rec.Body.String())
	}

	// Removed: gone from the address, and its check with it.
	w.svc.resolver = NewResolver([]string{w.dns.Addr()})
	w.must(http.StatusNoContent, w.as(w.mia), http.MethodDelete, "/domains/"+id.String()+"/bimi", nil)
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Code != http.StatusNotFound {
		t.Errorf("BI-5: a removed logo is 404, got %d", rec.Code)
	}
	var left int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_dns_checks WHERE domain_id = $1 AND record = 'bimi'`, id).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("BI-5: removing the logo removes its check")
	}
	var removed bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT EXISTS (SELECT 1 FROM audit_logs WHERE org_id = $1 AND action = 'mail.bimi_removed')`, w.org.ID).Scan(&removed); err != nil {
		t.Fatal(err)
	}
	if !removed {
		t.Errorf("BI-5: removing the logo writes an audit row")
	}

	// A removed domain serves nothing, whatever it held, from the moment it goes.
	w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody(goodLogo, ""))
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Code != http.StatusOK {
		t.Fatalf("BI-5: served again, got %d", rec.Code)
	}
	w.must(http.StatusNoContent, w.as(w.mia), http.MethodDelete, "/domains/"+id.String(), nil)
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Code != http.StatusNotFound {
		t.Errorf("BI-5: a removed domain's logo is 404, got %d", rec.Code)
	}
}

// BI-8: the BIMI row is one of the domain's checks once a logo is set: Check
// again runs it and stores it, and the screen finds it with the logo, not
// among the records every domain needs.
func TestBIMICheckRunsWithTheDomain(t *testing.T) {
	w := newWorld(t, false)
	name := "checked-" + strings.ToLower(w.org.ID.String()[:8]) + ".example.test"
	id := w.domainRow(name, true, nil)
	w.svc.resolver = NewResolver([]string{w.dns.Addr()})

	d := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id.String()+"/check", nil)
	if _, ok := checksOf(d)["bimi"]; ok || d["bimi"] != nil {
		t.Errorf("BI-8: without a logo there is no BIMI row: %v", d)
	}

	w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody(goodLogo, ""))
	logo := "https://" + ownHost + "/bimi/" + name + ".svg"
	w.dns.SetTXT(BIMIName(name), "v=BIMI1; l="+logo+"; a=")
	w.dns.SetTXT(DMARCName(name), "v=DMARC1; p=reject")
	// The domain is a subdomain of example.test, whose own policy counts too.
	w.dns.SetTXT(DMARCName("example.test"), "v=DMARC1; p=reject")
	w.now = w.now.Add(time.Minute)
	d = w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id.String()+"/check", nil)
	if _, ok := checksOf(d)["bimi"]; ok {
		t.Errorf("BI-8: the BIMI row is not among the records every domain needs")
	}
	b, _ := d["bimi"].(map[string]any)
	c, _ := b["check"].(map[string]any)
	if c == nil || c["record"] != "bimi" || c["state"] != "ok" {
		t.Fatalf("BI-8: the BIMI check is with the logo, and OK: %v", b)
	}
	var stored string
	if err := w.pool.QueryRow(w.ctx(), `SELECT state FROM mail_dns_checks WHERE domain_id = $1 AND record = 'bimi'`, id).Scan(&stored); err != nil || stored != "ok" {
		t.Errorf("BI-8: the result is stored: %q %v", stored, err)
	}

	// Then DMARC is weakened: the row says why the logo will not show.
	w.dns.Remove(DMARCName(name)) // SetTXT adds a record; this one replaces the strong one
	w.dns.SetTXT(DMARCName(name), "v=DMARC1; p=none")
	w.now = w.now.Add(time.Minute)
	d = w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id.String()+"/check", nil)
	c = d["bimi"].(map[string]any)["check"].(map[string]any)
	if c["state"] != "wrong" || !strings.Contains(c["fix"].(string), "p=quarantine or p=reject") {
		t.Errorf("BI-7: weak DMARC turns the row red and says why: %v", c)
	}
	// Read back later, the advice is still there.
	list := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/domains", nil)
	first := list["domains"].([]any)[0].(map[string]any)
	c = first["bimi"].(map[string]any)["check"].(map[string]any)
	if c["state"] != "wrong" || c["fix"] == "" {
		t.Errorf("BI-7: the stored row keeps its advice: %v", c)
	}
}

// BI-14: another organization's administrator cannot touch this one's logo,
// even with the domain's id: 404, as for any domain that is not theirs.
func TestBIMICrossOrganization(t *testing.T) {
	w := newWorld(t, false)
	name := "cross-" + strings.ToLower(w.org.ID.String()[:8]) + ".example.test"
	id := w.domainRow(name, true, nil)
	w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody(goodLogo, ""))

	other := testsupport.SeedOrg(t, w.pool)
	stranger := testsupport.SeedUser(t, w.pool, other, "stranger-"+uuid.NewString()[:8]+"@example.test", "admin")
	as := session{org: other.ID, user: stranger, perms: []string{"mail.manage"}}
	if code, _ := w.call(as, http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody(goodLogo, "")); code != http.StatusNotFound {
		t.Errorf("BI-14: another organization's PUT answers 404, got %d", code)
	}
	if code, _ := w.call(as, http.MethodDelete, "/domains/"+id.String()+"/bimi", nil); code != http.StatusNotFound {
		t.Errorf("BI-14: another organization's DELETE answers 404, got %d", code)
	}
	if rec := fetchLogo(w.svc, http.MethodGet, "/bimi/"+name+".svg"); rec.Code != http.StatusOK || rec.Body.String() != goodLogo {
		t.Errorf("BI-14: the logo is untouched: %d", rec.Code)
	}
}

// BI-15: a BIMI record some DNS servers already have and others not yet is
// stored with its "still spreading" note, and the screen shows it later.
func TestBIMIStoredCheckKeepsItsNote(t *testing.T) {
	w := newWorld(t, false)
	name := "spread-" + strings.ToLower(w.org.ID.String()[:8]) + ".example.test"
	id := w.domainRow(name, true, nil)
	w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id.String()+"/bimi", bimiBody(goodLogo, ""))
	fresh, stale := dnstest.Start(t), dnstest.Start(t)
	for _, d := range []*dnstest.Server{fresh, stale} {
		d.SetTXT(DMARCName(name), "v=DMARC1; p=reject")
		d.SetTXT(DMARCName("example.test"), "v=DMARC1; p=reject")
	}
	fresh.SetTXT(BIMIName(name), "v=BIMI1; l=https://"+ownHost+"/bimi/"+name+".svg; a=")
	w.svc.resolver = NewResolver([]string{stale.Addr(), fresh.Addr()})
	w.svc.resolver.Timeout = 2 * time.Second
	w.now = w.now.Add(time.Minute)
	w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id.String()+"/check", nil)
	list := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/domains", nil)
	c := list["domains"].([]any)[0].(map[string]any)["bimi"].(map[string]any)["check"].(map[string]any)
	if c["state"] != "ok" || !strings.Contains(c["note"].(string), SentenceSpreading) {
		t.Errorf("BI-15: the stored row keeps its note: %v", c)
	}
}

// BI-9: the daily recheck's notice for a BIMI record speaks of the logo, not
// of spam.
func TestBIMIRecheckMessage(t *testing.T) {
	title, _ := RecheckMessage("bimi", "example.com")
	if !strings.Contains(title, "BIMI record for example.com") || !strings.Contains(title, "logo") || strings.Contains(title, "spam") {
		t.Errorf("BI-9: %q", title)
	}
	if title, _ := RecheckMessage("dkim", "example.com"); !strings.Contains(title, "spam") {
		t.Errorf("the other records still warn of spam: %q", title)
	}
}
