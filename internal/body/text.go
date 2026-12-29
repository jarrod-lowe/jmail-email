package body

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// MaxPreview is the most characters in a preview. The contract allows 500, but every list has them.
const MaxPreview = 256

const (
	// nothing has characters that show nothing: soft hyphens, fillers, marks of direction and of width, and
	// "tags", which can spell a whole message.
	nothing = `\x{ad}\x{34f}\x{61c}\x{115f}\x{1160}\x{17b4}\x{17b5}\x{180b}-\x{180f}\x{200b}\x{200e}\x{200f}` +
		`\x{202a}-\x{202e}\x{2060}-\x{206f}\x{3164}\x{feff}\x{ffa0}\x{fff9}-\x{fffb}\x{e0000}-\x{e00ff}\x{e01f0}-\x{e0fff}`
	// joiners do something only between two characters, as in emoji and Persian.
	joiners = `[\x{200c}\x{200d}\x{fe00}-\x{fe0f}\x{e0100}-\x{e01ef}]+`
	space   = `[\s\p{Z}]`
)

var (
	lineEnds   = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	invisible  = regexp.MustCompile(`[` + nothing + `]+`)
	loose      = regexp.MustCompile(`(^|` + space + `)` + joiners + `|` + joiners + `(` + space + `|$)`)
	blankLines = regexp.MustCompile(`\n(?:[\t\p{Z}]*\n){2,}`)
)

// tidy leaves only what a person can see, and at most one blank line in a row.
func tidy(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, lineEnds.Replace(text))
	text = invisible.ReplaceAllString(norm.NFC.String(text), "")
	text = loose.ReplaceAllString(text, "$1$2")
	return strings.TrimSpace(blankLines.ReplaceAllString(text, "\n\n"))
}

// Preview gives the beginning of the text on one line, for a list.
func (b Body) Preview() string {
	var line []rune
	space := false
	for _, r := range b.Text {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && len(line) > 0 {
			line = append(line, ' ')
		}
		space = false
		if line = append(line, r); len(line) > MaxPreview {
			return cut(line)
		}
	}
	return string(line)
}

// cut ends a line that is too long after a word, if one ends near the limit.
func cut(line []rune) string {
	const near = 50
	end := MaxPreview - 1
	for i := end; i > end-near; i-- {
		if line[i] == ' ' {
			end = i
			break
		}
	}
	return strings.TrimSpace(string(line[:end])) + "…"
}
