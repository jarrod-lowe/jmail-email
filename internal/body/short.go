package body

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// Lines that stand for what was found in a page. Unicode keeps these two from ever being characters.
const (
	quoteMark   = "\ufdd0"
	forwardMark = "\ufdd1"
)

var (
	// The names that mail programs put before the subject of a forwarded email, in the commonest languages.
	forwardSubject = regexp.MustCompile(`(?i)^\s*(fwd?|wg|tr|rv|enc|vb|doorst)\s*:`)
	replySubject   = regexp.MustCompile(`(?i)^\s*re\s*:`)

	forwardLine  = regexp.MustCompile(`(?i)^(-{8,}\s?[^-\s].*[^-\s]\s?-{8,}|-{3,}\s?forwarded message\s?-{3,}|begin forwarded message:)$`)
	originalLine = regexp.MustCompile(`(?i)^-{3,}\s?original message\s?-{3,}$`)
	ruledLine    = regexp.MustCompile(`^_{5,}$`)
	headerLine   = regexp.MustCompile(`(?i)^\*?(from|sent|date|to|cc|subject|importance|attachments):\*?(.*)$`)
	endsInColon  = regexp.MustCompile(`[:：]\s*$`)
	clock        = regexp.MustCompile(`\d[:.h]\d\d`)
	date         = regexp.MustCompile(`\b(19|20)\d\d\b|\d[/.-]\d{1,2}[/.-]\d`)
	inBrackets   = regexp.MustCompile(`<[^<>\s]+@[^<>\s]+>`)
	sentFrom     = regexp.MustCompile(`(?i)^(sent from my (iphone|ipad|android|samsung|galaxy|pixel|huawei|blackberry|windows phone|mobile|phone|tablet)\b[^.!?]{0,30}|` +
		`sent from (outlook|mail|yahoo mail|gmail|proton ?mail)( (for|on|mobile)\b[^.!?]{0,30})?|get outlook for (ios|android|mac))\.?$`)
)

// markKind is what a mail program marked in the HTML it wrote.
type markKind int

const (
	quote     markKind = iota
	signature          // of the sender
	rest               // the element, and all that comes after it, is quoted
	forwarded          // from the element on, the email is one that was forwarded
)

type mark struct {
	node *html.Node
	kind markKind
}

// setKind notes whether the email is a forward or a reply.
func (w *walker) setKind(h header.Header) {
	w.forward = forwardSubject.MatchString(h.Subject)
	w.reply = !w.forward && (len(h.InReplyTo)+len(h.References) > 0 || replySubject.MatchString(h.Subject))
}

// marks finds the quotes and signatures that Gmail, Outlook, Apple Mail, Thunderbird and Yahoo mark. A blockquote
// with no mark can be anything.
func (w *walker) marks(root *html.Node) (all []mark) {
	var walk func(n *html.Node) (stop bool)
	walk = func(n *html.Node) bool {
		if n.Type == html.ElementNode {
			if kind, ok := w.marked(n); ok {
				all = append(all, mark{n, kind})
				return kind == rest || kind == forwarded
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			if walk(child) {
				return true
			}
		}
		return false
	}
	walk(root)
	return all
}

func (w *walker) marked(n *html.Node) (kind markKind, ok bool) {
	id, classes := attribute(n, "id"), strings.Fields(attribute(n, "class"))
	has := func(class string) bool { return slices.Contains(classes, class) }
	switch {
	case has("gmail_signature"), has("gmail_signature_prefix"), has("moz-signature"), id == "Signature",
		id == "ms-outlook-mobile-signature", id == "AppleMailSignature", has("yahoo-signature"):
		return signature, true
	case has("moz-forward-container"):
		return forwarded, true
	case id == "divRplyFwdMsg", outlookHeader(n):
		kind = rest
	case n.Data == "blockquote" && (has("gmail_quote") || strings.EqualFold(attribute(n, "type"), "cite")), has("yahoo_quoted"):
		kind = quote
	case has("gmail_quote"): // round the quotes and any answers between them, or round a forward
		return forwarded, forwardLine.MatchString(firstLine(n))
	default:
		return 0, false
	}
	if w.forward || forwardLine.MatchString(firstLine(n)) {
		kind = forwarded
	}
	return kind, true
}

// outlookHeader says whether n has the names and dates that Outlook for Windows and Mac puts above a quote. It has
// a line above it, and the name of each field is bold, whatever the language.
func outlookHeader(n *html.Node) bool {
	style := strings.ToLower(attribute(n, "style"))
	if n.Data != "div" || !strings.Contains(style, "border-top:solid #e1e1e1 1.0pt") &&
		!strings.Contains(style, "border-top:solid #b5c4df 1.0pt") {
		return false
	}
	names, looked := 0, 0
	for d := range n.Descendants() {
		if looked++; looked > 100 {
			break
		}
		if d.Type != html.TextNode || !strings.HasSuffix(strings.TrimSpace(d.Data), ":") {
			continue
		}
		if up := d.Parent; up.Data == "b" || up.Parent != nil && up.Parent.Data == "b" {
			names++
		}
	}
	return names >= 3
}

// firstLine gives the first text in n, without looking far.
func firstLine(n *html.Node) string {
	looked := 0
	for d := range n.Descendants() {
		if looked++; looked > 50 {
			break
		}
		if d.Type == html.TextNode {
			if s := strings.TrimSpace(d.Data); s != "" {
				return s[:min(len(s), 200)]
			}
		}
	}
	return ""
}

// apply takes out what the marks are on, and leaves lines for shorten to find.
func apply(marks []mark) {
	for _, m := range marks {
		n := m.node
		parent := n.Parent
		if parent == nil { // it was hidden
			continue
		}
		line := func(text string) {
			p := &html.Node{Type: html.ElementNode, Data: "p"}
			p.AppendChild(&html.Node{Type: html.TextNode, Data: text})
			parent.InsertBefore(p, n)
			parent.InsertBefore(&html.Node{Type: html.ElementNode, Data: "p"}, n) // InnerText ends no line after a paragraph
		}
		switch m.kind {
		case forwarded:
			line(forwardMark)
			continue
		case quote:
			line(quoteMark)
		case rest:
			for up := n; up.Parent != nil; up = up.Parent {
				for up.NextSibling != nil {
					up.Parent.RemoveChild(up.NextSibling)
				}
			}
		}
		parent.RemoveChild(n)
	}
}

// shorten takes the quotes and signatures out of a text. Answers between quotes stay, and so does a forwarded
// email. Where it can't tell, it keeps the text. In a page, a line may begin with ">" for other reasons.
func (w *walker) shorten(text string, isHTML bool) string {
	lines := strings.Split(text, "\n")
	var out []string // never with two blank lines in a row
	inSignature, quoted := false, false
	finish := func(more ...string) string {
		return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(append(out, more...), "\n"), "\n\n"))
	}
	for i, line := range lines {
		bare := strings.TrimSpace(line)
		switch {
		case bare == forwardMark:
			return finish(lines[i+1:]...)
		case originalLine.MatchString(bare), (w.reply || w.forward) && isHeader(lines[i:]):
			if w.forward {
				return finish(lines[i:]...)
			}
			for end := len(out) - 1; end >= 0 && (out[end] == "" || ruledLine.MatchString(strings.TrimSpace(out[end]))); end-- {
				out = out[:end]
			}
			return finish()
		case forwardLine.MatchString(bare):
			return finish(lines[i:]...)
		case bare == quoteMark, strings.HasPrefix(bare, ">"):
			end := len(out)
			if !inSignature {
				end = attribution(out)
			}
			if isHTML && bare != quoteMark && !quoted && end == len(out) {
				break
			}
			if w.forward {
				return finish(lines[i:]...)
			}
			out, inSignature, quoted = out[:end], false, true
			continue
		case bare == "--":
			inSignature = true
			continue
		case sentFrom.MatchString(bare):
			continue
		}
		if !inSignature && (bare != "" || len(out) > 0 && out[len(out)-1] != "") {
			if bare == "" {
				line = ""
			}
			out = append(out, line)
		}
	}
	return finish()
}

// attribution gives where in the lines before a quote the ones that say whose it is begin, or their end if there
// are none. Whatever the language, they end in a colon, and have a date with a time or an address in brackets.
func attribution(lines []string) int {
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	if end == 0 || !endsInColon.MatchString(lines[end-1]) {
		return len(lines)
	}
	address, size := len(lines), 0
	for start := end - 1; start >= max(0, end-3) && lines[start] != ""; start-- {
		if size += len(lines[start]); size > 400 {
			break
		}
		if clock.MatchString(lines[start]) && date.MatchString(lines[start]) {
			return start
		}
		if address == len(lines) && inBrackets.MatchString(lines[start]) {
			address = start
		}
	}
	return address
}

// isHeader says whether the lines begin with the names and dates that Outlook puts above a quote, in English. It
// takes several, as a booking can say From and To as well.
func isHeader(lines []string) bool {
	if m := headerLine.FindStringSubmatch(strings.TrimSpace(lines[0])); m == nil || !strings.EqualFold(m[1], "from") {
		return false
	}
	sent, blank := false, false
	for _, line := range lines[1:min(len(lines), 20)] {
		m := headerLine.FindStringSubmatch(strings.TrimSpace(line))
		switch {
		case strings.TrimSpace(line) == "":
			blank = true
			continue
		case m == nil && blank:
			return false
		case m == nil: // a long line that was cut
		case strings.EqualFold(m[1], "from"):
			return false
		case strings.EqualFold(m[1], "sent"), strings.EqualFold(m[1], "date"):
			sent = strings.ContainsAny(m[2], "0123456789")
		case strings.EqualFold(m[1], "subject"):
			return sent
		}
		blank = false
	}
	return false
}
