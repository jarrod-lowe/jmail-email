package body

import (
	"strings"

	"codeberg.org/readeck/go-readability/v2/render"
	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

// What a page doesn't show. Style sheets aren't looked at. Nor are sizes: a wrapper often has none, round text
// that has its own.
const (
	notShown = `noembed, noframes, noscript, script, select, template, textarea, title, [hidden], ` +
		`[style*="display:none" i], [style*="display: none" i], ` +
		`[style*="visibility:hidden" i], [style*="visibility: hidden" i]`

	// InnerText begins a line for each of these, but doesn't end it.
	paragraphs = `blockquote, dl, h1, h2, h3, h4, h5, h6, ol, p, pre, table, ul`
	lines      = `address, article, aside, caption, center, dd, details, div, dt, fieldset, figcaption, figure, ` +
		`footer, form, header, li, main, nav, section, summary, tr`
)

// html gives the text that a page shows.
func (w *walker) html(page string) string {
	r := limit(strings.NewReader(page), len(page), w.deadline)
	doc, err := goquery.NewDocumentFromReader(r)
	w.truncated = w.truncated || r.passed || err != nil
	if err != nil { // more elements in one another than the parser allows
		return ""
	}
	doc.Find(notShown).Remove()
	doc.Find(`[aria-hidden]`).RemoveAttr("aria-hidden") // InnerText would leave it out, but a person sees it
	around(doc.Find(paragraphs), "p")
	around(doc.Find(lines), "div")
	return render.InnerText(doc.Get(0))
}

// around puts an empty element on both sides of each block.
func around(blocks *goquery.Selection, name string) {
	blocks.BeforeNodes(&html.Node{Type: html.ElementNode, Data: name})
	blocks.AfterNodes(&html.Node{Type: html.ElementNode, Data: name})
}
