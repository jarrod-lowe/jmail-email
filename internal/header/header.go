// Package header reads the header block of an email that a stranger sent.
//
// Bad email is never an error. What can be read is returned, and Lossy or Truncated says that it isn't
// everything. The work grows with the size of the block, which has a limit, whatever is in it.
//
// The limits on MIME depth, the number of parts and the decoded size are in the body package.
package header

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/jarrod-lowe/jmail-email/internal/charset"
)

// MaxBytes is the most of the header block that is read. The blank line after it doesn't count.
const MaxBytes = 256 << 10

// Header is what a header block says. Where a header should be there once, the first is used.
type Header struct {
	Fields     []Field // all of them, in order
	From       []Address
	Sender     []Address
	ReplyTo    []Address
	To         []Address
	Cc         []Address
	Bcc        []Address
	Subject    string
	Date       time.Time // in UTC, or zero if there is none
	MessageID  string    // like the two below, without its angle brackets
	InReplyTo  []string
	References []string
	Lossy      bool // something couldn't be read, or only by guessing
	Truncated  bool // the end of the block wasn't read

	soleFrom bool
}

// Field is one header. Value is unfolded, but otherwise as it was written: encoded words aren't decoded.
// Bytes that aren't UTF-8 are taken as windows-1252.
type Field struct {
	Name, Value string
}

// Read reads the header block and leaves r at the first byte of the body, or anywhere if the block is
// Truncated. The only error is that of a reader that fails, and the headers so far come with it.
func Read(r *bufio.Reader) (Header, error) {
	return read(r, MaxBytes)
}

// ReadSubject gives only the subject, which takes much less work.
func ReadSubject(r *bufio.Reader) (string, error) {
	var b block
	_, err := b.read(r, MaxBytes)
	b.endField()
	return Header{Fields: b.fields}.Text("Subject"), err
}

func read(r *bufio.Reader, limit int) (Header, error) {
	var b block
	truncated, err := b.read(r, limit)
	b.endField()
	h := Header{Fields: b.fields, Lossy: b.lossy, Truncated: truncated}
	h.parse()
	h.soleFrom = h.soleFrom && !truncated && !b.odd && !(b.lf && b.crlf)
	return h, err
}

// SoleFrom gives the From address if no other parser could reasonably find another one. Only then does it say
// anything that SES's DMARC check passed, as SES may not read a strange block as this package does.
func (h Header) SoleFrom() (Address, bool) {
	if !h.soleFrom {
		return Address{}, false
	}
	return h.From[0], true
}

// Text decodes the first header with this name as text. It is empty if there is none.
func (h Header) Text(name string) string {
	return newDecoder().text(h.First(name))
}

// Links gives the http, https and mailto URLs of the first header with this name, such as List-Unsubscribe.
func (h Header) Links(name string) []string {
	var links []string
	for _, link := range bracketed(h.First(name)) {
		scheme, _, found := strings.Cut(link, ":")
		if !found {
			continue
		}
		switch strings.ToLower(scheme) {
		case "http", "https", "mailto":
			links = append(links, link)
		}
	}
	return links
}

// Keyword gives the keyword that starts the first header with this name, such as Auto-Submitted, in lower case. What
// follows it isn't part of it, and neither are comments. It is empty if there is none.
func (h Header) Keyword(name string) string {
	words := strings.Fields(entries(h.First(name))[0].bare)
	if len(words) == 0 {
		return ""
	}
	return lower(words[0])
}

// First gives the first header with this name as it was written, like Fields. It is empty if there is none.
func (h Header) First(name string) string {
	for _, f := range h.Fields {
		if strings.EqualFold(f.Name, name) {
			return f.Value
		}
	}
	return ""
}

// parse fills in the rest of h from its fields.
func (h *Header) parse() {
	d := newDecoder()
	lists := map[string]*[]Address{
		"from": &h.From, "sender": &h.Sender, "reply-to": &h.ReplyTo, "to": &h.To, "cc": &h.Cc, "bcc": &h.Bcc,
	}
	froms := 0
	for _, f := range h.Fields {
		name := strings.ToLower(f.Name)
		if list := lists[name]; list != nil {
			*list = append(*list, d.addresses(f.Value)...)
		}
		if name == "from" {
			froms++
		}
	}
	h.soleFrom = froms == 1 && len(h.From) == 1 && d.unambiguous(h.First("From"))

	h.Subject = d.text(h.First("Subject"))
	if date := d.text(h.First("Date")); date != "" {
		sent, err := mail.ParseDate(date)
		if err != nil {
			d.lossy = true
		} else {
			h.Date = sent.UTC()
		}
	}
	if ids := messageIDs(h.First("Message-ID")); len(ids) > 0 {
		h.MessageID = ids[0]
	}
	h.InReplyTo = messageIDs(h.First("In-Reply-To"))
	h.References = messageIDs(h.First("References"))
	h.Lossy = h.Lossy || d.lossy
}

// messageIDs gives the IDs in value. In-Reply-To may have prose too, whose words must not be taken for IDs.
func messageIDs(value string) []string {
	if ids := bracketed(value); ids != nil {
		return ids
	}
	var ids []string
	words := strings.Fields(value)
	for _, word := range words {
		id := squeeze(strings.Trim(word, "<>"))
		if id != "" && (len(words) == 1 || strings.Contains(id, "@")) {
			ids = append(ids, id)
		}
	}
	return ids
}

var brackets = regexp.MustCompile(`<([^<>]*)>`)

// bracketed gives what is in each <...>, without the space that folding left there.
func bracketed(value string) []string {
	var all []string
	for _, match := range brackets.FindAllStringSubmatch(value, -1) {
		if s := squeeze(match[1]); s != "" {
			all = append(all, s)
		}
	}
	return all
}

// block is a header block while its lines are read.
type block struct {
	fields   []Field
	value    []byte // of the last field, whose name is in fields already
	open     bool   // the last field may go on
	lossy    bool
	odd      bool // another parser might find other fields in it
	lf, crlf bool // the line endings in it
}

// read reads lines up to the blank one, and says if it stopped before that.
func (b *block) read(r *bufio.Reader, limit int) (truncated bool, err error) {
	var line []byte
	for size := 0; ; {
		line, err = readLine(r, line[:0], limit-size)
		if err != nil && !errors.Is(err, io.EOF) {
			return true, err
		}
		text, crlf := bytes.CutSuffix(line, []byte("\r\n"))
		text, lf := bytes.CutSuffix(text, []byte("\n"))
		b.crlf, b.lf = b.crlf || crlf, b.lf || lf && !crlf
		if len(text) == 0 {
			return false, nil
		}
		if size += len(line); size > limit {
			return true, nil
		}
		b.add(text)
		if err != nil {
			return false, nil
		}
	}
}

// readLine appends a line to buf. It gives up soon after limit bytes.
func readLine(r *bufio.Reader, buf []byte, limit int) ([]byte, error) {
	for {
		part, err := r.ReadSlice('\n')
		buf = append(buf, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
		if len(buf) > limit {
			return buf, nil
		}
	}
}

var fieldName = regexp.MustCompile(`^[!-9;-~]+$`)

// add takes one line, which isn't empty.
func (b *block) add(line []byte) {
	b.odd = b.odd || bytes.IndexByte(line, '\r') >= 0
	if line[0] == ' ' || line[0] == '\t' {
		if b.open {
			b.value = append(b.value, line...)
			return
		}
	} else {
		b.endField()
		name, value, ok := bytes.Cut(line, []byte(":"))
		name = bytes.TrimRight(name, " \t")
		if ok && fieldName.Match(name) {
			b.fields = append(b.fields, Field{Name: string(name)})
			b.value, b.open = append(b.value[:0], value...), true
			return
		}
	}
	b.lossy, b.odd = true, true
}

// endField finishes the last field, if it is open.
func (b *block) endField() {
	if !b.open {
		return
	}
	b.open = false
	f := &b.fields[len(b.fields)-1]
	value, ok := charset.Valid(string(bytes.Trim(b.value, " \t")))
	f.Value = value
	if !ok {
		b.lossy = true
		b.odd = b.odd || strings.EqualFold(f.Name, "From")
	}
}
