// Package charset turns the text of an email into UTF-8, whatever its label says.
package charset

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	encodingunicode "golang.org/x/text/encoding/unicode"
)

// Decode decodes content that is labelled with this charset. ok is false if it had to guess. Content that is
// labelled as UTF-8 comes back as it was, for Valid to look at, as a header may split a character in two.
func Decode(charset, content string) (decoded string, ok bool) {
	enc, err := htmlindex.Get(charset)
	if enc == encodingunicode.UTF8 {
		return content, true
	}
	ascii := strings.EqualFold(charset, "us-ascii")
	if err == nil && enc != encoding.Replacement && !ascii {
		decoded, err := enc.NewDecoder().String(content)
		if err == nil && !strings.ContainsRune(decoded, utf8.RuneError) {
			return decoded, true
		}
		if err == nil && !utf8.ValidString(content) {
			return decoded, false // most of it is right
		}
	}
	content, ok = Valid(content)
	return content, ok && ascii && !strings.ContainsFunc(content, NotASCII)
}

// NotASCII says whether r is outside ASCII.
func NotASCII(r rune) bool { return r > unicode.MaxASCII }

// Valid takes each byte that isn't UTF-8 as windows-1252. ok says that there was none.
func Valid(s string) (valid string, ok bool) {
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
