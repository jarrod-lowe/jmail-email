package body

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-email/internal/header"
)

const (
	png  = "\x89PNG\r\n\x1a\n"
	gif  = "GIF89a"
	jpeg = "\xff\xd8\xff"
	webp = "RIFF\x00\x00\x00\x00WEBPVP8 "
	pdf  = "%PDF-1.7"
	svg  = `<svg xmlns="http://www.w3.org/2000/svg"></svg>`
	ics  = "BEGIN:VCALENDAR\nEND:VCALENDAR"
)

// part is a part with this type, more headers if any, and content in base64.
func part(kind, headers, content string) string {
	if kind != "" {
		kind = "Content-Type: " + kind + "\n"
	}
	return kind + headers + "Content-Transfer-Encoding: base64\n\n" + base64.StdEncoding.EncodeToString([]byte(content))
}

func attached(name string) string { return "Content-Disposition: attachment; filename=" + name + "\n" }

// describe gives a line for each file. Those with a wrong hash, or with what core refuses, fail.
func describe(t testing.TB, b Body) string {
	t.Helper()
	checkFiles(t, b)
	var lines []string
	for _, f := range b.Files {
		line := fmt.Sprintf("%s %s %q %s", f.ID, f.Role, f.Name, f.MediaType)
		if f.Charset != "" {
			line += " " + f.Charset
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// The patterns of core's api/openapi.yaml. They are written out here, so that a mistake in the code is seen.
var (
	fileID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	mediaType = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]*/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]*$`)
	charsets  = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.+-]{0,39})?$`)
	dataFile  = regexp.MustCompile(`data-file="([^"]*)"`)
)

func checkFiles(t testing.TB, b Body) {
	t.Helper()
	shown := map[string]bool{}
	for _, m := range dataFile.FindAllStringSubmatch(b.HTML, -1) {
		shown[m[1]] = true
	}
	ids := map[string]bool{}
	for _, f := range b.Files {
		hash := sha256.Sum256(f.Content)
		if f.SHA256 != hex.EncodeToString(hash[:]) {
			t.Errorf("%s has the wrong hash", f.ID)
		}
		if ids[f.ID] || !fileID.MatchString(f.ID) || len(f.MediaType) > 127 || !mediaType.MatchString(f.MediaType) || !charsets.MatchString(f.Charset) {
			t.Errorf("core would refuse %q %q %q", f.ID, f.MediaType, f.Charset)
		}
		if !utf8.ValidString(f.Name) || len(f.Name) > MaxName || strings.ContainsAny(f.Name, "/\\\x00\n\u202e") || strings.TrimSpace(f.Name) != f.Name {
			t.Errorf("bad name %q", f.Name)
		}
		if shown[f.ID] != (f.Role == contract.FileInline) {
			t.Errorf("%s is %s, but shown is %v", f.ID, f.Role, shown[f.ID])
		}
		if f.Role == contract.FileInline && !regexp.MustCompile(`^image/(png|jpeg|gif|webp)$`).MatchString(f.MediaType) {
			t.Errorf("%s is shown as %s", f.ID, f.MediaType)
		}
		ids[f.ID] = true
	}
	for id := range shown {
		if !ids[id] {
			t.Errorf("there is no file %q", id)
		}
	}
	if len(b.Files) > MaxFiles {
		t.Errorf("%d files", len(b.Files))
	}
}

func TestFiles(t *testing.T) {
	picture := part("image/png", "Content-ID: <pic>\n", png)
	page := asHTML + "<p>page<img src=cid:pic>"
	calendar := part("text/calendar; charset=utf-8; method=REQUEST", "", ics)
	for _, tt := range []struct{ name, email, want string }{
		{"nothing", "", ""},
		{"text and HTML", multi("alternative", asPlain+"plain", asHTML+"<p>html"), ""},
		{"attached", multi("mixed", asPlain+"hi", part("application/pdf", attached("a.pdf"), pdf)), `p2 attachment "a.pdf" application/pdf`},
		{"the whole email", part("application/pdf", attached("a.pdf"), pdf), `p0 attachment "a.pdf" application/pdf`},
		{"the whole email, a picture", part("image/png", "", png), `p0 attachment "" image/png`},
		{"attached text", multi("mixed", asPlain+"hi", part("text/plain; charset=iso-8859-1", attached("a.txt"), "\xe9")), `p2 attachment "a.txt" text/plain iso-8859-1`},
		{"text that is shown and has a name", multi("mixed", asPlain+"hi", "Content-Disposition: inline; filename=notes.txt\n"+asPlain+"two"), `p2 attachment "notes.txt" text/plain utf-8`},
		{"text of another kind", multi("mixed", asPlain+"hi", part("text/csv", "", "a,b")), `p2 attachment "" text/csv`},
		{"empty", multi("mixed", asPlain+"hi", part("application/pdf", "", ""), part("application/pdf", attached("a.pdf"), "")), `p3 attachment "a.pdf" application/pdf`},
		{"the same twice", multi("mixed", part("application/pdf", attached("a.pdf"), pdf), part("application/pdf", attached("a.pdf"), pdf)),
			"p1 attachment \"a.pdf\" application/pdf\np2 attachment \"a.pdf\" application/pdf"},
		{"an attached multipart", multi("mixed", asPlain+"hi", "Content-Disposition: attachment\nContent-Type: multipart/mixed; boundary=C\n\n"+inside("C", asPlain+"one", part("application/pdf", "", pdf))),
			"p2-1 attachment \"\" text/plain utf-8\np2-2 attachment \"\" application/pdf"},
		{"attached alternatives", multi("mixed", asPlain+"hi", "Content-Disposition: attachment\nContent-Type: multipart/alternative; boundary=C\n\n"+inside("C", asPlain+"one", asHTML+"two")),
			"p2-1 attachment \"\" text/plain utf-8\np2-2 attachment \"\" text/html utf-8"},

		{"a picture that is shown", multi("related", page, picture), `p2 inline "" image/png`},
		{"a picture that isn't", multi("related", asHTML+"<p>page", picture), `p2 attachment "" image/png`},
		{"a picture and no HTML", multi("mixed", asPlain+"one", picture, asPlain+"two"), `p2 attachment "" image/png`},
		{"a picture beside the page", multi("mixed", page, picture), `p2 inline "" image/png`},
		{"a picture shown twice", multi("related", page+"<img src=cid:pic>", picture), `p2 inline "" image/png`},
		{"two with one content ID", multi("related", page, picture, picture), "p2 inline \"\" image/png\np3 attachment \"\" image/png"},
		{"an ID in capitals, with escapes and a plus", multi("related", asHTML+"<img src='CID:a+b%40x'>", part("image/png", "Content-ID: <a+b@x>\n", png)), `p2 inline "" image/png`},
		{"an escaped ID", multi("related", asHTML+"<img src='cid:a%20b'>", part("image/png", "Content-ID: <a%20b>\n", png)), `p2 inline "" image/png`},
		{"JPEG labelled as PNG", multi("related", page, part("image/png", "Content-ID: <pic>\n", jpeg)), `p2 inline "" image/jpeg`},
		{"GIF with no type", multi("related", page, part("", "Content-ID: <pic>\n", gif)), `p2 inline "" image/gif`},
		{"WebP with a vague type", multi("related", page, part("application/octet-stream", "Content-ID: <pic>\n", webp)), `p2 inline "" image/webp`},
		{"SVG", multi("related", page, part("image/svg+xml", "Content-ID: <pic>\n", svg)), `p2 attachment "" image/svg+xml`},
		{"SVG labelled as PNG", multi("related", page, part("image/png", "Content-ID: <pic>\n", svg)), `p2 attachment "" image/png`},
		{"a picture labelled as text", multi("related", page, part("text/plain", "Content-ID: <pic>\n", png)), `p2 inline "" image/png`},
		{"a frame", multi("related", page, picture, asHTML+"frame"), "p2 inline \"\" image/png\np3 attachment \"\" text/html utf-8"},
		{"alternative with pictures", multi("alternative", asPlain+"plain", "Content-Type: multipart/related; boundary=C\n\n"+inside("C", page, picture)), `p2-2 inline "" image/png`},
		{"versions with different pictures", multi("alternative",
			"Content-Type: multipart/related; boundary=C\n\n"+inside("C", page, picture),
			"Content-Type: multipart/related; boundary=D\n\n"+inside("D", page, part("image/gif", "Content-ID: <pic>\n", gif))),
			"p1-2 attachment \"\" image/png\np2-2 inline \"\" image/gif"},
		{"pages with a picture each", multi("mixed", picture,
			"Content-Type: multipart/related; boundary=C\n\n"+inside("C", page, part("image/gif", "Content-ID: <pic>\n", gif)), page),
			"p1 inline \"\" image/png\np2-2 inline \"\" image/gif"},
		{"a page that isn't used", multi("alternative", "Content-Type: multipart/related; boundary=C\n\n"+inside("C", page, picture), asHTML+"last"), `p1-2 attachment "" image/png`},

		{"signed", multi("signed", asPlain+"hi", part("application/pkcs7-signature; name=smime.p7s", attached("smime.p7s"), "x")), ""},
		{"signed with PGP", multi("signed", asPlain+"hi", part("application/pgp-signature", "", "x")), ""},
		{"signed, with an attachment", multi("signed", "Content-Type: multipart/mixed; boundary=C\n\n"+inside("C", asPlain+"hi", part("application/pdf", attached("a.pdf"), pdf)), part("application/pgp-signature", "", "x")), `p1-2 attachment "a.pdf" application/pdf`},
		{"signed, but no signature", multi("signed", asPlain+"hi", part("application/pdf", attached("a.pdf"), pdf)), `p2 attachment "a.pdf" application/pdf`},
		{"a signature elsewhere", multi("mixed", asPlain+"hi", part("application/pgp-signature", attached("a.asc"), "x")), `p2 attachment "a.asc" application/pgp-signature`},

		{"an invite", multi("alternative", asPlain+"plain", asHTML+"html", calendar), `p3 attachment "" text/calendar utf-8`},
		{"an invite that is attached too", multi("mixed", "Content-Type: multipart/alternative; boundary=C\n\n"+inside("C", asPlain+"plain", calendar), part("application/ics; name=invite.ics", attached("invite.ics"), ics+"\r\n")),
			`p2 attachment "invite.ics" application/ics`},
		{"two that differ", multi("mixed", "Content-Type: multipart/alternative; boundary=C\n\n"+inside("C", asPlain+"plain", calendar), part("text/calendar", attached("b.ics"), ics+"x")),
			"p1-2 attachment \"\" text/calendar utf-8\np2 attachment \"b.ics\" text/calendar"},
		{"an invite twice as an alternative", multi("alternative", calendar, calendar), `p1 attachment "" text/calendar utf-8`},
		{"attached twice", multi("mixed", part("text/calendar", attached("a.ics"), ics), part("text/calendar", attached("b.ics"), ics)),
			"p1 attachment \"a.ics\" text/calendar\np2 attachment \"b.ics\" text/calendar"},
		{"AMP", multi("alternative", asPlain+"plain", part("text/x-amp-html", "", "amp"), asHTML+"html"), ""},
		{"names for alternatives", multi("alternative", "Content-Type: text/plain; name=a.txt\n\nplain", "Content-Type: text/html; name=a.html\n\nhtml"), ""},
		{"files among alternatives", multi("alternative", asPlain+"plain", "Content-Type: multipart/mixed; boundary=C\n\n"+inside("C", asHTML+"one", part("application/pdf", attached("a.pdf"), pdf), asHTML+"two")), `p2-2 attachment "a.pdf" application/pdf`},
		{"files in one that isn't used", multi("alternative", "Content-Type: multipart/mixed; boundary=C\n\n"+inside("C", asPlain+"one", part("application/pdf", "", pdf), "Content-Type: text/plain; name=notes.txt\n\nnotes"), asHTML+"html"),
			"p1-2 attachment \"\" application/pdf\np1-3 attachment \"notes.txt\" text/plain"},
		{"a file as an alternative", multi("alternative", asPlain+"plain", part("text/plain", attached("a.txt"), "x")), `p2 attachment "a.txt" text/plain`},

		{"an attached email", multi("mixed", asPlain+"hi", "Content-Type: message/rfc822\n\nSubject: =?utf-8?Q?Caf=C3=A9?= 1/2\n\ninner"), `p2 attachment "Café 1_2.eml" message/rfc822`},
		{"an attached email with a name", multi("mixed", asPlain+"hi", "Content-Type: message/rfc822; name=x.eml\n\nSubject: a\n\ninner"), `p2 attachment "x.eml" message/rfc822`},
		{"an attached email with no subject", multi("mixed", asPlain+"hi", "Content-Type: message/rfc822\n\nTo: a\n\ninner"), `p2 attachment "" message/rfc822`},
		{"digest", multi("digest", "\nSubject: a\n\ninner", "Content-Type: message/rfc822\n\nSubject: b\n\ninner"), "p1 attachment \"a.eml\" message/rfc822\np2 attachment \"b.eml\" message/rfc822"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := parse(t, tt.email)
			if got := describe(t, b); got != tt.want || b.Truncated || b.Lossy {
				t.Errorf("Truncated %v, Lossy %v, got\n%s\nwant\n%s", b.Truncated, b.Lossy, got, tt.want)
			}
		})
	}
}

func TestFileContent(t *testing.T) {
	b := parse(t, multi("mixed", asPlain+"hi", part("text/plain; charset=iso-8859-1", attached("a.txt"), "\xe9\r\n\x00")))
	if len(b.Files) != 1 || string(b.Files[0].Content) != "\xe9\r\n\x00" {
		t.Errorf("the content was changed: %+v", b.Files)
	}
}

func TestFileTypes(t *testing.T) {
	for _, tt := range []struct{ kind, content, want string }{
		{"application/pdf", "x", "application/pdf"},
		{"APPLICATION/PDF", "x", "application/pdf"},
		{"application/zip", pdf, "application/zip"},
		{"application/octet-stream", pdf, "application/pdf"},
		{"Binary/Octet-Stream", pdf, "application/pdf"},
		{"application/x-download", pdf, "application/pdf"},
		{"application/octet-stream", "\x00\x01", "application/octet-stream"},
		{"application/octet-stream", "", "application/octet-stream"},
		{"", pdf, "application/pdf"},
		{"", "hello", "text/plain utf-8"},
		{"pdf", pdf, "application/pdf"},
		{"*/*", pdf, "application/pdf"},
		{"application/" + strings.Repeat("x", 200), pdf, "application/pdf"},
		{"text/csv; charset=\"utf 8\"", "x", "text/csv"},
		{"text/csv; charset=utf-8; charset=utf-8", "x", "text/csv utf-8"},
		{"application/pdf; charset=utf-8", "x", "application/pdf"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			b := parse(t, multi("mixed", asPlain+"hi", part(tt.kind, attached("a"), tt.content)))
			if got, want := describe(t, b), `p2 attachment "a" `+tt.want; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestFileNames(t *testing.T) {
	long := strings.Repeat("é", 200)
	for _, tt := range []struct{ name, params, want string }{
		{"plain", `filename=a.pdf`, "a.pdf"},
		{"spaces", `filename=my file.pdf`, "my file.pdf"},
		{"encoded word", `filename="=?utf-8?Q?a_b?= =?utf-8?Q?c.pdf?="`, "a bc.pdf"},
		{"in pieces", `filename*0*=utf-8''%C4%81; filename*1="b.pdf"`, "āb.pdf"},
		{"Japanese", `filename*=shift_jis''%83e%83X%83g.pdf`, "テスト.pdf"},
		{"UTF-8 as it is", "filename=\"ā.pdf\"", "ā.pdf"},
		{"windows-1252 as it is", "filename=\"\xe9\x80.pdf\"", "é€.pdf"},
		{"decomposed", "filename=\"e\u0301.pdf\"", "é.pdf"},
		{"a Windows path", `filename="C:\\Users\\me\\a.pdf"`, "a.pdf"},
		{"a path", `filename="../../etc/passwd"`, "passwd"},
		{"only a path", `filename="../"`, ""},
		{"disguised", "filename=\"invoice\u202efdp.exe\"", "invoicefdp.exe"},
		{"padded", "filename=\" a.pdf \u200b     .exe \"", "a.pdf .exe"},
		{"control characters", `filename="=?utf-8?Q?a=00=0A=7Fb.pdf?="`, "a b.pdf"},
		{"nothing to see", "filename=\"\u200b\"", ""},
		{"too long", `filename="` + long + `.pdf"`, strings.Repeat("é", 125) + ".pdf"},
		{"too long, and all ending", `filename="a.` + long + `"`, "a." + strings.Repeat("é", 126)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := parse(t, multi("mixed", part("application/pdf", "Content-Disposition: attachment; "+tt.params+"\n", pdf)))
			if describe(t, b); len(b.Files) != 1 || b.Files[0].Name != tt.want {
				t.Errorf("got %+v, want %q", b.Files, tt.want)
			}
		})
	}
}

// What is damaged is kept as far as it could be read, and the email is Lossy.
func TestDamagedFiles(t *testing.T) {
	for _, tt := range []struct {
		name, email string
		lossy       bool
	}{
		{"rubbish in it", multi("mixed", asPlain+"hi", "Content-Type: application/pdf\nContent-Transfer-Encoding: base64\n\nJVBE**Ri0=\n"), true},
		{"damaged, and in a part that isn't shown", multi("related", asHTML+"hi", "Content-Type: application/pdf\nContent-Transfer-Encoding: base64\n\nJVBE**Ri0=\n"), true},
		{"an unknown encoding", multi("mixed", asPlain+"hi", "Content-Type: application/pdf\nContent-Transfer-Encoding: x\n\n%PDF-"), true},
		{"text in an odd charset", multi("mixed", asPlain+"hi", "Content-Type: text/csv; charset=x-foo\n"+attached("a")+"\n\xe9\x81%PDF-"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := parse(t, tt.email)
			if describe(t, b); len(b.Files) != 1 || !bytes.HasSuffix(b.Files[0].Content, []byte("%PDF-")) || b.Lossy != tt.lossy {
				t.Errorf("got %+v", b)
			}
		})
	}
}

func TestFileLimits(t *testing.T) {
	picture := part("image/png", "Content-ID: <pic>\n", png)
	whole := multi("related", asHTML+"<img src=cid:pic>hi", picture, part("application/pdf", "", strings.Repeat(pdf, 100)))
	b, err := parseFrom(strings.NewReader(whole), 600, MaxText)
	if got, want := describe(t, b), `p2 attachment "" image/png`; err != nil || !b.Truncated || got != want {
		t.Errorf("cut short: %v, got %s, Truncated %v", err, got, b.Truncated)
	}

	many := func(n int) string {
		parts := []string{asHTML + "<img src=cid:pic>hi", picture}
		for len(parts) <= n {
			parts = append(parts, part("application/pdf", "", pdf))
		}
		return multi("related", parts...)
	}
	for n, truncated := range map[int]bool{MaxFiles: false, MaxFiles + 1: true} {
		b := parse(t, many(n))
		if describe(t, b); b.Truncated != truncated || len(b.Files) != MaxFiles || b.HTML == "" != truncated {
			t.Errorf("%d files: got %d, Truncated %v", n, len(b.Files), b.Truncated)
		}
	}
	// These pictures are files only because the HTML shows them, and without the HTML there are no longer too many.
	odd := []string{asHTML + "<img src=cid:a><img src=cid:b>hi", part("text/x", "Content-ID: <a>\n", png), part("text/x", "Content-ID: <b>\n", png)}
	for range MaxFiles - 1 {
		odd = append(odd, part("application/pdf", "", pdf))
	}
	b = parse(t, multi("alternative", odd...))
	if describe(t, b); !b.Truncated || len(b.Files) != MaxFiles-1 {
		t.Errorf("two shown and %d others: got %d, Truncated %v", MaxFiles-1, len(b.Files), b.Truncated)
	}
	if b := parse(t, many(MaxParts)); len(b.Files) != 0 || !b.Truncated {
		t.Errorf("with a part too many, got %d files", len(b.Files))
	}
}

// Files must cost little more than reading the email does, whatever they are.
func TestFileCost(t *testing.T) {
	const size = 1 << 21 // CI's race detector makes it many times slower
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	many := func(part string) string {
		parts := make([]string, 200)
		for i := range parts {
			parts[i] = part
		}
		return multi("mixed", parts...)
	}
	for name, email := range map[string]string{
		"one big":         multi("mixed", part("application/pdf", attached("a.pdf"), fill(pdf))),
		"a big calendar":  multi("alternative", part("text/calendar", "", fill(ics+"\n")), part("text/calendar", "", fill(ics+"\n"))),
		"vague types":     many(part("", "", strings.Repeat("<a>{", 500))),
		"attached emails": many("Content-Type: message/rfc822\n\n" + strings.Repeat("To: <a@b>, <\n", 150) + "Subject: x\n"),
		"long subjects":   many("Content-Type: message/rfc822\n\nSubject: " + strings.Repeat("=?utf-8?Q?=41?=", 130)),
		"a long name":     multi("mixed", part("application/pdf", attached(`"`+strings.Repeat("e\u0301\u200d", size/20)+`"`), pdf)),
		"one content ID":  multi("mixed", append([]string{asHTML + strings.Repeat("<img src=cid:x>", 50000)}, strings.Split(strings.Repeat(part("image/png", "Content-ID: <x>\n", png)+"\x00", 900), "\x00")...)...),
		"content IDs":     asHTML + strings.Repeat("<img src=cid:x>", 1000),
	} {
		t.Run(name, func(t *testing.T) {
			r := bufio.NewReader(strings.NewReader(email))
			h, err := header.Read(r)
			if err != nil {
				t.Fatal(err)
			}
			before, start := allocated(), time.Now()
			b, err := Read(r, h)
			used, took := allocated()-before, time.Since(start)
			t.Logf("%d KB took %d MB in %v", len(email)>>10, used>>20, took)
			if describe(t, b); err != nil || took > MaxTime/4 || used > 2*MaxMemory {
				t.Errorf("%v, %d MB in %v", err, used>>20, took)
			}
		})
	}
}

// The content is what the library read, and not a copy.
func TestFilesAreNotCopied(t *testing.T) {
	const size = 8 << 20
	email := part("application/pdf", "", strings.Repeat("x", size))
	root, err := parser.ReadParts(strings.NewReader(email))
	if err != nil {
		t.Fatal(err)
	}
	before := allocated()
	files := (&walker{deadline: time.Now().Add(MaxTime)}).files(root, "")
	if used := allocated() - before; used > size/4 || len(files) != 1 || &files[0].Content[0] != &root.Content[0] {
		t.Errorf("%d KB for %d files", used>>10, len(files))
	}
}

func TestReadAgain(t *testing.T) {
	email := multi("related", asHTML+"<img src=cid:pic>", part("image/png", "Content-ID: <pic>\n", png))
	if one, two := parse(t, email), parse(t, email); !reflect.DeepEqual(one, two) {
		t.Errorf("got %+v and then %+v", one, two)
	}
}
