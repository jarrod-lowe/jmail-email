package header

import (
	"io"
	"mime"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	encodingunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/unicode/norm"
)

// decoder decodes values, and remembers if it had to guess.
type decoder struct {
	words mime.WordDecoder
	mail  mail.AddressParser
	lossy bool
}

func newDecoder() *decoder {
	d := &decoder{}
	// It must not fail, as mime then gives up the whole header.
	d.words.CharsetReader = func(charset string, r io.Reader) (io.Reader, error) {
		content, err := io.ReadAll(r)
		return strings.NewReader(d.fromCharset(charset, string(content))), err
	}
	d.mail.WordDecoder = &d.words
	return d
}

// text decodes unstructured text, and tidies it to be one line.
func (d *decoder) text(value string) string {
	// The only error is the CharsetReader's.
	decoded, _ := d.words.DecodeHeader(ownCharsets(value))
	decoded, ok := validUTF8(decoded)
	d.lossy = d.lossy || !ok
	decoded = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, decoded)
	return strings.Join(strings.Fields(norm.NFC.String(decoded)), " ")
}

var mimeCharsets = regexp.MustCompile(`(?i)=\?(us-ascii|iso-8859-1)\?`)

// ownCharsets keeps mime from decoding two charsets itself, as it loses the bytes that they shouldn't have but
// often do. After the * goes a language, which may be empty.
func ownCharsets(value string) string {
	return mimeCharsets.ReplaceAllString(value, "=?$1*?")
}

// fromCharset decodes the content of one encoded word.
func (d *decoder) fromCharset(charset, content string) string {
	charset, _, _ = strings.Cut(charset, "*")
	enc, err := htmlindex.Get(charset)
	if enc == encodingunicode.UTF8 {
		return content // text looks for bad bytes, as a character may be split between two words
	}
	known := err == nil && enc != encoding.Replacement
	if known && charset != "us-ascii" {
		decoded, err := enc.NewDecoder().String(content)
		if err == nil && !strings.ContainsRune(decoded, utf8.RuneError) {
			return decoded
		}
		if err == nil && !utf8.ValidString(content) {
			d.lossy = true
			return decoded // most of it is right
		}
	}
	content, ok := validUTF8(content)
	d.lossy = d.lossy || !ok || charset != "us-ascii" || strings.ContainsFunc(content, notASCII)
	return content
}

func notASCII(r rune) bool { return r > unicode.MaxASCII }

// validUTF8 takes each byte that isn't UTF-8 as windows-1252. ok says that there was none.
func validUTF8(s string) (valid string, ok bool) {
	if utf8.ValidString(s) {
		return s, true
	}
	var b strings.Builder
	for i, r := range s {
		if r == utf8.RuneError && !strings.HasPrefix(s[i:], string(utf8.RuneError)) {
			r = charmap.Windows1252.DecodeByte(s[i])
		}
		b.WriteRune(r)
	}
	return b.String(), false
}

// squeeze removes all space and control characters.
func squeeze(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
