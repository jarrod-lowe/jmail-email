package body

import (
	"bufio"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

const (
	pixel    = "data:image/png;base64,iVBORw0KGgo="
	boxStart = `<div style="overflow:auto"><div>`
	boxEnd   = `</div></div>`
)

func newWalker() *walker {
	return &walker{left: MaxText, leftHTML: MaxHTML, leftCost: maxCost, deadline: time.Now().Add(MaxTime), fileID: func(cid string) string {
		return map[string]string{"pic@example.com": "file-1"}[cid]
	}}
}

// show makes a page safe, with its style sheets, whatever its text.
func (w *walker) show(page string) string {
	_, _, sheet := w.html(page)
	return w.safe(page, "text", sheet)
}

// safeHTML gives what is inside the box, if the page shows anything.
func safeHTML(t testing.TB, page string) string {
	t.Helper()
	w := newWalker()
	out := w.show(page)
	if w.truncated {
		t.Fatal("truncated")
	}
	harmless(t, out)
	return strings.TrimSuffix(strings.TrimPrefix(out, boxStart), boxEnd)
}

// What the output may have. It is written out again here, so that a mistake in the policy is seen.
var (
	mayHave = strings.Fields(`a abbr address article aside b bdi bdo big blockquote br caption center cite code col
		colgroup dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 header hr i img ins kbd li
		main mark nav ol p pre q s samp section small span strike strong sub summary sup table tbody td tfoot th thead time tr
		tt u ul var wbr`)
	mayCarry = strings.Fields(`align alt bgcolor border cellpadding cellspacing color colspan dir face height hidden lang
		noshade nowrap open role rowspan size span start title type valign value width`)
	// CSS takes all that isn't ASCII for a letter.
	// Only letter-spacing may have a negative number.
	harmlessStyle = regexp.MustCompile(`(?i)^([a-z-]+:([a-z0-9 #%.,/'"_+\x{80}-\x{10ffff}-]|(rgb|hsl)a?\([^()]*\))+(;|$))+$`)
	harmfulStyle  = regexp.MustCompile(`(?i)(^|;)(position|top|right|bottom|left|inset.*|z-index|transform|translate|content|background|all|[a-z-]*(image|shadow|filter)):|:(.* )?-\.?\d`)
	closer        = regexp.MustCompile(`(?i)(^|;)letter-spacing:-([01]?(\.\d+)?|2(\.0+)?)px`)
	partFile      = regexp.MustCompile(`^p\d+(-\d+)*$`)
	inlinePicture = regexp.MustCompile(`^data:image/(png|jpeg|jpg|gif|webp);base64,[A-Za-z0-9+/]+=*$`)
)

func isHarmless(style string) bool {
	return harmlessStyle.MatchString(style) && !harmfulStyle.MatchString(closer.ReplaceAllString(style, "${1}letter-spacing:0"))
}

// harmless reads the output again as part of a page, as a browser would, and checks all that is in it.
func harmless(t testing.TB, out string) {
	t.Helper()
	if out == "" {
		return
	}
	page, err := html.Parse(strings.NewReader("<!DOCTYPE html><body><div>" + out + "</div><p id=after>x</p>"))
	if err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	body := page.LastChild.LastChild
	outer := body.FirstChild
	if after := outer.NextSibling; after == nil || after != body.LastChild || after.Data != "p" || len(after.Attr) != 1 || after.FirstChild.Data != "x" {
		t.Errorf("it left its box: %q", out)
	}
	for part := range outer.ChildNodes() {
		if part.Data != "div" || len(part.Attr) != 1 || !strings.HasPrefix(part.Attr[0].Val, "overflow:auto") {
			t.Errorf("not in a box: %q", out)
		}
		harmlessNames(t, part, harmlessSheet(t, part))
	}
	for n := range outer.Descendants() {
		if n.Type == html.TextNode || n.Data == "style" { // harmlessSheet has looked at it
			continue
		}
		if n.Type != html.ElementNode || n.Namespace != "" || !slices.Contains(mayHave, n.Data) {
			t.Errorf("<%s> in %q", n.Data, out)
		}
		for _, a := range n.Attr {
			ok := slices.Contains(mayCarry, a.Key)
			switch u, err := url.Parse(a.Val); a.Key {
			case "style":
				ok = isHarmless(a.Val)
			case "class", "id": // harmlessNames has looked at them
				ok = true
			case "href":
				ok = n.Data == "a" && err == nil && (u.Scheme == "mailto" || (u.Scheme == "http" || u.Scheme == "https") && u.Host != "") &&
					slices.Contains(n.Attr, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
			case "rel":
				ok = n.Data == "a"
			case "src":
				ok = n.Data == "img" && inlinePicture.MatchString(a.Val)
			case "data-remote-src":
				ok = n.Data == "img" && err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
			case "data-file":
				ok = n.Data == "img" && (a.Val == "file-1" || partFile.MatchString(a.Val))
			}
			if !ok || a.Namespace != "" {
				t.Errorf("%s=%q in %q", a.Key, a.Val, out)
			}
		}
	}
}

func TestSafeHTML(t *testing.T) {
	const rel = ` rel="noopener noreferrer"`
	tests := []struct{ name, page, want string }{
		// What ordinary email has.
		{"text", `<p>Hello <b>Bob</b> &amp; <i>Al</i></p>`, `<p>Hello <b>Bob</b> &amp; <i>Al</i></p>`},
		{"a whole page", `<!DOCTYPE html><html><head><title>t</title><meta charset=utf-8></head><body><p>x</p></body></html>`, `<p>x</p>`},
		{"a table", `<table width="600" cellpadding="0" bgcolor="#eee" align="center"><tr><td valign="top" colspan="2" nowrap>x</td></tr></table>`,
			`<table width="600" cellpadding="0" bgcolor="#eee" align="center"><tbody><tr><td valign="top" colspan="2" nowrap="">x</td></tr></tbody></table>`},
		{"a font", `<font color="red" face="Arial, 'Times New Roman'" size="+1">x</font>`, `<font color="red" face="Arial, &#39;Times New Roman&#39;" size="+1">x</font>`},
		{"a list", `<ol start="3" type="a"><li>x</ol>`, `<ol start="3" type="a"><li>x</li></ol>`},
		{"what Outlook adds", `<!--[if mso]><p>a</p><![endif]--><![if !mso]><p class=MsoNormal>b<o:p></o:p></p><![endif]>`, `<p>b</p>`},
		{"hidden", `<div hidden=until-found>x</div>`, `<div hidden="">x</div>`},
		{"a hidden preheader", `<div style="display:none !important;max-height:0;overflow:hidden;mso-hide:all">x</div>`,
			`<div style="display:none;max-height:0;overflow:hidden;">x</div>`},
		{"nothing is closed", `<table><tr><td><b>x`, `<table><tbody><tr><td><b>x</b></td></tr></tbody></table>`},
		{"a table in a paragraph", `<p>x<table><tr><td>y</table>`, `<p>x</p><table><tbody><tr><td>y</td></tr></tbody></table>`},

		// Links.
		{"web", `<a href="HTTPS://example.com/a?b=1&c=%2F+d#e" target=_top ping=//example.com>x</a>`, `<a href="https://example.com/a?b=1&amp;c=%2F+d#e"` + rel + `>x</a>`},
		{"mail", `<a href="mailto:bob@example.com?subject=Hi there">x</a>`, `<a href="mailto:bob@example.com?subject=Hi there"` + rel + `>x</a>`},
		{"a space and a line end", "<a href=\" https://example.com/a b\n/c\">x</a>", `<a href="https://example.com/a%20b/c"` + rel + `>x</a>`},
		{"no scheme", `<a href="//example.com/a">x</a>`, `<a href="https://example.com/a"` + rel + `>x</a>`},
		{"its own rel", `<a rel=opener href="http://example.com">x</a>`, `<a href="http://example.com"` + rel + `>x</a>`},
		{"relative", `<a href="/a">x</a><a href="a.html">x</a><a href="#a">x</a><a href="?a">x</a>`, `<a>x</a><a>x</a><a>x</a><a>x</a>`},
		{"no host", `<a href="https:example.com">x</a><a href="https:///example.com">x</a><a href="https:\\example.com">x</a>`, `<a>x</a><a>x</a><a>x</a>`},
		{"another scheme", `<a href="javascript:x()">x</a><a href="data:text/html,x">x</a><a href="` + pixel + `">x</a><a href="cid:pic@example.com">x</a><a href="tel:1">x</a>`,
			`<a>x</a><a>x</a><a>x</a><a>x</a><a>x</a>`},

		// Pictures.
		{"remote", `<img src="https://example.com/a.png?b=1" alt="A" width="10" height="5">`, `<img data-remote-src="https://example.com/a.png?b=1" alt="A" width="10" height="5"/>`},
		{"remote with no scheme", `<img src="//example.com/a.png" alt="">`, `<img data-remote-src="https://example.com/a.png" alt=""/>`},
		{"in a file", `<img src="cid:pic@example.com"><img src="CID:pic%40example.com">`, `<img data-file="file-1"/><img data-file="file-1"/>`},
		{"in an unknown file", `<img src="cid:other@example.com" alt="A">`, `<img alt="A"/>`},
		{"inline", `<img src="` + pixel + `"><img src="DATA:image/JPEG;base64,/9j/` + "\n" + ` 4A==">`, `<img src="` + pixel + `"/><img src="data:image/jpeg;base64,/9j/4A=="/>`},
		{"inline, of another kind", `<img src="data:image/svg+xml;base64,PHN2Zz4="><img src="data:image/png,x"><img src="data:image/png;base64,<x>"><img src="data:text/html;base64,PHN2Zz4=">`,
			`<img/><img/><img/><img/>`},
		{"relative picture", `<img src="a.png"><img src="file:///a">`, `<img/><img/>`},
		{"srcset", `<img srcset="https://example.com/a 1x" sizes="1px"><picture><source srcset="https://example.com/b"><img src="https://example.com/c"></picture>`,
			`<img/><img data-remote-src="https://example.com/c"/>`},
		{"forged", `<img data-file="file-1" data-remote-src="https://example.com/a"><p data-file="file-1">x</p>`, `<img/><p>x</p>`},
		{"backgrounds", `<table background="https://example.com/a"><tr><td background="https://example.com/b">x</table>`, `<table><tbody><tr><td>x</td></tr></tbody></table>`},

		// Styles.
		{"kept", `<p style="COLOR: #333; font: bold 14px/1.5 'Open Sans', Arial; margin:0 auto; border:1px solid rgb(1, 2, 3); width:50%">x</p>`,
			`<p style="color:#333;font:bold 14px/1.5 &#39;Open Sans&#39;,Arial;margin:0 auto;border:1px solid rgb(1,2,3);width:50%;">x</p>`},
		{"a plain background", `<p style="background:#FFF">x</p><p style="background: rgba(0,0,0,.5) !important">x</p>`,
			`<p style="background-color:#FFF;">x</p><p style="background-color:rgba(0,0,0,.5);">x</p>`},
		{"a background with more", `<p style="background:url('//example.com/a') no-repeat center / cover #eee">x</p><p style="background:RED url(//example.com/a)">x</p><p style="background:url(//example.com/a) rgb(1,2,3)">x</p>`,
			`<p style="background-color:#eee;">x</p><p style="background-color:RED;">x</p><p style="background-color:rgb(1,2,3);">x</p>`},
		{"a background with no colour", `<p style="background:url(//example.com/a) top">x</p><p style="background:linear-gradient(red, rgb(1,2,3))">x</p><p style="background:rgb(1">x</p>`, `<p>x</p><p>x</p><p>x</p>`},
		{"the good ones among bad ones", `<p style="color:red;background-image:url(//example.com/a;b);top:0;height:2px">x</p>`, `<p style="color:red;height:2px;">x</p>`},
		{"negative and huge numbers", `<p style="margin-top:-1px;margin:0 -1px;text-indent:-9999px;letter-spacing:-.1em;letter-spacing:-2.1px;letter-spacing:-1;width:10001px;height:1e9px;padding:10000px">x</p>`, `<p style="padding:10000px;">x</p>`},
		{"closer letters", `<p style="letter-spacing:-0.5px;letter-spacing:-2PX">x</p>`, `<p style="letter-spacing:-0.5px;letter-spacing:-2PX;">x</p>`},
		{"sums and variables", `<p style="width:calc(0px - 9px);color:var(--x);--x:red;height:attr(x)">x</p>`, `<p>x</p>`},
		{"escapes", `<p style="p\6fsition:fixed;color:\72 ed;background:u\72l(//example.com/a)">x</p>`, `<p>x</p>`},
		{"quotes", `<p style="font:1px 'a;color:red">x</p><p style="font-family:'a:b';color:red">x</p>`, `<p>x</p><p style="color:red;">x</p>`},
		{"too long", `<p style="color:red;` + strings.Repeat(" ", maxStyle) + `">x</p>`, `<p>x</p>`},

		// The rest of what goes.
		{"names", `<p id=a class=b>x</p><a name=c>x</a><img src="cid:pic@example.com" usemap=#m ismap><map name=m><area href="https://example.com"></map>`, `<p>x</p><a>x</a><img data-file="file-1"/>`},
		{"what is never shown", `<style>a{}</style><script>x()</script><noscript>n</noscript><template>t</template><select><option>o</select><textarea>a</textarea><svg><text>s</text></svg><math><mi>m</math>x`, `x`},
		{"a form", `<form action=//example.com><input value=a><button onclick=x()>Go</button></form>`, `Go`},
		{"ends of what isn't open", `</div></td></table></div></body></html><p>x</p>`, `<p>x</p>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := safeHTML(t, tt.page); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// The body of the page becomes a div in the box.
func TestBodyElement(t *testing.T) {
	tests := []struct{ name, page, want string }{
		{"attributes", `<body bgcolor="#000000" text="white" link=red onload=x()>x`, `<div style="background-color:#000000;color:white;">x`},
		{"colours with no #", `<body bgcolor="ffffff">x`, `<div style="background-color:#ffffff;">x`},
		{"style", `<body style="margin:0;background:#eee;color:#111;position:fixed" bgcolor=red>x`, `<div style="background-color:red;margin:0;background-color:#eee;color:#111;">x`},
		{"on the way", `<p>a</p><body bgcolor=red><p>b</p>`, `<div style="background-color:red;"><p>a</p><p>b</p>`},
		{"what only looks like a colour", `<body title=facade>x`, `<div title="facade">x`},
		{"more than a colour", `<body bgcolor="red;position:fixed" text="url(x)">x`, `<div>x`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := newWalker().show(tt.page)
			harmless(t, got)
			if want := `<div style="overflow:auto">` + tt.want + boxEnd; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// Each of these runs something, loads something or leaves its box, if a sanitiser gets it wrong.
var attacks = []string{
	`<ScRiPt >x()</sCrIpT >`, `<img/src=x/onerror=x()>`, `<body onload=x()>x`, `<div onmouseover=x() ONCLICK=x()>x</div>`,
	`<svg onload=x()></svg>`, `<svg><a><animate attributeName=href values="javascript:x()"/><text y=20>x</text></a></svg>`,
	`<svg><![CDATA[><image href="x" onerror=x() />]]></svg><![CDATA[<img src=x onerror=x()>]]>`,
	`<form><math><mtext></form><form><mglyph><style></math><img src onerror=x()>`,
	`<math><mtext><table><mglyph><style><!--</style><img title="--&gt;&lt;img src=1 onerror=x()&gt;">`,
	`<math><annotation-xml encoding="text/html"><style><img src=x onerror=x()></style></annotation-xml></math>`,
	`<svg></p><style><a id="</style><img src=1 onerror=x()>">`,
	`<svg><title><style><img src=x onerror=x()></style></title></svg>`,
	`<svg><foreignObject><p><style></svg><img src=x onerror=x()></style></foreignObject></svg>`,
	`<noscript><p title="</noscript><img src=x onerror=x()>">`, `<title><p title="</title><img src=x onerror=x()>">`,
	`<textarea><p title="</textarea><img src=x onerror=x()>">`, `<xmp><p title="</xmp><img src=x onerror=x()>">`,
	`<noembed><p title="</noembed><img src=x onerror=x()>">`, `<iframe><p title="</iframe><img src=x onerror=x()>">`,
	`<p>a<plaintext><img src=x onerror=x()></p>`, `<!--><img src=x onerror=x()>-->`, `<!-- --!><img src=x onerror=x()>-->`,
	`<!---><img src=x onerror=x()>-->`, `<template><img src=x onerror=x()></template><template><script>x()</script>`,
	`<select><template><style><!--</style><a rel="--></style></template></select><img src=x onerror=x()>">`,
	`<select><iframe></select><img src=x onerror=x()></iframe>`, `<table><font size="<img src=x onerror=x()>"><td></font><img src=x onerror=x()>`,
	`<?xml <img src=x onerror=x()> ?></ <img src=x onerror=x()>`,
	`<a href="http://example.com/" href="javascript:x()" title=a title="><img src=x onerror=x()>">x</a>`,
	`<a href="&#106;&#97;vascript&colon;x()">x</a>&lt;img src=x onerror=x()&gt;`,
	"<scr\x00ipt>x()</scr\x00ipt><img src=x oner\x00ror=x()><\x00img src=x onerror=x()><a href=\"java\x00script:x()\">x</a>",
	"<a href=\"java\tscript:x()\">x</a><a href=\"java&NewLine;script:x()\">x</a><a href=\"\x01javascript:x()\">x</a><a href=\"\u00a0javascript:x()\">x</a>",
	`<a href="/\example.com">x</a><a href="vbscript:x">x</a><a href="file:///etc/passwd">x</a><a href="blob:x">x</a>`,
	`<a href="https://example.com\@example.org">x</a><a href="//">x</a><a href="//:80">x</a><a href="https://[::1">x</a>`,
	`<div style="background:u/**/rl(//example.com)">x</div><div style="background:/*;*/url(//example.com)">x</div><div style="color:red;/*;background:red*/background:url(//example.com)">x</div>`,
	"<div style=\"font-family:'a\n;background:url(//example.com);'\">x</div><div style=\"font-family:'\\';background:url(//example.com);'\">x</div>",
	`<div style="color:red}*{background:url(//example.com)">x</div><div style="list-style:url(//example.com)">x</div>`,
	`<div style="background:image-set('//example.com' 1x);cursor:url(//example.com),auto;content:url(//example.com);border-image:url(//example.com) 1;filter:url(//example.com#a)">x</div>`,
	`<div style="width:expression(x());behavior:url(//example.com);-moz-binding:url(//example.com)">x</div>`,
	`<style>@import url(//example.com);*{background:url(//example.com)}</style><!--<style>--><style>*{background:url(//example.com)}</style>-->`,
	`<div style="position:fixed;inset:0;z-index:9">x</div><div style="position:/**/fixed;top:0;left:0">x</div><div style="POSITION:ABSOLUTE!important">x</div>`,
	`<div style="transform:scale(99);translate:-9px;scale:99;margin-block:-9px;box-shadow:0 0 0 999px red;outline:999px solid red">x</div>`,
	`<meta http-equiv=refresh content="0;url=//example.com"><base href=//example.com><link rel=stylesheet href=//example.com><a href=x>x</a>`,
	`<iframe srcdoc="<script>x()</script>"></iframe><object data=//example.com></object><embed src=//example.com><applet code=x></applet>`,
	`<frameset onload=x()><frame src=//example.com></frameset>`, `<video poster=//example.com src=//example.com autoplay></video><audio src=x onerror=x()>`,
	`<input autofocus onfocus=x()><button formaction="javascript:x()">x</button><input type=image src=//example.com>`,
	`<a id=location name=location>x</a><img name=body><form id=document name=getElementById></form>`,
	`<div is=x-y slot=z contenteditable tabindex=1 accesskey=x popover>x</div><details open ontoggle=x()>x</details><marquee onstart=x()>x</marquee>`,
	`<ul><li><div><object><li>x</li></object></div></li></ul><h1>x</h1>`, `<li><div><marquee><li>x</li></marquee></div></li></div><h1>x</h1>`,
	`</p></div></div><h1>x</h1>`, `<table><tr></div><td></div></table></div>x`, `<a href=//example.com><table><a href=//example.com><td></a></div>x`,
	`<p>hello <a href="http://example.com/?x=`, `<p>hello</p><!-- <p>rest`, `<math xlink:href="javascript:x()"><maction xlink:href="javascript:x()">x</maction></math>`,
}

const kept = `<style>*,p,.a,#b{color:red}</style>` // a sheet that stays

func TestAttacks(t *testing.T) {
	for _, attack := range attacks {
		for _, page := range []string{attack, "<table><tr><td>" + attack, "<p><b><a>" + attack, kept + attack,
			"<style>.a{color:red}" + attack + "</style>", kept + "<table><tr><td>" + attack} {
			if out := safeHTML(t, page); strings.Contains(out, "example.com") && strings.Contains(attack, "style") {
				t.Errorf("an address was left in %q", out)
			}
		}
	}
}

// The HTML comes from the parts that the text comes from.
func TestSafeParts(t *testing.T) {
	image := "Content-Type: image/png\nContent-ID: <pic>\n\nx"
	boxed := func(s string) string { return boxStart + s + boxEnd }
	const plain = `<div style="overflow:auto;white-space:pre-wrap">`
	tests := []struct{ name, email, want string }{
		{"nothing", "", ""},
		{"plain", "Subject: x\n\n<b>hi", ""},
		{"HTML", asHTML + "<p>hi", boxed("<p>hi</p>")},
		{"HTML that shows nothing", asHTML + "<p>&nbsp;&#8203;</p>", ""},
		{"HTML that the policy loses", asHTML + "<select>a<p>b", ""},
		{"HTML that shows only a picture", asHTML + "<img src=//example.com/a>", boxed(`<img data-remote-src="https://example.com/a"/>`)},
		{"alternative", multi("alternative", asPlain+"plain", asHTML+"<p>html"), boxed("<p>html</p>")},
		{"alternative with only a picture", multi("alternative", asPlain+"plain", asHTML+"<img src=x>"), boxed("<img/>")},
		{"alternative with only a picture, and no text", multi("alternative", asPlain, asHTML+"<img src=x>"), boxed("<img/>")},
		{"related", multi("related", asHTML+"<p>page<img src=cid:pic>", image), boxed("<p>page<img/></p>")},
		{"mixed", multi("mixed", asPlain+"a <b>\n  c", asHTML+"<p>two", asHTML+"<img src=x>", asPlain+"end"),
			plain + "a &lt;b&gt;\n  c</div>" + boxed("<p>two</p>") + boxed("<img/>") + plain + "end</div>"},
		{"mixed in mixed", multi("mixed", "Content-Type: multipart/mixed; boundary=C\n\n"+inside("C", asPlain+"a", asPlain+"b"), asHTML+"<p>c"),
			plain + "a\n\nb</div>" + boxed("<p>c</p>")},
		{"mixed with no HTML", multi("mixed", asPlain+"a", asPlain+"b"), ""},
		{"a charset", "Content-Type: text/html; charset=iso-8859-1\n\ncaf\xe9", boxed("café")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := parse(t, tt.email)
			harmless(t, b.HTML)
			if b.HTML != tt.want || b.Truncated {
				t.Errorf("got  %+v\nwant %s", b, tt.want)
			}
		})
	}
}

// Past a limit there is no HTML at all, and the text is as it was.
func TestSafeLimits(t *testing.T) {
	const start, size = "<p>hi</p>", 100_000
	var bold strings.Builder // each is opened again in every paragraph after the table
	bold.WriteString("<table>")
	for i := range 400 {
		fmt.Fprintf(&bold, "<b title=%d>", i)
	}
	big := asHTML + bold.String() + "</table>" + strings.Repeat("<p>x</p>", 5) // about 40 KB
	quotes := strings.Repeat(`"`, size/5)                                      // each is five characters once it is escaped
	long := func(size int) string { return start + strings.Repeat("x", size-len(start+boxStart+boxEnd)) }
	for _, tt := range []struct {
		name, email string
		kept        bool
	}{
		{"as big as it may be", asHTML + long(size), true},
		{"bigger by one", asHTML + long(size+1), false},
		{"bigger when escaped", asHTML + start + quotes, false},
		{"two much bigger as trees", multi("mixed", asHTML+start, big, big), true},
		{"three much bigger as trees", multi("mixed", asHTML+start, big, big, big), false},
		{"plain text, bigger when escaped", multi("mixed", asHTML+start, asPlain+quotes), false},
		{"a good part and one too deep", multi("mixed", asHTML+start, asHTML+strings.Repeat("<div>", 600)), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := bufio.NewReader(strings.NewReader(tt.email))
			h, err := header.Read(r)
			if err != nil {
				t.Fatal(err)
			}
			b, err := read(r, h, MaxBytes, MaxText, size)
			if err != nil || b.Truncated == tt.kept || b.HTML == "" == tt.kept || len(b.HTML) > size || !strings.HasPrefix(b.Text, "hi") || b.Lossy {
				t.Errorf("%v, Truncated %v, %d bytes of HTML, Text %.20q", err, b.Truncated, len(b.HTML), b.Text)
			}
		})
	}

	w := newWalker()
	w.deadline = time.Now()
	if out := w.safe(start, "hi", sheet{}); out != "" || !w.truncated {
		t.Errorf("too late, but got %q", out)
	}
}

// Time and memory must stay within bounds, whatever the page has.
func TestSafeCost(t *testing.T) {
	const size = 1 << 16 // CI's race detector makes it many times slower
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	many := func(start, each, end string) string { // each has a number, so that none is the same
		var b strings.Builder
		for b.WriteString(start); b.Len() < size; {
			fmt.Fprintf(&b, each, b.Len())
		}
		return b.String() + end
	}
	for name, page := range map[string]string{
		"attributes":         many("<p", " a%d", ">x"),
		"fonts":              many("", "<font size=%d><p>", ""),
		"styles":             fill(`<p style="color:red;margin:0">x</p>`),
		"a long style":       `<p style="` + fill("color:red;") + `">x`,
		"brackets":           fill(`<p style="color:` + strings.Repeat("(", maxStyle-10) + `">x`),
		"quotes in a style":  fill(`<p style="` + strings.Repeat("'", maxStyle) + `">x`),
		"escapes":            fill(`<p style="color:` + strings.Repeat(`\41 `, maxStyle/4-10) + `">x`),
		"comments":           fill(`<p style="` + strings.Repeat("/*", maxStyle/2) + `">x`),
		"a font, badly":      fill(`<p style="font: normal` + strings.Repeat(" ", maxStyle-50) + `16px !">x`),
		"links in one other": fill("<a href=//example.com><p>"),
		"a big picture":      `<img src="data:image/png;base64,` + fill("aaaa") + `">`,
		"a long address":     `<a href="//example.com/` + fill("%41") + `">x`,
		"amps":               fill("&"),

		// Style sheets.
		"a big sheet":          "<style>" + many("", ".a%d>p{color:red}", "</style>x"),
		"braces":               "<style>" + fill("{") + "</style>x",
		"rules in rules":       "<style>" + fill("a{") + "</style>x",
		"@media in one other":  "<style>" + fill("@media all{") + "a{color:red}</style>x",
		"many @media":          "<style>" + fill("@media all{a{color:red}}") + "</style>x",
		"round brackets":       "<style>p" + fill("(") + "{color:red}</style>x",
		"functions":            "<style>p" + fill(":not(") + "{color:red}</style>x",
		"closing brackets":     "<style>" + fill("p{)}") + fill(")") + "</style>x",
		"a list of selectors":  "<style>" + fill("a,") + "a{color:red}</style>x",
		"a long selector":      "<style>" + fill("a ") + "{color:red}</style>x",
		"a long name":          "<style>." + fill("a") + "{color:red}</style><p class=" + fill("a") + ">x",
		"a long declaration":   "<style>p{color:" + fill("red ") + "}</style>x",
		"selectors that grow":  "<style>" + many("", "div div div div,.a%d", "{color:red}</style>x"),
		"comments in a sheet":  "<style>" + fill("/**/") + "p{color:red}</style>x",
		"quotes in a sheet":    "<style>p{color:red}" + fill(`"'`) + "</style>x",
		"media of a sheet":     `<style media="` + fill("(") + `">p{color:red}</style>x`,
		"many sheets":          fill("<style>p{color:red}</style>") + "x",
		"empty sheets, deep":   strings.Repeat("<div>", 400) + fill("<style> </style>") + "x",
		"many classes":         kept + `<p class="` + many("", "a%d ", `">x`),
		"classes in one other": kept + "<table>" + strings.Repeat("<b class='a b c'>", 400) + "</table>" + strings.Repeat("<p>x</p>", 100),
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
			w, before, start, styles := newWalker(), allocated(), time.Now(), sheet{}
			if err == nil { // fonts are too many elements in one another
				styles = scopedSheet(doc) // hide, which comes next, has its own limits
			}
			out := w.safe(page, "x", styles)
			used, took := allocated()-before, time.Since(start)
			t.Logf("%d bytes, %d MB in %v", len(out), used>>20, took)
			harmless(t, out)
			if took > MaxTime/4 || used > 3*MaxMemory {
				t.Errorf("%d MB in %v", used>>20, took)
			}
		})
	}
}
