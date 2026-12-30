package body

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	tdewolff "github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"golang.org/x/net/html"
)

const (
	// namePrefix begins each class and ID of an email, so that none is one of the client's.
	namePrefix = "m-"
	// mailBody is the class of the div that was the body. No email can have it, as it has no namePrefix.
	mailBody = "mail-body"
	maxMedia = 5   // in one another
	maxName  = 100 // bytes in a class, an ID or another word of a selector

	maxShort = 7 // tokens in a selector that a browser checks about as fast as the @scope

	// maxCost is what a browser may have to do for all the sheets of an email, as sheet.cost counts it. Chromium takes
	// up to about 40 ns for each, so 2 seconds. Real email has needed up to a fifth of it.
	maxCost = 50_000_000
)

// tags are those that are something else in the box: the body and the page are divs there, and the body isn't one
// of the email's own. With :where, each still counts for as much as a tag when the browser picks a rule.
var tags = map[string]string{
	"body": "div:where(." + mailBody + ")",
	"html": "div:where(:scope)",
	"div":  "div" + notBody,
}

const notBody = ":where(:not(." + mailBody + "))"

// nth is what :nth-child and the like may have, without spaces.
var nth = regexp.MustCompile(`^(?i:odd|even|[+-]?\d{1,4}|[+-]?\d{0,4}n([+-]\d{1,4})?)$`)

// isName says whether s has only letters, digits and what is in extra. A page can have very many names, and this
// takes much less than a regexp.
func isName(s, extra string) bool {
	return s != "" && len(s) <= maxName && !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(extra, r)
	})
}

// scopedSheet gives the style sheets of a page as one that is safe to show it with, or nothing if they are too much.
// The browser keeps an @scope to what is inside the parent of its style element, so no rule can reach the client.
//
// Nothing is copied that isn't known to be harmless. A "<" never is, as it could end the style element.
func scopedSheet(doc *goquery.Document) (safe sheet) {
	defer func() {
		if recover() != nil {
			safe = sheet{}
		}
	}()
	var s scoped
	size := 0
	for _, style := range doc.Find("style").EachIter() {
		n, text := style.Get(0), style.Text()
		if text == "" || !applies(n) {
			continue
		}
		if size += len(text); size > maxSheets || !s.read(text, attribute(n, "media")) {
			return sheet{}
		}
	}
	if len(s.out) == 0 || bytes.ContainsAny(s.out, `<\`) { // the second can't be, but would be the worst
		return sheet{}
	}
	return sheet{"@scope{" + string(s.out) + "}", s.rules, s.parts, s.up, s.beside}
}

// sheet is a safe style sheet, and what makes it slow.
type sheet struct {
	css    string // empty if there is none
	rules  int    // with one for each selector
	parts  int    // of the selectors
	up     int    // parts past maxShort of those that look at the elements above
	beside int    // parts of those that look at all the elements before, with a "~"
}

// cost says about how much a browser has to do to find which rules each element in n has, if all of them look at
// each one. For that it looks at the elements above, to see that it is in the @scope, and for a "~" at those before it
// and before those above it. depth and before count these for what is in n.
func (s sheet) cost(n *html.Node, depth, before int) (total int) {
	for child := range n.ChildNodes() {
		if child.Type == html.ElementNode {
			total += s.rules*(8+3*depth) + s.parts + s.up*depth + s.beside*before + s.cost(child, depth+1, before)
			before++
		}
	}
	return total
}

// applies says whether a browser would use a style element.
func applies(n *html.Node) bool {
	if kind := strings.TrimSpace(attribute(n, "type")); n.Namespace != "" || kind != "" && !strings.EqualFold(kind, "text/css") {
		return false
	}
	for parent := range n.Ancestors() {
		if parent.Data == "template" {
			return false
		}
	}
	return true
}

// scoped is a style sheet that is being written.
type scoped struct {
	out   []byte
	open  []block
	rules int // that were read, with one for each selector

	parts, up, beside int // as in sheet
}

// block is what is between two braces.
type block struct {
	kind         blockKind
	start, empty int // where it begins in the output, and where what is in it does
}

type blockKind int

const (
	dropped blockKind = iota // with all in it
	list                     // of rules
	rule
)

func (s *scoped) begin(kind blockKind, head string) {
	start := len(s.out)
	s.out = append(s.out, head...)
	s.open = append(s.open, block{kind, start, len(s.out)})
}

// end closes the last block, or takes it away if nothing is in it.
func (s *scoped) end() {
	b := s.open[len(s.open)-1]
	s.open = s.open[:len(s.open)-1]
	if len(s.out) == b.empty {
		s.out = s.out[:b.start]
	} else if b.start < b.empty {
		s.out = append(s.out, '}')
	}
}

// read adds the sheet of one style element. It is false if there is too much of it, or if it is so broken that the
// parser loses count of the braces.
func (s *scoped) read(text, media string) bool {
	head := ""
	if strings.TrimSpace(media) != "" {
		query, ok := safeMedia(lex(media))
		if !ok {
			return true
		}
		head = "@media " + query + "{"
	}
	s.begin(list, head)
	parser := css.NewParser(tdewolff.NewInputString(text), false)
	for s.rules <= maxRules && len(s.out) <= maxSheets {
		in := s.open[len(s.open)-1].kind
		kind, token, name := parser.Next()
		switch kind {
		case css.ErrorGrammar:
			if !parser.HasParseError() {
				for len(s.open) > 0 { // the end of the sheet closes them all
					s.end()
				}
				return len(s.out) <= maxSheets
			}
			if len(s.open) == 1 {
				continue
			}
			// The parser leaves a block at some errors, and says nothing. Most are too strange to go on.
			switch last := lastOf(parser.Values()); {
			case token == css.WhitespaceToken && last == "}": // a selector with no rule, at the end of an @media
				s.end()
			case token == css.WhitespaceToken && (last == ")" || last == "]"), token == css.AtKeywordToken,
				token == css.RightBraceToken && len(parser.Values()) == 1:
				return false
			}
		case css.BeginAtRuleGrammar:
			query, ok := "", false
			if in == list && string(name) == "@media" && len(s.open) <= maxMedia {
				s.rules++
				query, ok = safeMedia(parser.Values())
			}
			if ok {
				s.begin(list, "@media "+query+"{")
			} else {
				s.begin(dropped, "")
			}
		case css.BeginRulesetGrammar:
			selectors := ""
			if in == list { // and not in another rule
				selectors = s.selectors(parser.Values())
			}
			if selectors != "" {
				s.begin(rule, selectors+"{")
			} else {
				s.begin(dropped, "")
			}
		case css.EndAtRuleGrammar, css.EndRulesetGrammar:
			if len(s.open) > 1 {
				s.end()
			}
		case css.DeclarationGrammar:
			if in != rule {
				continue
			}
			// A browser takes no other word after a "!".
			if d, word := safeDeclaration(string(name), parser.Values()); d != "" && word == "" {
				s.out = append(s.out, d+";"...)
			} else if d != "" && strings.EqualFold(word, "important") {
				s.out = append(s.out, d+"!important;"...)
			}
		}
	}
	return false
}

func lastOf(tokens []css.Token) string {
	if len(tokens) == 0 {
		return ""
	}
	return string(tokens[len(tokens)-1].Data)
}

func lex(text string) (tokens []css.Token) {
	lexer := css.NewLexer(tdewolff.NewInputString(text))
	for {
		kind, data := lexer.Next()
		if kind == css.ErrorToken {
			return tokens
		}
		tokens = append(tokens, css.Token{TokenType: kind, Data: data})
	}
}

// safeMedia writes a list of media queries again, if it has only words, numbers, and what goes between them.
func safeMedia(tokens []css.Token) (string, bool) {
	var b strings.Builder
	depth, word := 0, false
	for _, t := range tokens {
		data, after := string(t.Data), word
		word = false
		switch t.TokenType {
		case css.IdentToken, css.NumberToken, css.DimensionToken:
			if word = true; after || !isName(data, "-.") { // two with only a comment between them would be one
				return "", false
			}
		case css.WhitespaceToken:
			data = " "
		case css.ColonToken, css.CommaToken:
		case css.LeftParenthesisToken:
			if depth++; depth > maxMedia {
				return "", false
			}
		case css.RightParenthesisToken:
			if depth--; depth < 0 {
				return "", false
			}
		default:
			if data != "/" {
				return "", false
			}
		}
		b.WriteString(data)
	}
	return strings.TrimSpace(b.String()), depth == 0
}

// selectors writes those of a list that are safe. There may be none.
func (s *scoped) selectors(tokens []css.Token) string {
	var safe []string
	for len(tokens) > 0 && s.rules <= maxRules {
		var first []css.Token
		first, tokens = cutSelector(tokens)
		s.rules++
		if len(first) > maxTokens {
			continue
		}
		if selector, ok := safeSelector(first, false); ok {
			safe = append(safe, selector)
			s.parts += len(first)
			has := func(between string) bool {
				return slices.ContainsFunc(first, func(t css.Token) bool { return strings.Contains(between, string(t.Data)) })
			}
			if has(" >") {
				s.up += max(0, len(first)-maxShort)
			}
			if has("~") {
				s.beside += len(first)
			}
		}
	}
	return strings.Join(safe, ",")
}

// safeSelector writes a selector again, with namePrefix on its classes and IDs. The parser has left out the spaces
// around a ">" and the like. It can't have those if it is inside another, as a few of them together can keep a
// browser busy for minutes.
func safeSelector(tokens []css.Token, inside bool) (string, bool) {
	isSpace := func(i int) bool { return i >= 0 && i < len(tokens) && tokens[i].TokenType == css.WhitespaceToken }
	for isSpace(0) {
		tokens = tokens[1:]
	}
	for isSpace(len(tokens) - 1) {
		tokens = tokens[:len(tokens)-1]
	}
	var b strings.Builder
	start := true // of what one element must be
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		data, part := string(t.Data), ""
		switch {
		case t.TokenType == css.WhitespaceToken || data == ">" || data == "+" || data == "~":
			if start || inside {
				return "", false
			}
			b.WriteString(data)
			start = true
			continue
		case data == "*" && start:
			part = data
		case t.TokenType == css.IdentToken && start:
			data = strings.ToLower(data)
			if part = tags[data]; part == "" && isName(data, "-") {
				part = data
			}
		case t.TokenType == css.HashToken:
			if name := data[1:]; isName(name, "_-") && (name[0] < '0' || name[0] > '9') {
				part = "#" + namePrefix + name
			}
		case data == "." && i+1 < len(tokens) && tokens[i+1].TokenType == css.IdentToken:
			i++
			if name := string(tokens[i].Data); isName(name, "_-") {
				part = "." + namePrefix + name
			}
		case t.TokenType == css.ColonToken:
			part, i = safePseudo(tokens, i+1)
		case t.TokenType == css.LeftBracketToken:
			end := closing(tokens, i)
			part, i = safeAttribute(tokens[i+1:end]), end
		}
		if part == "" {
			return "", false
		}
		b.WriteString(part)
		start = false
	}
	return b.String(), !start
}

// closing gives where the bracket at start is closed, or the end.
func closing(tokens []css.Token, start int) int {
	depth := 0
	for i := start; i < len(tokens); i++ {
		if opens(tokens[i]) {
			depth++
		} else if closes(tokens[i]) {
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(tokens)
}

// safePseudo writes the pseudo-class or pseudo-element whose first colon is before i, and says where it ends.
func safePseudo(tokens []css.Token, i int) (part string, end int) {
	colon := ":"
	if i < len(tokens) && tokens[i].TokenType == css.ColonToken {
		colon = "::"
		i++
	}
	if i >= len(tokens) {
		return "", i
	}
	name := strings.ToLower(string(tokens[i].Data))
	if tokens[i].TokenType == css.IdentToken && isName(name, "-") {
		if colon+name == ":root" {
			name = "scope"
		}
		return colon + name, i
	}
	if tokens[i].TokenType != css.FunctionToken || colon != ":" {
		return "", i
	}
	end = closing(tokens, i)
	inside := tokens[i+1 : end]
	switch name {
	case "not(", "is(", "where(":
		var all []string
		for len(inside) > 0 {
			var first []css.Token
			first, inside = cutSelector(inside)
			selector, ok := safeSelector(first, true)
			if !ok {
				return "", end
			}
			all = append(all, selector)
		}
		if len(all) > 0 {
			return ":" + name + strings.Join(all, ",") + ")", end
		}
	case "nth-child(", "nth-last-child(", "nth-of-type(", "nth-last-of-type(":
		if which := strings.ReplaceAll(join(inside), " ", ""); nth.MatchString(which) {
			return ":" + name + which + ")", end
		}
	}
	return "", end
}

// safeAttribute writes what is in the brackets of [class=...] or [id=...], as the classes and IDs of the output are.
func safeAttribute(tokens []css.Token) string {
	if len(tokens) != 1 && len(tokens) != 3 {
		return ""
	}
	name := strings.ToLower(string(tokens[0].Data))
	if name != "class" && name != "id" {
		return ""
	}
	if len(tokens) == 1 {
		return "[" + name + "]"
	}
	how, value := string(tokens[1].Data), string(tokens[2].Data)
	if n := len(value); tokens[2].TokenType == css.StringToken && n > 1 && value[0] == value[n-1] {
		value = value[1 : n-1]
	} else if tokens[2].TokenType != css.IdentToken {
		return ""
	}
	if !isName(value, " _-") {
		return ""
	}
	also := ""
	switch how {
	case "=", "~=", "^=", "|=":
		if value = prefixed(value); value == "" {
			return ""
		}
	case "*=", "$=": // the first name may not be whole, so only those after a space get the prefix
		if strings.Contains(namePrefix, value) || strings.TrimSpace(value) == "" { // it would find every one
			return ""
		}
		if how == "*=" && strings.Contains(mailBody, value) || strings.HasSuffix(mailBody, value) {
			also = notBody
		}
		value = strings.ReplaceAll(value, " ", " "+namePrefix)
	default:
		return ""
	}
	return "[" + name + how + `"` + value + `"]` + also
}

// prefixed puts namePrefix on each class or ID of a list, and leaves out those that a selector can't have here.
func prefixed(names string) string {
	var b strings.Builder
	for name := range strings.FieldsSeq(names) {
		if !isName(name, "_-") {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(namePrefix + name)
	}
	return b.String()
}
