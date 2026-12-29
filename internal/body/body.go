// Package body reads the text of an email that a stranger sent, as a person would see it.
//
// Bad email is never an error. What can be read is returned, and Lossy or Truncated says that it isn't
// everything. The work and the memory have limits, whatever is in the email.
//
// Text that a style sheet hides is still there, and so is text with no size or in the colour of its background.
package body

import (
	"errors"
	"io"
	"math"
	"runtime/metrics"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jhillyerd/enmime/v2"
	"github.com/jhillyerd/enmime/v2/mediatype"
	htmlcharset "golang.org/x/net/html/charset"

	"github.com/jarrod-lowe/jmail-email/internal/charset"
	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// The limits. Past MaxParts there is no text at all, and past the others there is what came before.
const (
	MaxBytes = 40 << 20         // of the body: all that SES takes. Decoding it never makes it bigger
	MaxText  = 2 << 20          // of all the text that is looked at, before its charset is decoded
	MaxParts = 1000             // as many as the files that core takes
	MaxDepth = 10               // of multiparts in one another
	MaxTime  = 10 * time.Second // for all of it

	// MaxMemory is the most that the libraries may allocate for the body, and again for each HTML text, on top
	// of overhead times what they read. Real email takes much less. Without it, a page that leaves many
	// elements open gets a tree hundreds of times its size, and so do the errors of bad base64.
	MaxMemory = 64 << 20
	overhead  = 4
)

// Body is what an email says. Attachments and attached messages aren't in it.
type Body struct {
	Text      string // UTF-8 with \n for line ends, and no characters that show nothing
	Lossy     bool   // something couldn't be read, or only by guessing
	Truncated bool   // a limit was passed, or r failed
}

var parser = enmime.NewParser(
	enmime.MaxMIMEParts(MaxParts),
	enmime.MaxMIMEDepth(MaxDepth),
	enmime.MaxStoredPartErrors(10),
	enmime.SkipMalformedParts(true),
	enmime.MultipartWOBoundaryAsSinglePart(true),
	enmime.SetReadPartErrorPolicy(func(*enmime.Part, error) bool { return true }), // keep what there is
	// Without a charset, and with too little text to guess one, enmime leaves the bytes as they are.
	enmime.MinCharsetDetectRunes(math.MaxInt),
	enmime.SetCustomParseMediaType(func(value string) (string, map[string]string, []string, error) {
		kind, params, invalid, err := mediatype.Parse(value)
		if err != nil {
			return "", nil, nil, nil // an error would lose the part
		}
		delete(params, "charset")
		return kind, params, invalid, nil
	}),
)

// Read reads the body from r, which is where header.Read left it. The only error is that of a reader that
// fails, and the text so far comes with it.
func Read(r io.Reader, h header.Header) (Body, error) {
	return read(r, h, MaxBytes, MaxText)
}

func read(r io.Reader, h header.Header, maxBytes, maxText int) (Body, error) {
	deadline := time.Now().Add(MaxTime)
	l := limit(r, maxBytes, deadline)

	// enmime gives up at a bad line in the header, so it gets only what it needs.
	var block strings.Builder
	for _, name := range []string{"Content-Type", "Content-Transfer-Encoding", "Content-Disposition"} {
		if value := h.First(name); value != "" {
			block.WriteString(name + ": " + value + "\r\n")
		}
	}
	root, err := parser.ReadParts(io.MultiReader(strings.NewReader(block.String()+"\r\n"), l))
	if err != nil { // too many parts, as l gives no errors
		return Body{Truncated: true}, l.err
	}

	w := walker{left: maxText, deadline: deadline}
	text, _ := w.part(root, false)
	return Body{Text: tidy(text), Lossy: w.lossy, Truncated: w.truncated || l.passed}, l.err
}

// limited ends quietly when a limit is passed or r fails, as what was read before that is to be kept. It hands
// over a little at a time, as only a reader can stop the libraries.
type limited struct {
	r        io.Reader
	left     int
	deadline time.Time
	start    uint64 // what was allocated before
	read     uint64
	passed   bool
	err      error
}

func limit(r io.Reader, size int, deadline time.Time) *limited {
	return &limited{r: r, left: size, deadline: deadline, start: allocated()}
}

func (l *limited) Read(p []byte) (int, error) {
	if l.passed || time.Now().After(l.deadline) || allocated()-l.start > MaxMemory+overhead*l.read {
		l.passed = true
		return 0, io.EOF
	}
	n, err := l.r.Read(p[:min(len(p), 512, l.left+1)]) // one more than is left, to see if there is more
	if n > l.left {
		n, l.passed = l.left, true
	}
	l.left, l.read = l.left-n, l.read+uint64(max(n, 0))
	if err != nil && !errors.Is(err, io.EOF) {
		l.passed, l.err = true, err
	}
	if l.passed {
		err = io.EOF
	}
	return n, err
}

// allocated gives the bytes that this process has allocated since it began.
func allocated() uint64 {
	s := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// walker turns parts into text.
type walker struct {
	left             int // of MaxText
	deadline         time.Time
	lossy, truncated bool
}

// part gives the text of p, and whether some of it was HTML.
func (w *walker) part(p *enmime.Part, inDigest bool) (text string, isHTML bool) {
	for _, e := range p.Errors {
		if e.Name != enmime.ErrorMissingContentType {
			w.lossy = true
		}
	}
	if strings.EqualFold(p.Disposition, "attachment") {
		return "", false
	}
	if p.FirstChild != nil {
		return w.multipart(p)
	}

	_, params, _, _ := mediatype.Parse(p.Header.Get("Content-Type")) // the parser has seen it, but not kept all
	switch kind := p.ContentType; {
	case strings.HasPrefix(kind, "multipart/"):
		if p.Boundary != "" && len(p.Content) > 0 { // enmime leaves it whole when it is too deep
			w.truncated = true
			return "", false
		}
		w.lossy = true
		return w.decode(p.Content, params["charset"], false), false
	case kind == "text/html":
		return w.html(w.decode(p.Content, params["charset"], true)), true
	case kind == "text/plain", !strings.Contains(kind, "/") && !inDigest: // a digest has messages
		return w.decode(p.Content, params["charset"], false), false
	}
	return "", false
}

// multipart gives what a mail program would show of the parts in p.
func (w *walker) multipart(p *enmime.Part) (text string, isHTML bool) {
	var parts []*enmime.Part
	for child := p.FirstChild; child != nil; child = child.NextSibling {
		parts = append(parts, child)
	}
	switch p.ContentType {
	case "multipart/alternative": // the last is the best, but one with HTML is better
		for i := len(parts) - 1; i >= 0; i-- {
			t, h := w.part(parts[i], false)
			if t = strings.TrimSpace(t); t != "" && (h || text == "") {
				text, isHTML = t, h
			}
			if isHTML {
				break
			}
		}
		return text, isHTML

	case "multipart/related": // a page and what it needs
		_, params, _, _ := mediatype.Parse(p.Header.Get("Content-Type"))
		start := strings.Trim(params["start"], "<> ")
		for i, child := range parts {
			if start != "" && child.ContentID == start {
				parts[0], parts[i] = parts[i], parts[0]
				break
			}
		}
		for _, child := range parts {
			if text, isHTML = w.part(child, false); strings.TrimSpace(text) != "" {
				break
			}
		}
		return text, isHTML
	}

	var all []string
	for _, child := range parts {
		t, h := w.part(child, p.ContentType == "multipart/digest")
		if strings.TrimSpace(t) != "" {
			all, isHTML = append(all, t), isHTML || h
		}
	}
	return strings.Join(all, "\n\n"), isHTML
}

// decode decodes the charset of a text, up to what is left of MaxText.
func (w *walker) decode(content []byte, label string, isHTML bool) string {
	if len(content) > w.left {
		w.truncated = true
		end := w.left
		for end > 0 && w.left-end < utf8.UTFMax && !utf8.RuneStart(content[end]) {
			end--
		}
		content = content[:end]
	}
	w.left -= len(content)

	label, _, _ = strings.Cut(label, ";")
	// It is certain only of a byte order mark, which is right more often than a label. Otherwise it looks for
	// what a page says, and gives windows-1252 if it doesn't know. A page that says windows-1252 itself is
	// treated the same: if its bytes are valid UTF-8, that is what they are, and not a row of odd accents.
	_, found, certain := htmlcharset.DetermineEncoding(content, "")
	if certain || label == "" && isHTML && found != "windows-1252" {
		label = found
	}
	if label == "" {
		label = "utf-8"
	}
	text, known := charset.Decode(label, string(content))
	text, valid := charset.Valid(text)
	w.lossy = w.lossy || !known || !valid
	return text
}
