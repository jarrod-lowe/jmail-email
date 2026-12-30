package body

import (
	"errors"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// MaxHTML is the most bytes of safe HTML. Hostile HTML can come out hundreds of times as big, as each tag that
// is left open is written again in every paragraph. Ordinary HTML comes out about as big as it was, and MaxText
// is the most that is looked at. What is too long for core's content.json has to go in a file.
const MaxHTML = 2 << 20

const elements = `a abbr address article aside b bdi bdo big blockquote body br caption center cite code col colgroup
	dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 header hr i img ins kbd li main mark
	nav ol p pre q s samp section small span strike strong sub summary sup table tbody td tfoot th thead time tr tt u ul
	var wbr`

// policy picks the elements and attributes. All else goes, and data-file and data-remote-src with it, which only
// picture may set. bluemonday never looks at styles, as a short, hostile one keeps it busy for a minute.
var policy, policyWithNames = newPolicy(), newPolicy().AllowAttrs("class", "id").Globally()

func newPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements(strings.Fields(elements)...)
	p.AllowNoAttrs().OnElements(strings.Fields(elements)...)
	p.SkipElementsContent("applet", "audio", "datalist", "math", "plaintext", "select", "svg", "template", "textarea", "video", "xmp")

	p.AllowAttrs("alt").OnElements("img")
	p.AllowAttrs("hidden", "nowrap", "noshade", "open", "style", "title").Globally()
	for names, pattern := range map[string]string{
		"align valign": `(?i)^[a-z]{1,10}$`,
		"border cellpadding cellspacing colspan height rowspan size span start value width": `^\s*\+?\d{1,4}(\.\d+)?(px|%)?\s*$`,
		"bgcolor color": colour,
		"dir":           `(?i)^(ltr|rtl|auto)$`,
		"face":          `^[\pL\pN ,'"_-]{1,200}$`,
		"lang":          `^[a-zA-Z0-9-]{1,35}$`,
		"role":          `^(presentation|none)$`,
		"type":          `^([1aAiI]|disc|circle|square)$`,
	} {
		p.AllowAttrs(strings.Fields(names)...).Matching(regexp.MustCompile(pattern)).Globally()
	}
	p.AllowAttrs("text").Matching(regexp.MustCompile(colour)).OnElements("body")
	p.AllowAttrs("href").Matching(regexp.MustCompile(`(?i)^\s*(https?:|mailto:|//)`)).OnElements("a")
	p.AllowAttrs("src").Matching(regexp.MustCompile(`(?i)^\s*(https?:|cid:|data:image/|//)`)).OnElements("img")
	return p
}

const colour = `^#?[0-9a-zA-Z]{1,30}$`

var (
	hexColour = regexp.MustCompile(`(?i)^[0-9a-f]{6}$`)
	picture64 = regexp.MustCompile(`^(?i:data:image/(png|jpe?g|gif|webp);base64),([A-Za-z0-9+/]+=*)$`)
	spaces    = strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "", "\f", "")
	breaks    = strings.NewReplacer("\t", "", "\n", "", "\r", "")
)

// safe gives what is safe to show of a page: nothing in it runs, loads anything or reaches out of its box. It is
// empty if the page shows neither text nor pictures, or passes a limit. The sheet is from scopedSheet. If the page
// is too long with it, or too slow, it is left out, and so are the classes and IDs that only it needs.
func (w *walker) safe(page, text string, s sheet) string {
	if s.css != "" && !w.truncated {
		left, leftCost := w.leftHTML, w.leftCost
		if out := w.write(page, text, s); !w.truncated {
			return out
		}
		w.leftHTML, w.leftCost, w.truncated = left, leftCost, false
	}
	return w.write(page, text, sheet{})
}

// write does what safe says.
//
// The tree comes after the policy, as only what is written from a tree has its tags in balance.
func (w *walker) write(page, text string, s sheet) string {
	if w.truncated { // no HTML will be given
		return ""
	}
	left := w.leftHTML
	clean := capped{left: &left}
	r := limit(strings.NewReader(page), len(page), w.deadline)
	keep := policy
	if s.css != "" {
		keep = policyWithNames
	}
	err := keep.SanitizeReaderToWriter(r, &clean)
	if err != nil || r.passed {
		w.truncated = true
		return ""
	}

	// With a doctype, it is read as it will be in the client's page.
	r = limit(io.MultiReader(strings.NewReader("<!DOCTYPE html>"), strings.NewReader(clean.b.String())), MaxBytes, w.deadline)
	doc, err := goquery.NewDocumentFromReader(r)
	if err != nil || r.passed {
		w.truncated = true
		return ""
	}
	// bluemonday can lose the rest of a page after an element that is never closed, and then the text is better.
	if (text == "" || tidy(doc.Text()) == "") && doc.Find("img").Length() == 0 {
		return ""
	}
	body := doc.Find("body").Get(0)
	body.Parent.RemoveChild(body)
	bodyToDiv(body)
	w.edit(body)
	for n := range body.Descendants() {
		w.edit(n)
	}
	if s.css == "" {
		return w.box("overflow:auto", body)
	}
	if w.leftCost -= s.cost(body, 1, 0); w.leftCost < 0 {
		w.truncated = true
		return ""
	}
	class := strings.TrimSpace(mailBody + " " + attribute(body, "class"))
	body.Attr = slices.DeleteFunc(body.Attr, func(a html.Attribute) bool { return a.Key == "class" })
	body.Attr = append(body.Attr, html.Attribute{Key: "class", Val: class})
	// The parent of the style element is all that the sheet reaches. The box is outside it, so no rule can open it.
	inner := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	style := &html.Node{Type: html.ElementNode, Data: "style", DataAtom: atom.Style,
		Attr: []html.Attribute{{Key: "style", Val: "display:none!important"}}} // or "*{display:block}" would show it as text
	style.AppendChild(&html.Node{Type: html.TextNode, Data: s.css})
	inner.AppendChild(style)
	inner.AppendChild(body)
	return w.box("overflow:auto", inner)
}

// box writes n in a div. As that scrolls, nothing in it shows outside it, however big it is or where it floats.
func (w *walker) box(style string, n *html.Node) string {
	div := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div, Attr: []html.Attribute{{Key: "style", Val: style}}}
	div.AppendChild(n)
	out := capped{left: &w.leftHTML}
	if html.Render(&out, div) != nil {
		w.truncated = true
		return ""
	}
	return out.b.String()
}

// bodyToDiv keeps the colours of the page, which a div has only in its style.
func bodyToDiv(body *html.Node) {
	body.Data, body.DataAtom = "div", atom.Div
	attrs := body.Attr
	body.Attr = nil
	var colours, style string
	for _, a := range attrs {
		if (a.Key == "bgcolor" || a.Key == "text") && hexColour.MatchString(a.Val) {
			a.Val = "#" + a.Val
		}
		switch a.Key {
		case "bgcolor":
			colours += "background-color:" + a.Val + ";"
		case "text":
			colours += "color:" + a.Val + ";"
		case "style":
			style = a.Val
		default:
			body.Attr = append(body.Attr, a)
		}
	}
	if colours+style != "" {
		body.Attr = append(body.Attr, html.Attribute{Key: "style", Val: colours + style})
	}
}

// edit makes the styles, names and addresses of an element safe. It has a class or an ID only if there is a sheet.
func (w *walker) edit(n *html.Node) {
	attrs := n.Attr
	n.Attr = nil
	for _, a := range attrs {
		switch a.Key {
		case "hidden", "nowrap", "noshade", "open":
			a.Val = ""
		case "style":
			if a.Val = safeStyle(a.Val); a.Val == "" {
				continue
			}
		case "class":
			if a.Val = prefixed(a.Val); a.Val == "" {
				continue
			}
		case "id":
			if !isName(a.Val, "_-") {
				continue
			}
			a.Val = namePrefix + a.Val
		case "href":
			if a.Val = address(a.Val); a.Val == "" {
				continue
			}
			n.Attr = append(n.Attr, a)
			a = html.Attribute{Key: "rel", Val: "noopener noreferrer"}
		case "src":
			if a.Key, a.Val = w.picture(a.Val); a.Val == "" {
				continue
			}
		}
		n.Attr = append(n.Attr, a)
	}
}

// address gives an absolute http, https or mailto address, or nothing.
func address(s string) string {
	s = breaks.Replace(strings.TrimSpace(s)) // as a browser does
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "mailto" && (u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "") {
		return ""
	}
	return u.String()
}

// picture gives the attribute that says where a picture is. Only one that is in the page itself stays in src, so
// that showing the page loads nothing.
func (w *walker) picture(src string) (key, value string) {
	src = strings.TrimSpace(src)
	scheme, rest, _ := strings.Cut(src, ":")
	switch strings.ToLower(scheme) {
	case "data":
		if m := picture64.FindStringSubmatch(spaces.Replace(src)); m != nil {
			return "src", "data:image/" + strings.ToLower(m[1]) + ";base64," + m[2]
		}
		return "", ""
	case "cid":
		cid, err := url.PathUnescape(rest)
		if err != nil {
			return "", ""
		}
		return "data-file", w.fileID(cid)
	}
	if src = address(src); strings.HasPrefix(src, "http") {
		return "data-remote-src", src
	}
	return "", ""
}

var errFull = errors.New("too much was written")

// capped keeps what is written to it, and fails once that is more than what is left.
type capped struct {
	b    strings.Builder
	left *int
}

func (c *capped) Write(p []byte) (int, error) {
	if *c.left -= len(p); *c.left < 0 {
		return 0, errFull
	}
	return c.b.Write(p)
}
