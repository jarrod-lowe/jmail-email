package body

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func FuzzRead(f *testing.F) {
	for _, email := range []string{
		"Subject: x\n\nHello\n",
		multi("alternative", asPlain+"This is the plain text version.", asHTML+"<html><body><p>This is the <b>HTML</b> version.</p></body></html>"),
		multi("mixed", asPlain+"Here is the document.", "Content-Type: application/pdf\nContent-Transfer-Encoding: base64\n\nJVBERi0xLjQK"),
		multi("related; start=\"<a>\"", "Content-ID: <a>\n"+asHTML+"<div style='display:none;font-size:0'>x</div>\u00a0\u200d", "Content-Type: multipart/mixed; boundary=C\n\n--C\n\ninner"),
		"Content-Type: text/plain; charset=iso-2022-jp\nContent-Transfer-Encoding: quoted-printable\n\n=1B$B$3$s=1B(B =ZZ",
		"Content-Type: text/html\nContent-Transfer-Encoding: base64\n\nPG1ldGEgY2hhcnNldD13aW5kb3dzLTEyNTE+z/A=",
		"Content-Type: text/plain; charset=utf-16\n\n\xfe\xff\x00h\x00i",
		asHTML + "<div style='display:n&ne;'>hi",
		multi("related", asHTML+"<img src=cid:pic>", part("image/png", "Content-ID: <pic>\n", png), part("text/plain", "Content-ID: <pic>\n", gif)),
		multi("signed", multi("alternative", asPlain+"a", part("text/calendar", "", ics)), part("application/pgp-signature", "", "x")),
		multi("mixed", "Content-Type: message/rfc822\n\nSubject: a/b\n\nhi", part("", "Content-Disposition: attachment; filename*0*=utf-8''%C4%81; filename*1=\"b.pdf\"\n", pdf)),
	} {
		f.Add([]byte(email))
	}
	f.Fuzz(func(t *testing.T, email []byte) {
		b := parse(t, string(email))
		harmless(t, b.HTML)
		checkFiles(t, b)
		if !utf8.ValidString(b.Text) || strings.TrimSpace(b.Text) != b.Text {
			t.Errorf("bad text %q", b.Text)
		}
		for _, r := range b.Text {
			if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Bidi_Control, r) {
				t.Errorf("%U in %q", r, b.Text)
			}
		}
		p := b.Preview()
		if !utf8.ValidString(p) || utf8.RuneCountInString(p) > MaxPreview || strings.ContainsFunc(p, unicode.IsControl) ||
			strings.TrimSpace(p) != p || (p == "") != (b.Text == "") {
			t.Errorf("bad preview %q of %q", p, b.Text)
		}
	})
}

func FuzzSafeHTML(f *testing.F) {
	for _, attack := range attacks {
		f.Add(attack)
	}
	f.Add(`<body bgcolor=red text=ffffff style="font:1em/2 'a b',c;background:rgb(1 2 3/50%)"><img src="cid:pic@example.com"><img src=` + pixel + `>`)
	f.Fuzz(func(t *testing.T, page string) {
		harmless(t, newWalker().safe(strings.ToValidUTF8(page, "?"), "x")) // as decode gives it
	})
}
