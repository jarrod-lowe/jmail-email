package body

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// seen is the text of a page on one line.
func seen(t testing.TB, page string) string {
	t.Helper()
	return strings.Join(strings.Fields(parse(t, asHTML+page).Text), " ")
}

// Most of these cases are from the summary spike in jmail-core.
func TestHidden(t *testing.T) {
	for _, style := range []string{
		"display:none",
		"DISPLAY : None !important",
		"display:none;display:none",
		"/* x */display:/* y */none",
		`\64isplay:none`,
		`display:n\6f ne`,
		"visibility:hidden",
		"visibility:collapse",
		"opacity:0",
		"opacity:0.01",
		"opacity:0%",
		"font-size:0",
		"font-size:1px",
		"font-size:.5pt",
		"font-size:0.05em",
		"font-size:1%",
		"font:0/0 a",
		"font:0/0 'a b'",
		"font:0/0 medium",
		"font:0 var(--family)",
		"font:medium Arial;font-size:0",
		"font-size:0;font:nonsense",
		"max-height:0;overflow:hidden",
		"height:0px;overflow:hidden",
		"width:0;overflow:hidden",
		"max-width:1px;overflow-x:hidden",
		"max-height:0;overflow:clip",
		"position:absolute;left:-9999px",
		"position:fixed;top:-100em",
		"position:absolute;left:-1000%",
		"position:relative;right:9999px",
		"text-indent:-9999px",
		"text-indent:-999em",
		"mso-hide:all;display:none",
		"color:#ffffff;background:#ffffff",
		"color:white",
		"color:#fefefe",
		"font-size:1px;color:#fefefe",
		"color:rgb(250, 250, 250)",
		"color:rgb(100% 100% 100%)",
		"color:hsl(0, 0%, 100%)",
		"color:transparent",
		"color:rgba(0,0,0,0)",
		"color:#00000000",
		"background-color:black",
		"color:#eee;background:#eee",
		"color:white;background-color:white;background-image:none",
		"color:white;background-image:url(sky.png);background:white",
		"color:white;background-color:black;background:none",
	} {
		t.Run(style, func(t *testing.T) {
			attr := strings.ReplaceAll(style, `"`, "'")
			for _, page := range []string{
				`<p>Hi</p><div style="` + attr + `">BAD</div><p>Bye</p>`,
				`<p>Hi</p><div style="` + attr + `"><span><i>BAD</i></span> BAD</div><p>Bye</p>`,
				`<style>p{margin:0} b, .x {` + style + `}</style><p>Hi</p><div class='y X x'>BAD</div><p>Bye</p>`,
				`<style>#x{` + style + `}</style><p>Hi</p><div id=x>BAD</div><p>Bye</p>`,
				`<style>div{` + style + `}</style><p>Hi</p><div>BAD</div><p>Bye</p>`,
				`<style>DIV.x{` + style + `}</style><p>Hi</p><div class=x>BAD</div><p>Bye</p>`,
				`<style>div *{` + style + `}</style><p>Hi</p><div><p>BAD</p></div><p>Bye</p>`,
			} {
				if got := seen(t, page); got != "Hi Bye" {
					t.Errorf("%s\ngives %q", page, got)
				}
			}
		})
	}
}

func TestSeen(t *testing.T) {
	for _, style := range []string{
		"display:block",
		"color:#ffffff;background:#000000",
		"color:white;background-color:navy",
		"color:#ccc",
		"color:white;background:url(sky.png)",
		"color:white;background:url('sky.png')",
		"color:white;background:linear-gradient(red, blue)",
		"color:white;background:var(--brand)",
		"color:white;background:somecolour",
		"color:white;background:rgb(0 0 0) no-repeat",
		"color:white;background:no-repeat #000 0/0",
		"color:white;background-color:black;background-image:none",
		"color:white;background-image:none;background-color:black",
		"color:white;background:black;background-image:none",
		"color:white;background-image:url(sky.png);background-color:white",
		"color:white;background:url(sky.png);background-color:white",
		"opacity:0.6",
		"font-size:11px",
		"font:bold 14px/1.4 Arial",
		"font:700 14px Arial",
		"font-size:0;font:medium sans-serif",
		"font-size:0;font:bold x-large/1.2 Arial",
		"font-size:0;font:calc(1em + 2px) Arial",
		"font-size:0;font:italic var(--size) Arial",
		"font-size:0;font:menu",
		"font-size:0;font:1cm Arial",
		"font-size:0;font:inherit",
		"font-size:0.8em",
		"font-size:small",
		"max-height:0",
		"overflow:hidden",
		"overflow:hidden;height:40px",
		"width:0;height:0",
		"width:100%;overflow:hidden",
		"position:absolute;left:0",
		"left:-9999px",
		"text-indent:2em",
		"text-indent:-20px",
		"mso-line-height-rule:exactly",
		"mso-hide:all", // only Outlook hides it
		"visibility:visible",
		"",
		";;:::;",
		"color",
	} {
		for _, page := range []string{
			`<p>Hi</p><div style="` + style + `">GOOD</div>`,
			`<style>.x{` + style + `}</style><p>Hi</p><div class=x>GOOD</div>`,
		} {
			if got := seen(t, page); got != "Hi GOOD" {
				t.Errorf("%s\ngives %q", page, got)
			}
		}
	}
}

// Each page has GOOD if that can be seen, and never BAD.
func TestHidingPages(t *testing.T) {
	for _, page := range []string{
		"<div hidden>BAD</div>",
		`<div hidden="until-found">BAD</div>`,
		"<!-- BAD -->",
		"<!--[if mso]><p>BAD</p><![endif]-->",
		"<template><p>BAD</p></template>",
		"<noscript>BAD</noscript>",
		"<script>BAD</script>",
		"<style>BAD</style>",
		"<title>BAD</title>",
		`<div style="display:none"><p style="display:block;visibility:visible">BAD</p></div>`,
		`<div style="opacity:0"><p style="opacity:1">BAD</p></div>`,
		`<font color="#ffffff">BAD</font>`,
		`<font color="ffffff">BAD</font>`,
		`<table bgcolor="#222222"><tr><td><font color=#222>BAD</font></td></tr></table>`,
		`<table bgcolor="#222222"><tr><td><p style="color:#252525">BAD</p></td></tr></table>`,
		`<table bgcolor='#101830'><tr><td><font color='#ffffff'>GOOD</font><tr><td><font color='#121a33'>BAD</font></table>`,
		`<div style="background:#000"><p>BAD</p></div>`,
		"<style>.a .b{display:none}</style><div class=a><i><p class=b>BAD</p></i></div>",
		"<style>.foot .fine { display: none }</style><div class='foot'><p>GOOD</p><p class='fine'>BAD</p></div>",
		`<style media="screen">.b{display:none}</style><p class=b>BAD</p>`,
		"<style>@media screen { .aside { display: none } }</style><p class='aside'>BAD</p><p>GOOD",
		"<p class=b>BAD</p><style><!-- .b{display:none} --></style>",
		`<style>.b{display:none!important}</style><p class=b style="display:block">BAD</p>`,
		"<style>#b{display:none} .b{display:block}</style><p id=b class=b>BAD</p>",
		"<style>.b{display:none} .b{color:red}</style><p class=b>BAD</p>",
		"<style>div > .b{display:none}</style><div><p class=b>BAD</p></div><p class=b>GOOD",
		`<div style="display:none">BAD`,
		`<div style="display:none"/>BAD</div>`,
		"<style>.x{display:none}</style><p class=x pr-el-id=0>BAD</p><b>GOOD</b>",
		"<section hidden><p>BAD</p></section><p>GOOD",

		// InnerText reads these out.
		"<mjx-container><b data-latex=BAD>GOOD</b></mjx-container>",
		"<math><mi>GOOD</mi><semantics><annotation encoding=application/x-tex>BAD</annotation></semantics></math>",

		// Only a box clips or indents, and a cell grows to fit what is in it.
		`<span style="height:0;overflow:hidden">GOOD</span>`,
		`<span style="display:inline;max-height:0;overflow:hidden">GOOD</span>`,
		`<div style="display:inline;width:0;overflow:hidden">GOOD</div>`,
		`<table><tr style="height:0;overflow:hidden"><td style="height:0;overflow:hidden">GOOD</table>`,
		`<span style="text-indent:-9999px">GOOD</span>`,
		`<span style="text-indent:-9999px">GOOD<div>BAD</div></span>`,
		`<table><td style="text-indent:-9999px">BAD<b>BAD</b></table>`,
		`<div style="text-indent:-9999px">BAD<br>GOOD</div>`,
		`<div style="text-indent:-9999px"><b>BAD<br>GOOD</b> GOOD</div>`,
		`<div style="text-indent:-9999px"><p>BAD</p>GOOD<p>BAD</p></div>`,
		`<div style="text-indent:-9999px">BAD<br hidden>BAD<b style="float:left">BAD</b>BAD<b style="display:inline-block">BAD</b>BAD</div>`,
		`<p style="visibility:var(--v,visible)">GOOD</p>`,
		`<p style="visibility:hidden"><b style="visibility:nonsense">BAD</b></p>`,
		`<span style="display:inline-block;height:0;overflow:hidden">BAD</span>`,
		`<span style="display:block;text-indent:-9999px">BAD</span>`,
		`<span style="position:absolute;height:0;overflow:hidden">BAD</span>`,
		`<span style="float:left;height:0;overflow:hidden">BAD</span>`,
		`<td style="display:block;height:0;overflow:hidden">GOOD`, // the tag is dropped outside a table
		`<table><td style="display:block;height:0;overflow:hidden">BAD</table>`,

		`<div style="height:0;min-height:20px;overflow:hidden">GOOD</div>`,
		`<div style="max-width:0;min-width:2em;overflow:hidden">GOOD</div>`,
		`<div style="height:0;min-height:0;overflow:hidden">BAD</div>`,
		`<div style="height:0;min-width:20px;overflow:hidden">BAD</div>`,

		`<div style="height:0;padding:20px;overflow:hidden">GOOD</div>`,
		`<div style="height:0;padding:0 20px;overflow:hidden">BAD</div>`,
		`<div style="width:0;padding:0 20px;overflow:hidden">GOOD</div>`,
		`<div style="width:0;padding:0 0 0 2em;overflow:hidden">GOOD</div>`,
		`<div style="height:0;padding:0;padding-bottom:9px;overflow:hidden">GOOD</div>`,
		`<div style="height:0;padding:9px;padding:0px 0px;overflow:hidden">BAD</div>`,
		`<style>.x{padding:9px 0}</style><div class=x style="height:0;overflow:hidden">GOOD</div>`,
		`<body style="height:0;overflow:hidden">GOOD`,

		`<div style="width:0;overflow-y:clip">GOOD</div>`,
		`<div style="height:0;overflow-y:clip">BAD</div>`,
		`<div style="width:0;overflow-y:hidden">BAD</div>`, // the other side scrolls then
		`<div style="width:0;overflow:visible hidden">BAD</div>`,
		`<div style="width:0;overflow:visible clip">GOOD</div>`,
		`<div style="width:0;overflow:hidden;overflow:visible">GOOD</div>`,

		// Selectors with no tag, class or ID, and one that can't be read.
		`<style>.sm\:x{color:red}.sm\:x{background:black}</style><p class="sm:x" style="color:white">GOOD</p>`,
		`<style>:root{background:#222}</style><p style="color:white">GOOD<b style="color:#222">BAD</b></p>`,
		`<style>html:root{background:black}</style><p style="color:white">GOOD</p>`,
		`<style>.y:root{background:black}</style><p style="color:white">BAD</p>`,
		`<style>:first-child{background:black}</style><p style="color:white">GOOD</p>`,
		`<style>.a + .b{background:black}</style><p class=a><p class=b style="color:white">GOOD</p>`,
		`<style>div > .a~.b{background:black}</style><div><p class=a><p class=b style="color:white">GOOD</p></div><p class=b style="color:white">BAD`,
		`<style>div .a + .c > .b{background:black}</style><div><p class=a><div class=c><p class=b style="color:white">GOOD</p></div></div>`,
		`<style>[x]{background:black}</style><p x style="color:white">GOOD</p>`,
		`<style>.sm\:x{background:black}</style><p class="sm:x" style="color:white">GOOD</p>`,
		`<style>.sm\:x{display:none}</style><p class="sm:x">GOOD</p><p style="color:white">BAD</p>`,
		`<style>` + strings.Repeat("i ", maxTokens) + `{background:black}</style><p style="color:white">GOOD</p>`,

		// Some elements have a size or colours of their own.
		`<div style="font-size:0"><font size=3>GOOD</font><font size=+1>GOOD</font><font size=x>BAD</font><font size=3 style="font-size:0">BAD</font></div>`,
		`<div style="color:white"><mark>GOOD</mark><button>GOOD</button><mark style="background:none;color:white">BAD</mark></div>`,

		// What is hidden stays so if a rule that may not apply would show it, as nobody may ever see it.
		"<style>.x{display:none} @media (max-width:1px){.x{display:block}}</style><p class=x>BAD</p>",

		// A style element that may not apply is like an @media that may not.
		`<style media="screen and (min-width:1px)">p{background:black}</style><p style="color:white">GOOD</p>`,
		`<style media="(max-width:600px)">.x{display:none}</style><p class=x>GOOD</p>`,
		`<style media="(max-width:600px)">@media screen{.x{display:none}}</style><p class=x>GOOD</p>`,
		`<style media="print">p{background:black}</style><p style="color:white">BAD</p>`,

		// A container with no size, and text that has one: common in newsletters.
		`<div style="font-size:0"><p style="font-size:14px">GOOD</p></div>`,
		`<div style="visibility:hidden"><p style="visibility:visible">GOOD</p></div>`,
		`<div style="text-indent:-9999px"><p style="text-indent:0">GOOD</p></div>`,
		`<table bgcolor="#000"><tr><td><font color="white">GOOD</font></td></tr></table>`,
		`<body style="background:#111;color:#eee"><p>GOOD</p></body>`,
		`<body bgcolor=#111111 text=#eeeeee><p>GOOD</p></body>`,
		"<style>td{background:#003366} .w{color:#fff}</style><table><td><p class=w>GOOD</p></table>",
		"<style>.h td{background:#036} .w{color:#fff}</style><div class=h><table><td><p class=w>GOOD</p></table>",
		"<style>.h > * > * > * > td{background:#036} .w{color:#fff}</style><div class=h><table><td><p class=w>GOOD</p></table>",
		"<style>td:first-child{background:#036} .w{color:#fff}</style><table><td><p class=w>GOOD</p></table>",
		"<style>td[class]{background:#036} .w{color:#fff}</style><table><td class=x><p class=w>GOOD</p></table>",
		"<style>@media (min-width:1px){td{background:#036}} .w{color:#fff}</style><table><td class=x><p class=w>GOOD</p></table>",
		`<table background="sky.png"><td><font color=white>GOOD</font></td></table>`,
		"<style>@media (max-width:600px){.x{display:none}}</style><p class=x>GOOD</p>",
		"<style>@media print{.x{display:none} .y{color:red}} .z{color:red}</style><p class=x>GOOD</p>",
		"<style>@media print{@media screen{.x{display:none}}}</style><p class=x>GOOD</p>",
		"<style>@font-face{display:none} @keyframes x{from{opacity:0}}</style><p class=x>GOOD</p>",
		`<style media="print">.x{display:none}</style><p class=x>GOOD</p>`,
		"<style>.x:hover{display:none}</style><p class=x>GOOD</p>",
		"<style>.x:not(.y, .z){display:none}</style><p class=x>GOOD</p>",
		"<style>.x{display:none} .x{display:block}</style><p class=x>GOOD</p>",
		`<style>.x{display:none}</style><p class=x style="display:block">GOOD</p>`,
		"<style>.xy{display:none}</style><p class=x>GOOD</p>",
		"<template><style>p{display:none}</style></template><p>GOOD</p>",
		// A closing tag left out, as HTML allows: the hidden one ends at the next.
		`<p style="display:none">BAD<p>GOOD`,
		`<p style="display:none">BAD<div>GOOD</div>`,
		`<ul><li style="display:none">BAD<li>GOOD</ul>`,
		`<table><tr><td style="display:none">BAD<td>GOOD</table>`,
		`<table><tr style="display:none"><td>BAD<tr><td>GOOD</table>`,
		`<img style="display:none">GOOD`,
		"<br hidden/>GOOD",
		"<style>{{{ @@ ;} } .x{</style>GOOD",
		"<!-->GOOD<!-- -->",
		`<font color=white><a href="https://x.example">GOOD</a></font>`,

		// The case of a class or ID matters, but not of a tag.
		"<!doctype html><style>.hidden{display:none}</style><p class=Hidden>GOOD</p>",
		"<!doctype html><style>#note{display:none}</style><p id=Note>GOOD</p>",
		"<!doctype html><style>P.Hidden{display:none}</style><p class=Hidden>BAD</p>",

		`<div style="color:transparent"><p style="background:black">BAD</p></div>`,
		`<div style="color:#00000000"><p style="background:url(sky.png)">BAD</p></div>`,
		`<p style="color:transparent;-webkit-background-clip:text;background-image:linear-gradient(red,blue)">GOOD <b>GOOD</b></p>`,
		`<p style="color:transparent;-webkit-background-clip:text;background-image:none">BAD</p>`,
		`<div style="color:rgba(255,255,255,.5)">BAD<p style="background:black">GOOD</p></div>`,

		`<div style="font-size:0"><p style="font-size:inherit">BAD</p></div>`,
		`<div style="color:white"><p style="color:unset">BAD</p></div>`,
		`<div style="visibility:hidden"><p style="visibility:revert">BAD</p></div>`,
		`<p style="font-size:inherit;color:inherit;visibility:inherit">GOOD</p>`,
		`<div style="font-size:0">BAD<p style="font-size:initial">GOOD</p></div>`,
		`<div style="color:white">BAD<p style="color:initial">GOOD</p></div>`,
		`<div style="visibility:hidden">BAD<p style="visibility:initial">GOOD</p></div>`,
	} {
		got := seen(t, "<p>Hi</p>"+page)
		if strings.Contains(got, "BAD") || !strings.HasPrefix(got, "Hi") || strings.Contains(got, "GOOD") != strings.Contains(page, "GOOD") {
			t.Errorf("%s\ngives %q", page, got)
		}
	}
}

// The words round hidden text stay as they are.
func TestHiddenKeepsWordsApart(t *testing.T) {
	for page, want := range map[string]string{
		`un<b style="display:none">x y</b>believable`:                                                      "unbelievable",
		`<div style="font-size:0"><b style="font-size:9px">One</b> <b style="font-size:9px">two</b></div>`: "One two",
	} {
		if got := seen(t, page); got != want {
			t.Errorf("%s\ngives %q", page, got)
		}
	}
}

// Past a limit, the style sheets do nothing, and what an element says of itself still counts.
func TestSheetLimits(t *testing.T) {
	rules := func(n int) string {
		return "<style>.x{display:none}" + strings.Repeat(".y{display:none}", n-1) + "</style>"
	}
	page := `<p class=x>1</p><p style="display:none">2</p><font color=white>3</font>`
	if got := seen(t, rules(maxRules)+page); got != "" {
		t.Errorf("at the limit, got %q", got)
	}
	if got := seen(t, rules(maxRules+1)+page); got != "1 3" {
		t.Errorf("past the limit, got %q", got)
	}
	if got := seen(t, "<style>/*"+strings.Repeat("x", maxSheets)+"*/.x{display:none}</style>"+page); got != "1 3" {
		t.Errorf("with a long sheet, got %q", got)
	}
}

// What go-premailer does can't be stopped, so the limits must keep it short.
func TestHostileSheets(t *testing.T) {
	const size = 1 << 17 // CI's race detector makes it many times slower
	fill := func(s string, n int) string { return strings.Repeat(s, n/len(s)) }
	var many strings.Builder
	for i := range maxRules {
		fmt.Fprintf(&many, "i.a%d{color:red}", i)
	}
	deep := strings.Repeat("<div class=a>", 450)
	for name, page := range map[string]string{
		"many rules":         "<style>" + many.String() + "</style>" + fill("<i>x</i>", size/2),
		"many elements":      "<style>i{color:red}</style>" + fill("<i>x</i>", size),
		"near the matches":   "<style>" + strings.Repeat("i{color:red;opacity:1;font-size:9px}", 10) + "</style>" + strings.Repeat("<i>x</i>", maxMatches/10),
		"near the work":      "<style>" + strings.Repeat("u.b{color:red}", 950) + "</style>" + strings.Repeat("<i>x</i>", 10_000),
		"near it, deep":      "<style>" + strings.Repeat("s .a u i{color:red}", 100) + "</style>" + "<s>" + strings.Repeat("<div class=a>", 400) + strings.Repeat("<i>x</i>", 400),
		"each matched once":  "<style>i{color:red;opacity:1;font-size:9px}</style>" + strings.Repeat("<i>x</i>", maxMatches),
		"deep":               "<style>" + strings.Repeat("b .a .a .a .a .a i{color:red}", 100) + "</style>" + deep + fill("<i>x</i>", size/2),
		"deep, two":          "<style>b .a i{color:red}</style>" + deep + strings.Repeat("<i>x</i>", 200),
		"long classes":       "<style>" + strings.Repeat(".b{color:red}", 1000) + "</style>" + fill("<i class='"+fill("a ", maxNames)+"'>x</i>", size),
		"long style":         "<style>i{" + fill("color:red;", size/3) + "}</style>" + fill("<i>x</i>", size/3),
		"long selector":      "<style>" + fill("i,", size/3) + "i{color:red}</style>" + fill("<i>x</i>", size/3),
		"compound at limit":  "<style>" + strings.Repeat(strings.Repeat(".a", maxTokens/2)+"{color:red}", 100) + "</style>" + fill("<i class=a>x</i>", 20000),
		"long compound":      "<style>" + fill(".a", size/3) + "{color:red}</style>" + fill("<i class=a>x</i>", size/3),
		"own styles":         fill("<i style='color:red;font-size:9px'>x</i>", size),
		"one long own style": "<i style='" + fill("color:red;", size) + "'>x</i>",
		"escapes":            "<style>" + fill(`\`, maxSheets-100) + "</style>x",
		"open brackets":      "<style>" + fill(`(`, maxSheets-100) + "</style>x",
		"open braces":        "<style>" + fill(`@media{`, maxSheets-100) + "</style>x",
		"functions":          "<style>i{color:" + fill(`rgb(from `, maxSheets-100) + "}</style><i>x",
	} {
		t.Run(name, func(t *testing.T) {
			before, start := allocated(), time.Now()
			b := parse(t, asHTML+page)
			used, took := allocated()-before, time.Since(start)
			t.Logf("%d MB in %v, truncated %v", used>>20, took, b.Truncated)
			if took > MaxTime {
				t.Errorf("took %v", took)
			}
		})
	}
}
