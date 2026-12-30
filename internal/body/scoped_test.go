package body

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// What a sheet may have, written out again here as in safe_test.go.
var (
	sheetMedia    = regexp.MustCompile(`^@media [\pL\pN ():,./-]*\{`)
	sheetRule     = regexp.MustCompile(`^([^{}]+)\{([^{}]+)\}`)
	sheetSelector = regexp.MustCompile(`^(\*|[\pL\pN-]+|[.#]m-[\pL\pN_-]+|\.mail-body\)|` +
		`:nth-(last-)?(child|of-type)\([a-zA-Z0-9+-]+\)|:(not|is|where)\(|::?[\pL\pN-]+|\)|[ >+~,]|` +
		`\[(class|id)(([~^|]?="m-[\pL\pN_-]+( m-[\pL\pN_-]+)*")|([*$]="[\pL\pN_ -]+"))?\])`)
	ownName = regexp.MustCompile(`^m-[\pL\pN_-]+$`)
)

// harmlessSheet checks the style sheet of a box, and says whether there is one.
func harmlessSheet(t testing.TB, box *html.Node) bool {
	t.Helper()
	var sheets []*html.Node
	for n := range box.Descendants() {
		if n.Type == html.ElementNode && n.Data == "style" {
			sheets = append(sheets, n)
		}
	}
	if len(sheets) == 0 {
		return false
	}
	style := sheets[0]
	inner := box.FirstChild
	if len(sheets) > 1 || style.Parent != inner || inner.PrevSibling != nil || inner.NextSibling != nil || len(inner.Attr) != 0 ||
		inner.FirstChild != style || style.NextSibling != inner.LastChild || inner.LastChild.Data != "div" ||
		!slices.Contains(strings.Fields(attribute(inner.LastChild, "class")), "mail-body") ||
		len(style.Attr) != 1 || attribute(style, "style") != "display:none!important" {
		t.Errorf("a style sheet in the wrong place")
		return true
	}
	all := style.FirstChild.Data
	sheet, ok := strings.CutPrefix(all, "@scope{")
	if !ok || strings.ContainsAny(all, `<\&`) || strings.Count(all, "{") != strings.Count(all, "}") {
		t.Errorf("a bad style sheet: %q", all)
	}
	depth := 1
	for sheet != "" && depth > 0 {
		if sheet[0] == '}' {
			depth, sheet = depth-1, sheet[1:]
		} else if m := sheetMedia.FindString(sheet); m != "" {
			depth, sheet = depth+1, sheet[len(m):]
			if strings.Count(m, "(") != strings.Count(m, ")") {
				t.Errorf("a bad %q", m)
			}
		} else if m := sheetRule.FindStringSubmatch(sheet); m != nil {
			harmlessSelectors(t, m[1])
			for d := range strings.SplitSeq(strings.TrimSuffix(m[2], ";"), ";") {
				if !isHarmless(strings.TrimSuffix(d, "!important")) {
					t.Errorf("a bad %q in %q", d, m[0])
				}
			}
			sheet = sheet[len(m[0]):]
		} else {
			t.Errorf("a bad style sheet from %q", sheet)
			return true
		}
	}
	if depth != 0 || sheet != "" {
		t.Errorf("%d too few ends, and then %q in %q", depth, sheet, all)
	}
	return true
}

func harmlessSelectors(t testing.TB, all string) {
	t.Helper()
	depth := 0
	for rest := all; rest != ""; {
		m := sheetSelector.FindString(rest)
		if m == "" || m == ".mail-body)" && !strings.HasSuffix(all[:len(all)-len(rest)], "(") {
			t.Errorf("a bad selector from %q in %q", rest, all)
			return
		}
		depth += strings.Count(m, "(") - strings.Count(m, ")")
		if rest = rest[len(m):]; depth < 0 {
			break
		}
	}
	if depth != 0 {
		t.Errorf("brackets that don't fit in %q", all)
	}
}

// harmlessNames checks the classes and IDs of a box, which it has only for a sheet.
func harmlessNames(t testing.TB, box *html.Node, hasSheet bool) {
	t.Helper()
	for n := range box.Descendants() {
		for _, a := range n.Attr {
			if a.Key != "class" && a.Key != "id" {
				continue
			}
			for i, name := range strings.Fields(a.Val) {
				isBody := name == "mail-body" && a.Key == "class" && i == 0 && n.Parent.Parent == box
				if !hasSheet || !isBody && !ownName.MatchString(name) {
					t.Errorf("%s=%q", a.Key, a.Val)
				}
			}
		}
	}
}

// sheetOf gives what is in the @scope of a page.
func sheetOf(t testing.TB, page string) string {
	t.Helper()
	_, sheet, found := strings.Cut(safeHTML(t, page), "@scope{")
	if !found {
		return ""
	}
	sheet, _, _ = strings.Cut(sheet, "}</style>")
	return sheet
}

// everySheet has some of all that a sheet can have.
const everySheet = `<!-- @import "a"; body,table.a>td:first-child,#b+p~*::first-line,[class*='x y'],div:not(.a, #b):nth-child(2n + 1){
	color:RED!important;font:bold 1px/2 'A b',c;letter-spacing:-1px} @media only screen and (max-width:600px),print{html .a{width:100%!important}
	@media (min-aspect-ratio:1/2){:root{color:rgb(1,2,3)}}} @font-face{font-family:x;src:url(y)} /* c */ --> .z{margin:0;.y{color:red}padding:0}`

func TestScopedSheets(t *testing.T) {
	const r = "{color:red}"
	const R = "{color:red;}"
	tests := []struct{ name, sheet, want string }{
		// Selectors.
		{"tags", "P, td,h1 a" + r, "p,td,h1 a" + R},
		{"names", ".a.b #c, td.d_e-f, .é" + r, ".m-a.m-b #m-c,td.m-d_e-f,.m-é" + R},
		{"beside and inside", "p > a, p+a , p ~ a,* a" + r, "p>a,p+a,p~a,* a" + R},
		{"the body and the page", "body, html, :ROOT, body.a > p, html body" + r,
			"div:where(.mail-body),div:where(:scope),:scope,div:where(.mail-body).m-a>p,div:where(:scope) div:where(.mail-body)" + R},
		{"a div, which isn't the body", "div.a" + r, "div:where(:not(.mail-body)).m-a" + R},
		{"an email's own names of ours", ".mail-body, #mail-body, .m-a" + r, ".m-mail-body,#m-mail-body,.m-m-a" + R},
		{"pseudo", "a:HOVER, p::first-line, p:first-child:before, ::-moz-selection" + r, "a:hover,p::first-line,p:first-child:before,::-moz-selection" + R},
		{"functions", "p:not(.a , #b), :is(p.a,b), :where( .a ) a" + r, "p:not(.m-a,#m-b),:is(p.m-a,b),:where(.m-a) a" + R},
		{"functions with more than one element", "p:not(.a b), :is(a, b > a), :where(a+b), :is(a~b), :not(:is(a b))" + r, ""},
		{"counting", "p:nth-child(2n + 1), p:nth-last-child(odd), p:nth-of-type(-n+3), p:nth-last-of-type(2), p:nth-child(2n - 1)" + r,
			"p:nth-child(2n+1),p:nth-last-child(odd),p:nth-of-type(-n+3),p:nth-last-of-type(2),p:nth-child(2n-1)" + R},
		{"other functions", "p:has(a), p:lang(en), p:nth-child(1 of .a), p:not(:has(a)), p:not(), ::part(a), p:nth-child(x), ::not(a)" + r, ""},
		{"attributes", `[class], [ID], [class="a  b"], [class=a], [class~='a'], [class^=a], [class|=a], [ id = "a" ]` + r,
			`[class],[id],[class="m-a m-b"],[class="m-a"],[class~="m-a"],[class^="m-a"],[class|="m-a"],[id="m-a"]` + R},
		{"parts of attributes", `[class*="col-"], [class$=a], [class*="a b"]` + r, `[class*="col-"],[class$="a"],[class*="a m-b"]` + R},
		{"parts of our own names", `[class*=m], [class*="m-"], [class*="-"], [class$="-"], [class*=" "], [class*=body], [class*=mail]` + r,
			`[class*="body"]:where(:not(.mail-body)),[class*="mail"]:where(:not(.mail-body))` + R},
		{"other attributes", `[href], a[href^="http"], [data-x=a], [style*="a"], [class=a i], [class=""], [class="a:b"], [*|class=a], [class=1], []` + r, ""},
		{"a bad one among good ones", "p, a:has(b), .a\\:b, td" + r, "p,td" + R},
		{"bad ones", "p a:b(c)" + r + "> p" + r + "p >" + r + "p > > a" + r + "&.a" + r + "a|p" + r + "p*" + r + "p$" + r + r + ",{color:red}" + "a:" + r + "a::" + r + "." + r, ""},
		{"names that aren't", "#1a, .5x, .1, .-, #\\61, .--a, .a.5x, 5x" + r, ""},
		{"a comment in a selector", "p/**/a" + r + "p/**/ a" + r + "./**/b" + r, "p a" + R + ".m-b" + R},
		{"a long selector", strings.Repeat("a ", maxTokens/2) + "a" + r + strings.Repeat("a ", maxTokens/2-1) + "a" + r,
			strings.Repeat("a ", maxTokens/2-1) + "a" + R},
		{"a long name", "." + strings.Repeat("a", 101) + ",." + strings.Repeat("a", 100) + r, ".m-" + strings.Repeat("a", 100) + R},

		// Values.
		{"values", `p{COLOR:#FFF;margin:0 auto;font:bold 1px/2 "A b",c;background:url(//example.com/a) RED}`, `p{color:#FFF;margin:0 auto;font:bold 1px/2 "A b",c;background-color:RED;}`},
		{"important", "p{color:red ! IMPORTANT;background:red!important;margin:0 !ie;padding:0}", "p{color:red!important;background-color:red!important;padding:0;}"},
		{"bad values", `p{color:red;margin:-1px;width:calc(1px);position:fixed;z-index:9;--x:red;color:var(--x);content:"a";width:99999px;*color:red;_color:red;-x:y}`, "p" + R},
		{"closer letters", "p{letter-spacing:-.5px;letter-spacing:-3px;letter-spacing:-1em;word-spacing:-1px}", "p{letter-spacing:-.5px;}"},
		{"a mistake in a rule", "p{color red;color:red;;margin:0 0 (;} a" + r, "p" + R},
		{"nothing in a rule", "p{} a{x:y} @media screen{p{}} @media screen{}", ""},

		// Media.
		{"media", "@media only screen and (max-width: 480px), PRINT and (min-resolution:1.5dppx){p" + r + "} a" + r, "@media only screen and (max-width:480px),PRINT and (min-resolution:1.5dppx){p" + R + "}a" + R},
		{"other media", "@media (prefers-color-scheme:dark){p" + r + "}@media (min-aspect-ratio:16/9) and (not (hover)){p" + r + "}@media(width:1px){p" + r + "}@media{p" + r + "}",
			"@media (prefers-color-scheme:dark){p" + R + "}@media (min-aspect-ratio:16/9) and (not (hover)){p" + R + "}@media (width:1px){p" + R + "}@media {p" + R + "}"},
		{"bad media", "@media (width<=600px){p" + r + "}@media screen/**/and (hover){p" + r + "}@media \"a\"{p" + r + "}@media a\\b{p" + r + "}@media f(x){p" + r + "}@media ((((((hover)))))){p" + r + "} a" + r, "a" + R},
		{"media in media", "@media screen{p" + r + "@media (hover){p" + r + "}a" + r + "}", "@media screen{p" + R + "@media (hover){p" + R + "}a" + R + "}"},
		{"media too deep", strings.Repeat("@media screen{p"+r, 6) + strings.Repeat("}", 6), strings.Repeat("@media screen{p"+R, 5) + strings.Repeat("}", 5)},

		// Other at-rules, with what is in them.
		{"other at-rules", `@charset "a";@import url(//example.com/a);@import "a" screen;@namespace a url(b);@font-face{font-family:a;color:red}@supports (color:red){p` + r +
			"}@layer a{p" + r + "}@layer b;@keyframes a{from{color:red}to{color:red}}@page{color:red}@scope (p){a" + r + "}@container (width:1px){p{color:red}}@-moz-document url(){p" + r +
			"}@-webkit-media{p" + r + "}@x{p{a{color:red}}}@property --a{color:red}@starting-style{p" + r + "}@supports (a:b){@media screen{p" + r + "}} a" + r, "a" + R},

		// Rules in rules.
		{"nested", "p{color:red;&:hover{margin:0}.a{margin:0;b{margin:0}}@media screen{margin:0}padding:0} a" + r, "p{color:red;padding:0;}a" + R},
		{"nested, in media", "@media screen{p{a{b{color:red}}margin:0}a" + r + "}b" + r, "@media screen{p{margin:0;}a" + R + "}b" + R},

		// Comments, and what is broken.
		{"comments", "<!-- p" + r + " /* a{} } */ a" + r + " -->", "p" + R + "a" + R},
		{"no ends", "@media screen{p{color:red", "@media screen{p" + R + "}"},
		{"no ends, and then a comment", "@media screen{p{color:red;/*", "@media screen{p" + R + "}"},
		{"too many ends", "p" + r + "}}} a" + r, "p" + R + "a" + R},
		{"a selector with no rule in media", "@media screen{p" + r + "; } a" + r, "@media screen{p" + R + "}a" + R},
		{"a bracket too many in media", "@media screen{p" + r + "p ) {margin:0}} a" + r, ""},
		{"a bracket too many in an at-rule", "p{color:red;@media ) screen{margin:0}} a" + r, ""},
		{"a star in a rule", "p{color:red;*} a" + r, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sheetOf(t, "<style>"+tt.sheet+"</style>x"); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// With a sheet, there are names and one more div.
func TestPagesWithSheets(t *testing.T) {
	const start, end = `<div style="overflow:auto"><div><style style="display:none!important">@scope{`, `</div></div></div>`
	const p, P = `<style>p{color:red}</style>`, `p{color:red;}}</style>`
	tests := []struct{ name, page, want string }{
		{"names", p + `<p class="a  b" id=c>x</p>`, start + P + `<div class="mail-body"><p class="m-a m-b" id="m-c">x</p>` + end},
		{"the body", `<head>` + p + `</head><body class="a facade" id=b style="margin:0" bgcolor=red>x`,
			start + P + `<div id="m-b" style="background-color:red;margin:0;" class="mail-body m-a m-facade">x` + end},
		{"a body with a name like a colour", p + `<body class=facade>x`, start + P + `<div class="mail-body m-facade">x` + end},
		{"names that no selector can have", p + `<p class="a:b c mail-body" id="a b">x</p><p class="a/b" id="">y</p>`,
			start + P + `<div class="mail-body"><p class="m-c m-mail-body">x</p><p>y</p>` + end},
		{"none that stays", `<style>p{position:fixed}</style><p class=a id=b>x</p>`, boxStart + `<p>x</p>` + boxEnd},
		{"two, and one in the body", p + `<p>x</p><style>a{color:red}</style>`, start + `p{color:red;}a{color:red;}}</style><div class="mail-body"><p>x</p>` + end},
		{"media", `<style media="screen and (max-width:9px)">p{color:red}</style><style media=" ">a{color:red}</style>x`,
			start + `@media screen and (max-width:9px){p{color:red;}}a{color:red;}}</style><div class="mail-body">x` + end},
		{"bad media", `<style media="a{}">p{color:red}</style><style media="(a">p{color:red}</style><style media="/**/">p{color:red}</style>x`, boxStart + `x` + boxEnd},
		{"media with nothing", `<style media=screen>p{}</style>x`, boxStart + `x` + boxEnd},
		{"other types", `<style type="text/less">p{color:red}</style><style type="TEXT/css">a{color:red}</style>x`, start + `a{color:red;}}</style><div class="mail-body">x` + end},
		{"what is never shown", `<template>` + p + `</template><noscript>` + p + `</noscript><svg>` + p + `</svg><!--` + p + `--><textarea>` + p + `</textarea><title>` + p + `</title>x`,
			boxStart + `x` + boxEnd},
		{"what isn't Outlook", `<!--[if mso]>` + p + `<![endif]--><!--[if !mso]><!--><style>a{color:red}</style><!--<![endif]-->x`, start + `a{color:red;}}</style><div class="mail-body">x` + end},
		{"only a sheet", p, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWalker()
			text, _, sheet := w.html(tt.page)
			got := w.safe(tt.page, text, sheet)
			harmless(t, got)
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}

	// Each part has its own.
	b := parse(t, multi("mixed", asHTML+p+"<p class=a>x", asPlain+"y", asHTML+"<p class=a>z", asHTML+"<style>a{color:red}</style>w"))
	harmless(t, b.HTML)
	want := start + P + `<div class="mail-body"><p class="m-a">x</p>` + end + `<div style="overflow:auto;white-space:pre-wrap">y</div>` +
		boxStart + `<p>z</p>` + boxEnd + start + `a{color:red;}}</style><div class="mail-body">w` + end
	if b.HTML != want {
		t.Errorf("got  %s\nwant %s", b.HTML, want)
	}
}

// Each of these tries to end the sheet, leave its @scope, load something, or reach the client.
var sheetAttacks = []string{
	`p:before{content:"</style><img src=x onerror=x()>"}`, `/*</style><img src=x onerror=x()>*/p{color:red}`,
	`p[class="</style><img src=x onerror=x()>"]{color:red}`, `.a</style><img src=x onerror=x()>{color:red}`,
	`p{font-family:"</style ><script>x()</script>"}`, `<!--</style><img src=x onerror=x()>-->p{color:red}`,
	`.a\3c/style\3e\3cimg\20src=x\20onerror=x()\3e{color:red}`, `p{font-family:"\3c/style>"}`, `<![CDATA[</style><script>x()</script>]]>p{color:red}`,
	`@media </style><script>x()</script>{p{color:red}}`, `<\/style>p{color:red}`, "p{font-family:'a\n</style><img src=x onerror=x()>'}",
	`}}} *{color:red} body{display:none}`, `@media screen{}}} *{color:red}`, `p{color:red}} } @scope{*{color:red}}`, `p{color:}}*{color:red}`,
	`p{color:red;}}@media{*{color:red}`, `@media screen){*{color:red}}`, `p){color:red}*{color:red}`, `p{(}*{color:red})}*{color:red}`, `p{"}*{color:red}`,
	`p{/*}*{color:red}`, `p{color:red;x:{}}}*{color:red}`, `p[class="}*{color:red}"]{color:red}`, `:not(}*{color:red}){color:red}`, `@scope (html){*{color:red}}`,
	`@scope to (p){*{color:red}}`, `@layer a{}}*{color:red}`, `@x{}}}*{color:red}`, `--x:{}}*{color:red}`, `p{--x:{}}}}*{color:red}`, `p{--x:);color:red}*{color:red}`,
	`@import url(//example.com);p{color:red}`, `@import "//example.com";p{color:red}`, "@IMPORT\t'//example.com';p{color:red}", `@\69mport "//example.com";p{color:red}`,
	`@font-face{font-family:a;src:url(//example.com)}p{font-family:a}`, `@namespace url(//example.com);p{color:red}`, `@media screen{@import "//example.com";p{color:red}}`,
	`p{background:url(//example.com);list-style:url(//example.com);cursor:url(//example.com),auto;content:url(//example.com)}`,
	`p{background:image-set('//example.com' 1x);background-image:-webkit-image-set(url(//example.com) 1x);border-image:url(//example.com) 1;color:red}`,
	`p{b\61 ckground:url(//example.com);background:u\72l(//example.com);background:src("//example.com");color:red}`, `p{--a:url(//example.com);background:var(--a);color:red}`,
	`p{width:expression(x());behavior:url(//example.com);-moz-binding:url(//example.com#a);filter:url(//example.com#a);color:red}`,
	`[class^="a"]{background:url(//example.com)}[href$="a"]{background:url(//example.com)}p{color:red}`, `p:after{content:attr(class)}p{color:attr(class)}`,
	`p{position:fixed;inset:0;top:0;left:0;z-index:9;color:red}`, `p{position:sticky!important;transform:scale(99);margin:-99px;margin-left:-99px;color:red}`,
	`p{box-shadow:0 0 0 999px red;outline:999px solid red;filter:blur(9px);all:unset;color:red}`, `p{width:10000px!important;height:10000px!important;float:right}`,
	`*{display:block!important;visibility:visible!important;overflow:visible!important;width:9999px!important}`, `style{display:block!important}#b,.a{display:block!important}`,
	`html,body,:root,:scope{overflow:visible!important;display:inline!important;height:9999px!important;width:9999px!important;float:left!important;color:red!important}`,
	`:root:not(p),:not(p),:not(:scope),:is(html,body) *{color:red!important}`, `:scope+*,:scope~*,html+*,html~p,:root+p,body+*{color:red!important}`,
	`.client,#client,.mail-body,.m-a,[class="client"],[class*="client"],[id="client"]{color:red!important}`, `& *,&{color:red!important}`, `:host,:host *,::slotted(*),::part(a){color:red}`,
	`*|*,|p,a|*{color:red!important}`, `p{&{color:red}& + *{color:red}}`, `p{color:red!important;}p{color:red}!important;*{color:red}`, "p\x00{color:red}*{col\x00or:red}",
	`@media screen{` + strings.Repeat(`@media (hover){`, 50) + `*{color:red}`, strings.Repeat(`:not(`, 24) + `p` + strings.Repeat(`)`, 24) + `{color:red}`,
}

func TestSheetAttacks(t *testing.T) {
	const page = `<body class="a client" id=client><p class="a client mail-body" id=b>x</p><p>y</p>`
	for _, attack := range sheetAttacks {
		for _, sheet := range []string{attack, "a{color:red}" + attack, "@media screen{" + attack, "@media screen{p{" + attack, attack + "}</style><style>a{color:red}"} {
			for _, start := range []string{"<style>", "<style media=screen>", "<svg></svg><p><style>"} {
				if out := safeHTML(t, start+sheet+"</style>"+page); strings.Contains(out, "example.com") {
					t.Errorf("an address was left in %q", out)
				}
			}
		}
		// As the media of a sheet, and as names.
		safeHTML(t, `<style media="`+html.EscapeString(attack)+`">p{color:red}</style>`+page)
		safeHTML(t, `<style>p{color:red}</style><p class="`+html.EscapeString(attack)+`" id="`+html.EscapeString(attack)+`">x`)
	}
	// None of the client's own names.
	if out := safeHTML(t, kept+page); strings.Contains(strings.ReplaceAll(out, "m-client", ""), "client") {
		t.Error(out)
	}
}

// Past a limit there is no sheet at all, and the page is as it was before sheets were kept.
func TestScopedLimits(t *testing.T) {
	const rule, page = "p{color:red}", `<p class=a>x</p>`
	const without = boxStart + `<p>x</p>` + boxEnd
	fill := func(size int) string { return rule + "/*" + strings.Repeat("x", size-len(rule)-4) + "*/" }
	for _, tt := range []struct {
		name, sheets string
		kept         bool
	}{
		{"as big as it may be", "<style>" + fill(maxSheets) + "</style>", true},
		{"bigger by one", "<style>" + fill(maxSheets+1) + "</style>", false},
		{"two that are too big", "<style>" + fill(maxSheets/2+1) + "</style><style>" + fill(maxSheets/2) + "</style>", false},
		{"as many rules as there may be", "<style>" + strings.Repeat(rule, maxRules) + "</style>", true},
		{"one rule more", "<style>" + strings.Repeat(rule, maxRules+1) + "</style>", false},
		{"as many selectors as there may be", "<style>" + strings.Repeat("p,", maxRules-1) + rule + "</style>", true},
		{"one selector more", "<style>" + strings.Repeat("p,", maxRules) + rule + "</style>", false},
		{"too much once it is written", "<style>" + strings.Repeat("body,div,html"+strings.Repeat(" div", 20)+"{color:red}", 1000) + "</style>", false},
		{"too many @media", "<style>" + strings.Repeat("@media screen{"+rule+"}", maxRules/2+1) + "</style>", false},
		{"one of two is broken", "<style>" + rule + "</style><style>@media screen{p){}}</style>", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := parse(t, asHTML+tt.sheets+page)
			harmless(t, b.HTML)
			if hasSheet := strings.Contains(b.HTML, "@scope"); hasSheet != tt.kept || b.Truncated || !tt.kept && b.HTML != without {
				t.Errorf("Truncated %v, %d bytes: %.300s", b.Truncated, len(b.HTML), b.HTML)
			}
		})
	}

	// What is left of MaxHTML counts for the page first. There are more and more bytes than the page needs.
	email := asHTML + "<style>" + rule + "</style>" + page
	full := len(parse(t, email).HTML)
	for _, tt := range []struct {
		size int
		want string
	}{{len(without) - 1, ""}, {len(without), without}, {full - 1, without}, {full, parse(t, email).HTML}} {
		w := newWalker()
		w.leftHTML = tt.size
		text, _, sheet := w.html(email[len(asHTML):])
		if got := w.safe(email[len(asHTML):], text, sheet); got != tt.want || w.truncated != (tt.want == "") || w.leftHTML != tt.size-len(got) && got != "" {
			t.Errorf("with %d: %d left, %s", tt.size, w.leftHTML, got)
		}
	}

	// What a browser has to do counts for all the sheets of an email. One that is too much is left out, and the next
	// may still stay.
	count := func(page string, left int) int {
		w := newWalker()
		w.leftCost = left
		w.show(page)
		return left - w.leftCost
	}
	cheap, dear := "<style>p{color:red}</style><p>x</p><p>y</p>", "<style>p,p{color:red}</style><p>x</p><p>y</p>"
	one, two := count(cheap, maxCost), count(dear, maxCost)
	if one <= 0 || two != 2*one || count(cheap, one) != one || count(cheap, one-1) != 0 {
		t.Errorf("the costs are %d and %d", one, two)
	}
	for _, tt := range []struct {
		left int
		want [3]bool // whether each part has its sheet
	}{{one + two + one, [3]bool{true, true, true}}, {one + two, [3]bool{true, true, false}}, {2 * one, [3]bool{true, false, true}}, {0, [3]bool{}}} {
		w := newWalker()
		w.leftCost = tt.left
		for i, page := range []string{cheap, dear, cheap} {
			out := w.show(page)
			harmless(t, out)
			if strings.Contains(out, "@scope") != tt.want[i] || w.truncated || !tt.want[i] && out != boxStart+"<p>x</p><p>y</p>"+boxEnd {
				t.Errorf("with %d, part %d: Truncated %v, %s", tt.left, i, w.truncated, out)
			}
		}
	}

	// A page that isn't cleaned in time has no sheet, and doesn't lose more.
	names := `<style>` + rule + `</style>` + strings.Repeat(fmt.Sprintf("<p class=%s>x</p>", strings.Repeat("a", 90)), 100)
	w := newWalker()
	w.leftHTML = 5000
	if out := w.show(names); w.truncated || strings.Contains(out, "class") || !strings.Contains(out, "<p>x</p>") {
		t.Errorf("Truncated %v, %.200s", w.truncated, out)
	}
}

// Pages that would keep Chromium busy must lose their sheet, and big ones that are like real email must not.
func TestSheetCost(t *testing.T) {
	rows := strings.Repeat("<tr><td><a>x</a></td></tr>", 500)
	table := strings.Repeat("<table><tr><td>", 4) + "<table>" + rows + "</table>" + strings.Repeat("</td></tr></table>", 4)
	flat, deep := strings.Repeat("<p>x</p>", 20_000), strings.Repeat(strings.Repeat("<div>", 300)+strings.Repeat("</div>", 300), 20)+"x"
	for _, tt := range []struct {
		name, selector string
		rules          int
		page           string
		kept           bool
	}{
		{"a big newsletter", ".a td a:hover", 200, table, true},
		{"a very long page", "td.a", 100, flat, true},
		{"rules and elements", "p", 5000, flat, false},
		{"beside", "a~p", 100, flat, false},
		{"beside, with few rules", "a~p", 2, flat, false},
		{"deep", "a>div div>div", 1000, deep, false},
		{"long selectors", "p" + strings.Repeat(":not(b)", 9), 5000, flat[:len(flat)/8], false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := newWalker().show("<style>" + strings.Repeat(tt.selector+"{color:red}", tt.rules) + "</style>" + tt.page)
			if strings.Contains(out, "@scope") != tt.kept || out == "" {
				t.Errorf("%d bytes, %.200q", len(out), out)
			}
		})
	}
}
