package message

import (
	"encoding/json/v2"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"
	"github.com/jarrod-lowe/jmail-core/typekit/fakecore"

	"github.com/jarrod-lowe/jmail-email/internal/body"
)

const png = "\x89PNG\r\n\x1a\n"

const withFiles = "Message-ID: <2@example.com>\r\nFrom: a@example.com\r\nSubject: Photos\r\n" +
	"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
	"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
	"<p>Here   they are</p><img src=cid:one><script>x</script><blockquote type=cite>Send them</blockquote>\r\n" +
	"--b\r\nContent-Type: image/png\r\nContent-ID: <one>\r\n\r\n" + png + "\r\n" +
	"--b\r\nContent-Type: text/csv; charset=windows-1252\r\nContent-Disposition: attachment; filename=\"list.csv\"\r\n\r\na,\xe9\r\n" +
	"--b--\r\n"

func TestContent(t *testing.T) {
	m := build(t, delivery(), withFiles)
	c := m.Content
	if c.Display.Text != "Here they are\n\nSend them" || c.Text.Full != c.Display.Text || c.Text.Body != "Here they are" {
		t.Errorf("the texts are %q, %q and %q", c.Display.Text, c.Text.Full, c.Text.Body)
	}
	if m.Envelope.Preview != "Here they are Send them" {
		t.Errorf("the preview is %q", m.Envelope.Preview)
	}
	if strings.Contains(c.Display.HTML, "script") || !strings.Contains(c.Display.HTML, `data-file="`+m.Files[1].ID+`"`) {
		t.Errorf("the HTML is %q", c.Display.HTML)
	}
	want := []typekit.File{
		{ID: "raw", Role: contract.FileRaw, MediaType: "message/rfc822", Data: []byte(withFiles)},
		{ID: "p2", Role: contract.FileInline, MediaType: "image/png", Data: []byte(png)},
		{ID: "p3", Role: contract.FileAttachment, Name: "list.csv", MediaType: "text/csv", Charset: "windows-1252", Data: []byte("a,\xe9")},
	}
	if !reflect.DeepEqual(m.Files, want) {
		t.Errorf("the files are %+v", m.Files)
	}
	if m.Envelope.Hints != (contract.Hints{}) {
		t.Errorf("the hints are %+v", m.Envelope.Hints)
	}
}

func TestBodyHints(t *testing.T) {
	const start = "Content-Type: multipart/mixed; boundary=b\r\n\r\n"
	for name, tc := range map[string]struct {
		raw   string
		hints contract.Hints
	}{
		"bad base64":     {"Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\nSGVsbG8*!!\r\n", contract.Hints{Lossy: true}},
		"too many parts": {start + strings.Repeat("--b\r\n\r\nx\r\n", body.MaxParts+1), contract.Hints{Truncated: true}},
	} {
		if got := build(t, delivery(), tc.raw).Envelope.Hints; got != tc.hints {
			t.Errorf("%s: the hints are %+v, want %+v", name, got, tc.hints)
		}
	}
}

// Where the body begins isn't known then, and the rest of the header is no text.
func TestNoTextAfterACutHeader(t *testing.T) {
	m := build(t, delivery(), "X: "+strings.Repeat("x ", 300_000)+"\r\n\r\nHello")
	if m.Content.Display.Text != "" || m.Envelope.Preview != "" || len(m.Files) != 1 {
		t.Errorf("there is a text of %d characters, and %d files", len(m.Content.Display.Text), len(m.Files))
	}
}

func contentSize(t *testing.T, c contract.Content) int {
	t.Helper()
	c.ContractVersion = contract.Version
	data, err := json.Marshal(c, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return len(data)
}

func TestLongTexts(t *testing.T) {
	const n = 400_000
	quoted := strings.Repeat("> old\n", n/6)
	for name, tc := range map[string]struct {
		b          body.Body
		html, text bool // whether they become files
	}{
		"all fits":                 {body.Body{Text: "hi", Short: "hi", HTML: strings.Repeat("<", 990_000)}, false, false},
		"the HTML doesn't":         {body.Body{Text: "hi", Short: "hi", HTML: strings.Repeat(`"`, 500_000)}, true, false},
		"the HTML and the text":    {body.Body{Text: strings.Repeat("ā", n), Short: strings.Repeat("ā", n), HTML: "<p>"}, true, true},
		"the text alone":           {body.Body{Text: strings.Repeat("\"\n", n), Short: strings.Repeat("\"\n", n)}, false, true},
		"the text without quoting": {body.Body{Text: "new\n" + quoted + quoted, Short: "new"}, false, true},
		"four bytes a character":   {body.Body{Text: strings.Repeat("🙂", n), Short: strings.Repeat("🙂", n)}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			var trim trimmer
			c, files, err := trim.content(tc.b, contract.Content{Text: contract.Text{Subject: "Lunch"}})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Validate(); err != nil {
				t.Error(err)
			}
			byID := map[string]typekit.File{}
			for _, f := range files {
				byID[f.ID] = f
			}
			html, hasHTML := byID["html"]
			text, hasText := byID["text"]
			if hasHTML != tc.html || hasText != tc.text || trim.cut != (tc.html || tc.text) {
				t.Fatalf("the files are %d, and cut is %v", len(files), trim.cut)
			}
			if tc.html && (string(html.Data) != tc.b.HTML || html.Role != contract.FileBody || html.MediaType != "text/html" ||
				html.Charset != "utf-8" || c.Display.HTML != "") || !tc.html && c.Display.HTML != tc.b.HTML {
				t.Error("the HTML is not whole, in one place")
			}
			if c.Display.Text != c.Text.Full || !strings.HasPrefix(tc.b.Text, c.Text.Full) || !strings.HasPrefix(tc.b.Short, c.Text.Body) {
				t.Error("the texts are not the beginning of the email's")
			}
			if !tc.text {
				if c.Text.Full != tc.b.Text || c.Text.Body != tc.b.Short {
					t.Error("a text was cut")
				}
				return
			}
			if string(text.Data) != tc.b.Text || text.Role != contract.FileBody || text.MediaType != "text/plain" || text.Charset != "utf-8" {
				t.Error("the file isn't the whole text")
			}
			if got := contentSize(t, c); got < contract.MaxContentBytes-40 {
				t.Errorf("content.json has only %d bytes", got)
			}
		})
	}
}

// At the limit nothing moves, and one byte more moves the HTML.
func TestContentAtTheLimit(t *testing.T) {
	for more := range 2 {
		var trim trimmer
		empty := contentSize(t, contract.Content{Display: contract.Display{Text: "hi", HTML: "x"}, Text: contract.Text{Body: "hi", Full: "hi"}}) - 1
		html := strings.Repeat("x", contract.MaxContentBytes-empty+more)
		c, files, err := trim.content(body.Body{Text: "hi", Short: "hi", HTML: html}, contract.Content{})
		if err != nil || len(files) != more || trim.cut != (more == 1) {
			t.Errorf("%d over the limit: %d files, cut is %v, %v", more, len(files), trim.cut, err)
		}
		if err := c.Validate(); err != nil {
			t.Error(err)
		}
	}
}

// The raw email, two long texts and as many others as an email can have are what core takes.
func TestMostFiles(t *testing.T) {
	var raw strings.Builder
	raw.WriteString("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\n")
	raw.WriteString(strings.Repeat("<p>hello</p>\n", 100_000))
	name := strings.Repeat(`\"`, body.MaxName)
	for range body.MaxFiles {
		raw.WriteString("\r\n--b\r\nContent-Type: application/pdf; name=\"" + name + "\"\r\n\r\nx")
	}
	m := build(t, delivery(), raw.String()+"\r\n--b--\r\n")
	if len(m.Files) != 1000 || m.Files[1].ID != "html" || m.Files[2].ID != "text" || len(m.Files[3].Name) != body.MaxName {
		t.Errorf("there are %d files, then %s and %s", len(m.Files), m.Files[1].ID, m.Files[2].ID)
	}
}

// The parser has a time limit, so another try can read more or less of the same email. Core must still take it.
func TestAnotherTryWithOtherFiles(t *testing.T) {
	core := fakecore.New(t)
	client := register(t, core)
	first, second := build(t, delivery(), withFiles), build(t, delivery(), withFiles)
	first.Files = first.Files[:2]
	first.Content.Display.HTML = ""

	core.Fail(typekit.CallCommit, http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable)
	if _, err := client.Store(t.Context(), "account1", first); err == nil {
		t.Fatal("the first try didn't fail")
	}
	if _, err := client.Store(t.Context(), "account1", second); err != nil {
		t.Fatal(err)
	}
	got := core.Messages()
	if len(got) != 1 || len(got[0].Files) != 3 || got[0].Content.Display.HTML == "" {
		t.Errorf("core has %d messages, and not the second try's files", len(got))
	}
	// Once it is stored, a try that read something else changes nothing.
	if _, err := client.Store(t.Context(), "account1", first); err != nil || len(core.Messages()) != 1 || len(core.Messages()[0].Files) != 3 {
		t.Errorf("a later try: %v", err)
	}
}

func FuzzFitting(f *testing.F) {
	f.Add("a\"ā\n🙂", 5)
	f.Fuzz(func(t *testing.T, text string, most int) {
		text = strings.ToValidUTF8(text, "")
		most = min(max(most, 0), 1000)
		got := fitting(text, most)
		if !strings.HasPrefix(text, got) || size(got) > most || strings.ToValidUTF8(got, "") != got {
			t.Errorf("%s in %d gives %s", strconv.Quote(text), most, strconv.Quote(got))
		}
		if next := text[len(got):]; next != "" && size(got+first(next, 1)) <= most {
			t.Errorf("%s in %d gives only %s", strconv.Quote(text), most, strconv.Quote(got))
		}
	})
}
