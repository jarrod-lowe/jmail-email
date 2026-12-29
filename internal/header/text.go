package header

import (
	"io"
	"mime"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/jarrod-lowe/jmail-email/internal/charset"
)

// decoder decodes values, and remembers if it had to guess.
type decoder struct {
	words mime.WordDecoder
	lossy bool
}

func newDecoder() *decoder {
	d := &decoder{}
	// It must not fail, as mime then gives up the whole header.
	d.words.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		content, err := io.ReadAll(r)
		return strings.NewReader(d.fromCharset(label, string(content))), err
	}
	return d
}

// text decodes unstructured text, and tidies it to be one line.
func (d *decoder) text(value string) string {
	// The only error is the CharsetReader's.
	decoded, _ := d.words.DecodeHeader(ownCharsets(value))
	decoded, ok := charset.Valid(decoded)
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
func (d *decoder) fromCharset(label, content string) string {
	label, _, _ = strings.Cut(label, "*")
	decoded, ok := charset.Decode(label, content)
	d.lossy = d.lossy || !ok
	return decoded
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
