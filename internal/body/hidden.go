package body

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/mazznoer/csscolorparser"
	tdewolff "github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"golang.org/x/net/html"
)

// What counts as hidden. A length is in pixels.
const (
	sameColour = 24.0 / 255 // closer than this on red, green and blue can't be told apart
	far        = 900        // further than this to a side is off the screen
	tiny       = 1
	faint      = 0.05 // opacity
)

// styled are the properties that can hide text, once longhand has spelled out the others.
var styled = strings.Fields(`background-clip background-color background-image bottom color display float font-size height left
	max-height max-width min-height min-width opacity overflow-x overflow-y padding-bottom padding-left padding-right padding-top
	position right text-indent top visibility width`)

// ownStyle is where an element's style waits while those of the style sheets are put in its place. No email can
// have an attribute with a space in its name.
const ownStyle = "own style"

// hide removes the text of a page that a person wouldn't see. It knows the common ways of hiding, and isn't a
// browser: text under another element stays, and so does text made invisible by a transform, a clip-path, or a
// rule in a style sheet that it can't be sure of. Where it can't tell, it keeps the text. But text that is hidden
// unless such a rule shows it goes, or a rule that never applies could bring back anything.
func hide(doc *goquery.Document) {
	doc.Find(`noembed, noframes, noscript, script, select, template, textarea, title, annotation, annotation-xml`).Remove()
	h := hider{style: map[string]string{}}
	root := look{size: 16, colour: ink{known: true, a: 1}, under: ink{r: 1, g: 1, b: 1, a: 1, known: true}}
	if !applySheets(doc) {
		root.colour, root.under = ink{}, ink{}
	}
	h.children(doc.Get(0), root)
}

// look is how text straight inside an element looks.
type look struct {
	gone      bool // and nothing inside it can be seen either
	invisible bool
	size      float64
	indent    float64 // passed down, but it moves only text in a block
	moved     float64 // how far the block that the text is in moves its first line
	block     bool
	ends      bool // the element ends the line that it is in
	colour    ink
	under     ink // the background
}

// ink is a colour, and how solid it is.
type ink struct {
	r, g, b, a float64 // from 0 to 1
	known      bool
}

// over gives how c looks on top of under.
func (c ink) over(under ink) ink {
	switch {
	case !c.known || c.a == 1:
		return c
	case !under.known || c.a == 0:
		return under
	}
	mix := func(c1, c2 float64) float64 { return c.a*c1 + (1-c.a)*c2 }
	return ink{mix(c.r, under.r), mix(c.g, under.g), mix(c.b, under.b), 1, true}
}

func (l look) seen() bool {
	if l.gone || l.invisible || l.size <= tiny || math.Abs(l.moved) > far || l.colour.known && l.colour.a == 0 {
		return false
	}
	c := l.colour.over(l.under)
	return !c.known || !l.under.known || math.Abs(c.r-l.under.r) > sameColour ||
		math.Abs(c.g-l.under.g) > sameColour || math.Abs(c.b-l.under.b) > sameColour
}

type hider struct {
	style map[string]string // of the element being looked at
}

// children hides what is in n, which looks like l. It says whether that ended the line that n began in.
func (h *hider) children(n *html.Node, l look) (ended bool) {
	for child := n.FirstChild; child != nil; {
		next := child.NextSibling
		switch child.Type {
		case html.TextNode:
			if !l.seen() && strings.TrimSpace(child.Data) != "" { // a space still keeps words apart
				n.RemoveChild(child)
			}
		case html.ElementNode:
			if inner := h.look(child, l); inner.gone {
				n.RemoveChild(child)
			} else {
				// InnerText has ideas of its own on these, such as reading out attributes that nobody sees.
				child.Attr = nil
				if child.Data == "math" || child.Data == "mjx-container" {
					child.Data, child.DataAtom = "span", 0
				}
				if h.children(child, inner) && !inner.block || inner.ends {
					ended, l.moved = true, 0
				}
			}
		}
		child = next
	}
	return ended
}

// look gives how the text of n looks, in an element that looks like l.
func (h *hider) look(n *html.Node, l look) look {
	h.read(n)
	get := func(name string) string { return h.style[name] }
	isFar := func(name string) bool {
		px, ok := length(get(name), 16)
		return ok && math.Abs(px) > far
	}
	isSmall := func(side string) bool {
		atMost := func(name string) bool {
			px, ok := length(get(name), 16)
			return ok && px <= tiny
		}
		for _, room := range append([]string{"min-" + side}, paddings[side]...) {
			if get(room) != "" && !atMost(room) {
				return false
			}
		}
		return atMost(side) || atMost("max-"+side)
	}

	opacity, err := strconv.ParseFloat(strings.TrimSuffix(get("opacity"), "%"), 64)
	if strings.HasSuffix(get("opacity"), "%") {
		opacity /= 100
	}
	across, down := get("overflow-x"), get("overflow-y")
	clips := func(this, other string) bool { // hidden on one side makes the other scroll
		return this == "hidden" || this == "clip" || other == "hidden"
	}
	moves := get("position") != "" && get("position") != "static" && get("position") != "sticky"
	var box bool
	box, l.block = h.box(n)
	display := get("display")
	l.ends = n.Data == "br" || l.block && !strings.HasPrefix(display, "inline") && display != "table-cell" &&
		(get("float") == "" || get("float") == "none") && get("position") != "absolute" && get("position") != "fixed"
	l.gone = display == "none" || err == nil && opacity <= faint ||
		box && (clips(down, across) && isSmall("height") || clips(across, down) && isSmall("width")) ||
		moves && slices.ContainsFunc([]string{"left", "right", "top", "bottom"}, isFar)

	switch v := get("visibility"); {
	case v == "hidden", v == "collapse":
		l.invisible = true
	case v == "visible", v == "initial", strings.Contains(v, "var("):
		l.invisible = false
	}
	if v := get("font-size"); v != "" && !inherits(v) {
		px, ok := length(v, l.size)
		if !ok { // "small", "calc()" and the like
			px = 16
		}
		if percent, isPercent := strings.CutSuffix(v, "%"); isPercent && ok {
			n, _ := strconv.ParseFloat(percent, 64)
			px = n / 100 * l.size
		}
		l.size = px
	}
	if px, ok := length(get("text-indent"), 16); ok {
		l.indent = px
	}
	if l.block {
		l.moved = l.indent
	}

	picture := get("background-image") == unknown
	if v := get("background-color"); v != "" && !inherits(v) && v != "initial" && v != "none" {
		l.under = backgroundColour(v).over(l.under)
	}
	if picture {
		l.under = ink{}
	}
	if v := get("color"); v != "" && !inherits(v) && v != "currentcolor" {
		l.colour = parseColour(v)
	} else if v == "" && n.Data == "a" && attribute(n, "href") != "" {
		l.colour = ink{0, 0, 238.0 / 255, 1, true}
	}
	if picture && get("background-clip") == "text" { // the picture shows through the letters
		l.colour = ink{}
	}
	return l
}

// blocks are the elements that are a block if no style says otherwise.
var blocks = strings.Fields(`address article aside blockquote body button center dd details dialog dir div dl dt fieldset
	figcaption figure footer form h1 h2 h3 h4 h5 h6 header hgroup html legend li listing main menu nav ol p plaintext pre
	section summary ul xmp`)

// paddings are those that text can show in when a box has no height or width.
var paddings = map[string][]string{"height": {"padding-top", "padding-bottom"}, "width": {"padding-left", "padding-right"}}

// box says whether n has a size of its own, past which it can hide its text, and whether it is a block that can
// indent its text. The parts of a table grow to fit their text, whatever size they are given.
func (h *hider) box(n *html.Node) (sized, block bool) {
	if n.Data == "body" || n.Data == "html" { // the window takes over what they say of overflow
		return false, true
	}
	position, float := h.style["position"], h.style["float"]
	if position == "absolute" || position == "fixed" || float == "left" || float == "right" {
		return true, true
	}
	switch display := h.style["display"]; display {
	case "block", "inline-block", "flow-root", "list-item", "flex", "inline-flex", "grid", "inline-grid", "-webkit-box":
		return true, true
	case "":
		return slices.Contains(blocks, n.Data), slices.Contains(blocks, n.Data) || n.Data == "td" || n.Data == "th" || n.Data == "caption"
	default:
		return false, display == "table-cell" || display == "table-caption"
	}
}

// read fills h.style. What comes later wins.
func (h *hider) read(n *html.Node) {
	clear(h.style)
	switch n.Data {
	case "mark":
		h.style["color"], h.style["background-color"] = "black", "yellow"
	case "button":
		h.style["color"], h.style["background-color"] = "black", "#efefef"
	}
	var own, sheets string
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden":
			h.style["display"] = "none"
		case "background":
			h.style["background-image"] = unknown
		case "size":
			if size := strings.TrimLeft(strings.TrimSpace(a.Val), "+-"); n.Data == "font" && size != "" && size[0] >= '0' && size[0] <= '9' {
				h.style["font-size"] = "medium"
			}
		case "bgcolor", "color", "text":
			name := map[string]string{"bgcolor": "background-color", "color": "color", "text": "color"}[a.Key]
			if a.Key == "color" && n.Data != "font" || a.Key == "text" && n.Data != "body" {
				continue
			}
			if h.style[name] = strings.ToLower(strings.TrimSpace(a.Val)); hexColour.MatchString(h.style[name]) {
				h.style[name] = "#" + h.style[name]
			}
		case "style":
			sheets = a.Val
		case ownStyle:
			own = a.Val
		}
	}
	all := [2][]declaration{fromSheets(sheets), inStyle(own)}
	for _, important := range []bool{false, true} {
		for _, declarations := range all {
			for _, d := range declarations {
				if d.important == important {
					h.style[d.name] = d.value
				}
			}
		}
	}
}

func attribute(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func inherits(value string) bool {
	return value == "inherit" || value == "unset" || value == "revert" || value == "revert-layer"
}

// declaration is one line of a style that can hide text. Its name is in styled, and its value has only
// characters that need no quotes or escapes.
type declaration struct {
	name, value string
	important   bool
}

// inStyle gives the declarations of a style attribute.
func inStyle(style string) (all []declaration) {
	if style == "" {
		return nil
	}
	p := css.NewParser(tdewolff.NewInputString(style), true)
	for {
		kind, _, name := p.Next()
		if kind == css.ErrorGrammar && !p.HasParseError() {
			return all
		}
		if kind == css.DeclarationGrammar {
			all = append(all, longhand(string(name), p.Values())...)
		}
	}
}

// unknown is the value of a colour or a picture that can't be told.
const unknown = "unknown"

var (
	escape     = regexp.MustCompile(`\\(?:([0-9a-fA-F]{1,6})[ \t\n\f\r]?|(.))`)
	plain      = regexp.MustCompile(`^[a-z0-9#%(),./+ -]+$`)
	hasImage   = regexp.MustCompile(`url|gradient|var\(|image|element\(`)
	sizeInFont = regexp.MustCompile(`(?:^|\s)(?:((?:\d+\.?\d*|\.\d+)(?:p[xtc]|in|[cm]m|q|r?(?:em|ex|ch|lh)|[sld]?v(?:[whbi]|min|max)|%)|0|inherit|unset|revert|revert-layer)(?:[/\s]|$)|` +
		// These have a size, but not one that can be told here.
		`(?:(?:xx?-)?small|medium|(?:x{1,3}-)?large|smaller|larger|initial|caption|icon|menu|message-box|small-caption|status-bar)(?:[/\s]|$)|(?:var|calc|min|max|clamp)\()`)
)

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return escape.ReplaceAllStringFunc(s, func(found string) string {
		m := escape.FindStringSubmatch(found)
		if m[1] == "" {
			return m[2]
		}
		code, _ := strconv.ParseInt(m[1], 16, 32)
		return string(rune(code)) // one that isn't a character becomes U+FFFD
	})
}

// longhand gives a declaration as the ones that can hide text. There may be none.
func longhand(name string, tokens []css.Token) []declaration {
	name = strings.ToLower(unescape(name))
	name = strings.TrimPrefix(name, "-webkit-")
	switch name {
	case "font", "background", "overflow", "padding":
	default:
		if !slices.Contains(styled, name) {
			return nil
		}
	}

	important := false
	if n := len(tokens); n > 2 && string(tokens[n-2].Data) == "!" {
		tokens, important = tokens[:n-2], true
	}
	var b strings.Builder
	for _, t := range tokens {
		b.Write(t.Data)
	}
	value := strings.ToLower(strings.TrimSpace(unescape(b.String())))
	if value == "" {
		return nil
	}
	if name == "font" {
		m := sizeInFont.FindStringSubmatch(value)
		if m == nil {
			return nil
		}
		if name, value = "font-size", m[1]; value == "" {
			value = "medium"
		}
	}
	image := "none"
	if hasImage.MatchString(value) {
		image = unknown
	}
	if !plain.MatchString(value) || len(value) > 200 {
		value = unknown
	}

	switch name {
	case "background":
		if image == unknown {
			value = unknown
		}
		return []declaration{{"background-color", value, important}, {"background-image", image, important}}
	case "background-image":
		value = image
	case "overflow":
		sides := strings.Fields(value)
		return []declaration{{"overflow-x", sides[0], important}, {"overflow-y", sides[len(sides)-1], important}}
	case "padding": // of the top, right, bottom and left
		sides := strings.Fields(value)
		if len(sides) == 0 || len(sides) > 4 {
			return nil
		}
		for i := len(sides); i < 4; i++ {
			sides = append(sides, sides[max(0, i-2)])
		}
		return []declaration{{"padding-top", sides[0], important}, {"padding-right", sides[1], important},
			{"padding-bottom", sides[2], important}, {"padding-left", sides[3], important}}
	default:
		if value == unknown && name != "color" && name != "background-color" {
			return nil
		}
	}
	return []declaration{{name, value, important}}
}

// units is how many pixels each is. Those that depend on what is round them are only guesses.
var units = map[string]float64{"": 1, "px": 1, "pt": 4.0 / 3, "pc": 16, "in": 96, "cm": 37.8, "mm": 3.78, "rem": 16,
	"ex": 8, "ch": 8, "%": 10, "vw": 10, "vh": 8}

// length gives a length in pixels.
func length(value string, em float64) (px float64, ok bool) {
	end := tdewolff.Number([]byte(value))
	n, err := strconv.ParseFloat(value[:end], 64)
	unit, ok := units[value[end:]]
	if value[end:] == "em" {
		unit, ok = em, true
	}
	return n * unit, ok && err == nil
}

func parseColour(value string) ink {
	c, err := csscolorparser.Parse(value)
	if err != nil {
		return ink{}
	}
	c = c.Clamp()
	return ink{c.R, c.G, c.B, c.A, true}
}

// backgroundColour finds the colour among the words of a background.
func backgroundColour(value string) ink {
	if c := parseColour(value); c.known {
		return c
	}
	for _, word := range strings.FieldsFunc(value, func(r rune) bool { return r == ' ' || r == '/' }) {
		if c := parseColour(word); c.known {
			return c
		}
	}
	return ink{}
}
