package body

import (
	"slices"
	"strings"

	"github.com/PuerkitoBio/goquery"
	tdewolff "github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"github.com/vanng822/go-premailer/premailer"
	"golang.org/x/net/html"
)

// go-premailer can't be stopped once it runs, so what it gets is limited. Newsletters stay far below these.
const (
	maxSheets  = 256 << 10  // bytes
	maxRules   = 5000       // that can hide text
	maxMatches = 50_000     // of an element and a rule
	maxWork    = 20_000_000 // looks at an element
	maxNames   = 1000       // bytes in the class or ID of one element
	maxTokens  = 50         // in a selector. A longer one is left out
)

// applySheets puts what the style sheets of the page say of each element, as far as it can hide text, in the
// element's style. The style that the element had goes to ownStyle. It is false if the sheets were too much, and
// then nothing is known of them.
//
// tdewolff/parse reads the sheets and go-premailer finds the elements. It gets only what matters here, with
// nothing in it to surprise it or for it to log.
func applySheets(doc *goquery.Document) (ok bool) {
	p := newPage(doc.Get(0))
	found := doc.Find("style")
	var sheet strings.Builder
	size := 0
	for _, style := range found.EachIter() {
		if s := style.Text(); size+len(s) <= maxSheets && p.rules >= 0 {
			if c := onScreen(attribute(style.Get(0), "media")); c != never {
				p.read(&sheet, s, c)
			}
			size += len(s)
		} else {
			p.rules = -1
		}
	}
	found.Remove()
	if len(p.unread) > 0 && p.rules >= 0 { // these may be of any element
		p.write(&sheet, selector{path: []compound{nil}, child: []bool{false}}, strings.Join(p.unread, ""))
	}
	if p.rules <= 0 {
		return p.rules == 0
	}

	defer func() {
		if recover() != nil {
			ok = false
			for n := range doc.Get(0).Descendants() {
				n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "style" })
			}
		}
	}()
	style := &html.Node{Type: html.ElementNode, Data: "style"}
	style.AppendChild(&html.Node{Type: html.TextNode, Data: sheet.String()})
	doc.Find("head").AppendNodes(style)
	_, err := premailer.NewPremailer(doc, premailer.NewOptions(
		premailer.WithCssToAttributes(false), premailer.WithKeepBangImportant(true))).Transform()
	return err == nil
}

// fromSheets reads back what go-premailer wrote.
func fromSheets(style string) (all []declaration) {
	for part := range strings.SplitSeq(style, ";") {
		name, value, _ := strings.Cut(part, ":")
		if name = strings.TrimSpace(name); name != "" {
			value, important := strings.CutSuffix(value, "!important")
			all = append(all, declaration{name, strings.TrimSpace(value), important})
		}
	}
	return all
}

// page counts what is in a page, to know how much work a rule is.
type page struct {
	nodes    int
	elements int
	names    map[string]int // elements with a tag, a .class or an #id
	depth    int
	bytes    int // of classes and IDs
	rules    int // so far, or -1 if they are too much
	matches  int
	work     int
	unread   []string // the colours, as declarations, that rules set of nobody knows what
}

// newPage also makes the elements ready for go-premailer.
func newPage(root *html.Node) *page {
	p := &page{names: map[string]int{}}
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		p.nodes++
		if n.Type == html.ElementNode {
			p.elements++
			p.depth = max(p.depth, depth)
			p.names[n.Data]++
			n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool {
				// The first is go-premailer's own, and would make it panic.
				return a.Key == "pr-el-id" || (a.Key == "class" || a.Key == "id") && len(a.Val) > maxNames
			})
			for i, a := range n.Attr {
				switch a.Key {
				case "style":
					n.Attr[i].Key = ownStyle
				case "id":
					p.names["#"+a.Val]++
					p.bytes += len(a.Val)
				case "class":
					for _, name := range strings.Fields(a.Val) {
						p.names["."+name]++
					}
					p.bytes += len(a.Val)
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, depth+1)
		}
	}
	walk(root, 0)
	return p
}

// certainty is whether a rule applies to what a person sees.
type certainty int

const (
	never certainty = iota
	maybe
	always
)

// onScreen says whether a style sheet or an @media is for a screen of any size.
func onScreen(media string) certainty {
	media = strings.ToLower(strings.TrimSpace(media))
	switch strings.TrimPrefix(media, "only ") {
	case "", "all", "screen":
		return always
	case "print", "speech":
		return never
	}
	return maybe
}

// read adds the rules of a sheet that can hide text. The sheet is as certain as c. Of a rule that may
// not apply, there is only that the colours aren't known.
func (p *page) read(sheet *strings.Builder, text string, c certainty) {
	parser := css.NewParser(tdewolff.NewInputString(text), false)
	inside := []certainty{c} // of the sheet, and each @media or the like that this is in
	var selectors []css.Token
	var found []declaration
	for p.rules >= 0 {
		kind, _, data := parser.Next()
		switch kind {
		case css.ErrorGrammar:
			if !parser.HasParseError() {
				return
			}
		case css.BeginAtRuleGrammar:
			c := never // @font-face, @keyframes and @page style nothing in the page
			switch string(data) {
			case "@media":
				c = onScreen(join(parser.Values()))
			case "@supports", "@layer":
				c = maybe
			}
			inside = append(inside, min(c, inside[len(inside)-1]))
		case css.EndAtRuleGrammar:
			if len(inside) > 1 {
				inside = inside[:len(inside)-1]
			}
		case css.QualifiedRuleGrammar: // a selector with a comma after it
			selectors = append(append(selectors, copied(parser.Values())...), css.Token{TokenType: css.CommaToken, Data: []byte(",")})
		case css.BeginRulesetGrammar:
			selectors, found = append(selectors, copied(parser.Values())...), nil
		case css.DeclarationGrammar:
			found = append(found, longhand(string(data), parser.Values())...)
		case css.EndRulesetGrammar:
			if c := inside[len(inside)-1]; c != never {
				p.add(sheet, selectors, found, c == always)
			}
			selectors, found = nil, nil
		}
	}
}

func copied(tokens []css.Token) []css.Token { return slices.Clone(tokens) }

func join(tokens []css.Token) string {
	var b strings.Builder
	for _, t := range tokens {
		b.Write(t.Data)
	}
	return b.String()
}

// add writes a rule once for each of its selectors.
func (p *page) add(sheet *strings.Builder, tokens []css.Token, found []declaration, sure bool) {
	if len(found) == 0 {
		return
	}
	var known strings.Builder
	var colours []string
	last := map[string]int{} // a rule can be long, and only the last of each name counts
	for i, d := range found {
		if d.important {
			d.name += "!"
		}
		last[d.name] = i
	}
	for i, d := range found {
		end := ";"
		key := d.name
		if d.important {
			end, key = "!important;", key+"!"
		}
		if last[key] != i {
			continue
		}
		known.WriteString(d.name + ":" + d.value + end)
		if d.name == "color" || strings.HasPrefix(d.name, "background-") {
			colours = append(colours, d.name+":"+unknown+end)
		}
	}
	selectors, all := readSelectors(tokens)
	if !all {
		for _, colour := range colours {
			if !slices.Contains(p.unread, colour) {
				p.unread = append(p.unread, colour)
			}
		}
	}
	for _, s := range selectors {
		style := known.String()
		if !sure || !s.sure {
			style = strings.Join(colours, "")
		}
		if style != "" && !p.write(sheet, s, style) {
			return
		}
	}
}

// write adds a rule, unless there is too much to do.
func (p *page) write(sheet *strings.Builder, s selector, style string) bool {
	if !p.afford(s) {
		p.rules = -1
		return false
	}
	sheet.WriteString(s.String() + "{" + style + "}\n")
	return true
}

// afford counts a rule, and is false once there is too much to do. How often go-premailer looks at an element
// depends on how many the end of a selector fits, and then on all those above them that the rest may fit.
func (p *page) afford(s selector) bool {
	fits := func(c compound) int {
		n := p.elements
		for _, name := range c {
			n = min(n, p.names[name])
		}
		return n
	}
	paths := fits(s.path[len(s.path)-1])
	p.rules++
	p.matches += paths
	p.work += p.nodes + p.bytes/8
	for i := len(s.path) - 2; i >= 0 && paths > 0 && p.work <= maxWork; i-- {
		p.work += paths * p.depth
		paths *= min(fits(s.path[i]), p.depth)
	}
	return p.rules <= maxRules && p.matches <= maxMatches && p.work <= maxWork
}

// compound is a tag, classes and IDs that one element must have. It is empty for "*".
type compound []string

// selector is a compound for an element, and others for those above it.
type selector struct {
	path  []compound
	child []bool // whether each must be straight inside the one before it
	sure  bool   // that it says all that the sheet did
}

func (s selector) String() string {
	var b strings.Builder
	for i, c := range s.path {
		if i > 0 && s.child[i] {
			b.WriteString(" >")
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		if len(c) == 0 {
			b.WriteString(":not(x)") // go-premailer leaves out a "*"
		}
		b.WriteString(strings.Join(c, ""))
	}
	return b.String()
}

// readSelectors reads tags, classes, IDs and those inside one another. Of others, such as :hover and [x], it
// gives what it can and isn't sure. One that it can't read at all is left out, and then ok is false.
func readSelectors(tokens []css.Token) (found []selector, ok bool) {
	ok = true
	for len(tokens) > 0 {
		var first []css.Token
		first, tokens = cutSelector(tokens)
		if s, read := readSelector(first); read {
			found = append(found, s)
		} else {
			ok = false
		}
	}
	return found, ok
}

// cutSelector takes the first selector off a list.
func cutSelector(tokens []css.Token) (first, rest []css.Token) {
	depth := 0
	for i, t := range tokens {
		switch {
		case opens(t):
			depth++
		case closes(t):
			depth--
		case t.TokenType == css.CommaToken && depth <= 0:
			return tokens[:i], tokens[i+1:]
		}
	}
	return tokens, nil
}

func opens(t css.Token) bool {
	return t.TokenType == css.FunctionToken || t.TokenType == css.LeftParenthesisToken || t.TokenType == css.LeftBracketToken
}

func closes(t css.Token) bool {
	return t.TokenType == css.RightParenthesisToken || t.TokenType == css.RightBracketToken
}

func readSelector(tokens []css.Token) (s selector, ok bool) {
	if len(tokens) > maxTokens {
		return s, false
	}
	s.sure = true
	var c compound
	started, child, prefix, skip := false, false, "", 0
	end := func() {
		if started {
			s.path, s.child = append(s.path, c), append(s.child, child)
			child = false
		}
		c, started = nil, false
	}
	pseudo := false // until the end of the compound
	for i, t := range tokens {
		if opens(t) {
			skip++
			s.sure, started = false, true
			continue
		} else if closes(t) {
			skip--
			continue
		} else if skip > 0 {
			continue
		}
		data := string(t.Data)
		switch {
		case t.TokenType == css.WhitespaceToken:
			end()
			pseudo = false
		case data == ">" || data == "+" || data == "~":
			end()
			pseudo, child = false, data == ">"
			if last := len(s.path) - 1; data != ">" {
				s.sure = false
				if last >= 0 { // leave out the one that is beside the next, as only those above it are looked for
					s.path, s.child, child = s.path[:last], s.child[:last], s.child[last]
				}
			}
		case t.TokenType == css.ColonToken:
			pseudo = true
			if len(c) == 0 && i+1 < len(tokens) && strings.EqualFold(string(tokens[i+1].Data), "root") {
				c = compound{"html"}
			} else {
				s.sure = false
			}
			started = true
		case pseudo:
		case strings.Contains(data, `\`):
			return s, false
		case data == "*":
			started = true
		case data == ".":
			prefix = "."
			continue
		case t.TokenType == css.HashToken:
			c, started = append(c, data), true
		case t.TokenType == css.IdentToken:
			if prefix == "" {
				data = strings.ToLower(data)
			}
			c, started = append(c, prefix+data), true
		default:
			return s, false
		}
		prefix = ""
	}
	end()
	return s, len(s.path) > 0
}
