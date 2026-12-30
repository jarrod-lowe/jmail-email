package body

import (
	"strings"
	"testing"
	"time"
)

// Every email here is made up. Its short text has all words that begin with KEEP, and none that begin with LOSE.
func checkShort(t *testing.T, email string) {
	t.Helper()
	b := parse(t, email)
	if strings.Contains(b.Short, "LOSE") || strings.Count(b.Short, "KEEP") != strings.Count(b.Text, "KEEP") ||
		strings.Count(b.Text, "KEEP") == 0 || strings.ContainsAny(b.Text+b.Short, quoteMark+forwardMark) {
		t.Errorf("from\n%s\ngot\n%s", b.Text, b.Short)
	}
	if strings.Contains(email, "LOSE") != strings.Contains(b.Text, "LOSE") {
		t.Errorf("the full text isn't whole:\n%s", b.Text)
	}
}

const (
	subjectRe  = "Subject: Re: lunch\nIn-Reply-To: <a@example.com>\n"
	subjectFwd = "Subject: Fwd: lunch\nIn-Reply-To: <a@example.com>\n"
	outlook    = "From: Dana Pryce <dana@example.com>\nSent: Monday, 3 March 2025 10:12 AM\nTo: Sam <sam@example.com>\nSubject: lunch\n\n"
)

func TestShortPlain(t *testing.T) {
	for name, email := range map[string]string{
		"nothing to take out":       "\nKEEP1\n\nKEEP2\n",
		"Gmail":                     "\nKEEP.\n\nOn Mon, 3 Mar 2025 at 10:12, LOSE <dana@example.com> wrote:\n\n> LOSE\n> LOSE\n>\n> LOSE\n",
		"Gmail, wrapped":            "\nKEEP1\nKEEP2\n\nOn Mon, 3 Mar 2025 at 10:12, LOSE\n<dana.pryce@example.com>\nwrote:\n\n> LOSE",
		"Gmail, wrapped later":      "\nKEEP1\n\nOn Mon, 3 Mar 2025 at 10:12, LOSE <dana.pryce@example.com>\nwrote:\n\n> LOSE",
		"Thunderbird":               "\nKEEP\n\nOn 3/03/2025 10:12 am, LOSE wrote:\n> LOSE\n>> LOSE",
		"right above":               "\nKEEP\nOn 3/03/2025 10:12 am, LOSE wrote:\n> LOSE",
		"French":                    "\nOui KEEP.\n\nLe lun. 3 mars 2025 à 10:12, LOSE <d@example.com> a écrit :\n\n> LOSE",
		"German":                    "\nJa KEEP.\n\nAm Mo., 3. März 2025 um 10:12 Uhr schrieb LOSE <d@example.com>:\n\n> LOSE",
		"Japanese":                  "\nKEEP\n\n2025年3月3日(月) 10:12 LOSE <d@example.com>：\n\n> LOSE",
		"a quote with no name":      "\nKEEP1\n\n> LOSE\n\nKEEP2",
		"above is an answer":        "\nKEEP1, as I said:\n\n> LOSE\n\nKEEP2",
		"an answer with a time":     "\nKEEP1 at 10:30, and you asked:\n\n> LOSE",
		"an answer with an address": "\nKEEP1 is at sam@example.com, and you asked:\n\n> LOSE",
		"no date":                   "\nKEEP\n\nLOSE <d@example.com> writes:\n\n> LOSE",
		"answers between":           "\nKEEP1\n\nOn Mon, 3 Mar 2025 at 10:12, LOSE <d@example.com> wrote:\n> LOSE\n\nKEEP2.\n\n> LOSE\n\nKEEP3.",
		"answer below":              "\nOn Mon, 3 Mar 2025 at 10:12, LOSE <d@example.com> wrote:\n> LOSE\n\nKEEP.",

		"Outlook":                     subjectRe + "\nKEEP\n\n" + outlook + "LOSE",
		"Outlook, by its header only": "References: <a@example.com>\n\nKEEP\n\n" + outlook + "LOSE",
		"Outlook, by its subject":     "Subject: RE: lunch\n\nKEEP\n\n" + outlook + "LOSE",
		"Outlook, with a line":        subjectRe + "\nKEEP\n\n________________________________\n" + outlook + "LOSE",
		"Outlook, many people":        subjectRe + "\nKEEP\n\n" + strings.Replace(outlook, "Subject", "LOSE <a@example.com>;\nLOSE <b@example.com>\nCc: x\nSubject", 1) + "LOSE",
		"Outlook, blank lines":        subjectRe + "\nKEEP\n\n" + strings.ReplaceAll(outlook, "\n", "\n\n") + "LOSE",
		"Outlook, starred":            subjectRe + "\nKEEP\n\n*From:* LOSE\n*Sent:* 3 March 2025\n*To:* b\n*Subject:* c\n\nLOSE",
		"original message":            subjectRe + "\nKEEP\n\n-----Original Message-----\n" + outlook + "LOSE",
		"original message, Samsung":   subjectRe + "\nKEEP\n\n-------- Original message --------\nFrom: LOSE\nDate: 3/03/25 10:12 (GMT+12:00)\nTo: b\nSubject: c\n\nLOSE",

		"signature":              "\nKEEP\n\n-- \nLOSE\nLOSE\n\nLOSE",
		"signature, no space":    "\nKEEP\n\n--\nLOSE",
		"signature above":        "\nKEEP1\n\n-- \nLOSE\n\nOn 3/03/2025 10:12 am, LOSE wrote:\n> LOSE\n\nKEEP2",
		"only a name":            "\nKEEP1\n\nThanks,\nKEEP2\n021 555 0101",
		"iPhone":                 "\nKEEP\n\nSent from my iPhone\n\n> On 3 Mar 2025, at 10:12, LOSE <d@example.com> wrote:\n> \n> LOSE",
		"from my, in a sentence": "\nSent from my iPhone last night. KEEP1\nSent from my office KEEP2",

		"forward, Gmail": "Subject: Fwd: invoice\n\nKEEP1\n\n---------- Forwarded message ---------\nFrom: KEEP2 <d@example.com>\nDate: Mon, 3 Mar 2025 at 10:12\nSubject: invoice\nTo: <sam@example.com>\n\n" +
			"KEEP3\n-- \nKEEP4\n\nOn 3/03/2025 10:12 am, KEEP5 wrote:\n> KEEP6",
		"forward, by its line only":  "\nKEEP1\n-- \nLOSE\n\n-------- Weitergeleitete Nachricht --------\nKEEP2\n\n> KEEP3",
		"forward, Outlook":           "Subject: FW: lunch\nIn-Reply-To: <a@example.com>\n\nKEEP1\n\n-- \nLOSE\n\n" + outlook + "KEEP2\n--\nKEEP3",
		"forward, Outlook in German": "Subject: WG: lunch\n\nKEEP1\n\n-----Original Message-----\n" + outlook + "KEEP2",
		"forward, Apple":             subjectFwd + "\nKEEP1\n\nBegin forwarded message:\n\n> From: KEEP2\n> \n> KEEP3",
		"forward, quoted":            subjectFwd + "\nKEEP1\n\n> KEEP2\n> KEEP3\n\nKEEP4",
		"a reply to a forward":       "Subject: Re: Fwd: lunch\n\nKEEP1\n\nOn 3/03/2025 10:12 am, LOSE wrote:\n> ---------- Forwarded message ---------\n> LOSE",

		"newsletter":          "\nKEEP1\n\n-----\n\nKEEP2\n\n--------\n\nKEEP3\n\n_____\n\nKEEP4\n\n***\n\n- KEEP5\n\n__init__ KEEP6",
		"booking":             "Subject: Your trip\n\nKEEP1\n\nFrom: Auckland KEEP2\nTo: Wellington KEEP3\nDate: 3 March 2025\n\nDeparts 9:10 KEEP4",
		"booking, in a reply": subjectRe + "\nKEEP1\n\nFrom: Auckland KEEP2\nTo: Wellington KEEP3\nDate: 3 March 2025\n\nDeparts 9:10 KEEP4\n\nSubject: KEEP5",
		"contact form":        "Subject: New message\n\nKEEP1\n\nFrom: KEEP2\nDate: 3 March 2025\nSubject: KEEP3\n\nKEEP4",
		"wrote, in a story":   "\nOn 3/03/2025 10:12 Sam wrote: KEEP1\n\nKEEP2",
	} {
		t.Run(name, func(t *testing.T) { checkShort(t, email) })
	}
}

func TestShortHTML(t *testing.T) {
	const (
		attr      = `<div dir="ltr" class="gmail_attr">On Mon, 3 Mar 2025 at 10:12, LOSE &lt;<a href="mailto:d@example.com">d@example.com</a>&gt; wrote:<br></div>`
		gmail     = `<blockquote class="gmail_quote" style="margin:0px 0px 0px 0.8ex;border-left:1px solid rgb(204,204,204);padding-left:1ex">`
		divRply   = `<div id="appendonsend"></div><hr style="display:inline-block;width:98%"><div id="divRplyFwdMsg" dir="ltr"><font><b>Von:</b> LOSE<br><b>Gesendet:</b> Montag, 3. März 2025<br><b>An:</b> b<br><b>Betreff:</b> c</font><div>&nbsp;</div></div>`
		wordBlock = `<div><div style="border:none;border-top:solid #E1E1E1 1.0pt;padding:3.0pt 0cm 0cm 0cm"><p class=MsoNormal><b><span>De&nbsp;:</span></b><span> LOSE<br><b>Envoyé&nbsp;:</b> lundi 3 mars 2025<br><b>À&nbsp;:</b> b<br><b>Objet&nbsp;:</b> c</span></p></div></div>`
	)
	keep := func(s string) string { return strings.ReplaceAll(s, "LOSE", "KEEP") }
	for name, email := range map[string]string{
		"nothing to take out": asHTML + "<p>KEEP1<blockquote>KEEP2</blockquote><p>KEEP3",
		"Gmail":               asHTML + `<div dir=ltr>KEEP</div><br><div class="gmail_quote gmail_quote_container">` + attr + gmail + `LOSE<br>` + gmail + `LOSE</blockquote></blockquote></div>`,
		"Gmail, French":       asHTML + `<div dir=ltr>KEEP</div><br><div class="gmail_quote">` + strings.NewReplacer("On", "Le", "wrote:", "a écrit&nbsp;:").Replace(attr) + gmail + `LOSE</blockquote></div>`,
		"Gmail, older":        asHTML + `KEEP<br><br><div class="gmail_quote">On Mon, 3 Mar 2025 at 10:12, LOSE wrote:<br>` + gmail + `LOSE</blockquote></div>`,
		"Gmail, answers between": asHTML + `<div dir=ltr>KEEP1</div><br><div class="gmail_quote">` + attr + gmail + `LOSE</blockquote><div>KEEP2</div>` +
			gmail + `LOSE</blockquote><div>KEEP3</div></div>`,
		"Gmail, signature": asHTML + `<div dir=ltr>KEEP<br clear=all><div><br></div><span class="gmail_signature_prefix">-- </span><br><div dir=ltr class="gmail_signature"><div>LOSE<br>LOSE</div></div></div><br><div class="gmail_quote">` +
			attr + gmail + `LOSE</blockquote></div>`,
		"Gmail, forward": subjectFwd + asHTML + `<div dir=ltr>KEEP1<br><div class=gmail_signature>LOSE</div><br><div class="gmail_quote"><div class="gmail_attr">---------- Forwarded message ---------<br>From: <strong>KEEP2</strong><br></div><br>KEEP3<div class=gmail_signature>KEEP4</div>` +
			keep(attr+gmail+`LOSE</blockquote>`) + `</div></div>`,
		"Gmail, a forward by its line": asHTML + `KEEP1<div class="gmail_quote"><div class="gmail_attr">---------- Message transféré ---------<br></div>KEEP2` + keep(gmail+`LOSE</blockquote>`) + `</div>`,

		"Apple":                    asHTML + `<body>KEEP1<br><div><br><blockquote type="cite"><div>On 3 Mar 2025, at 10:12, LOSE wrote:</div><br><div>LOSE</div></blockquote></div><br></body>`,
		"Apple, answers":           asHTML + `<blockquote type="cite"><div>LOSE</div></blockquote><div>KEEP1</div><blockquote type="cite">LOSE</blockquote><div>KEEP2`,
		"iPhone":                   asHTML + `<div dir="ltr">KEEP</div><div dir="ltr"><br></div><div dir="ltr">Sent from my iPhone</div><div dir="ltr"><br><blockquote type="cite">On 3 Mar 2025, at 10:12, LOSE wrote:<br><br></blockquote></div><blockquote type="cite"><div dir="ltr">LOSE</div></blockquote>`,
		"Apple, forward":           asHTML + `KEEP1<br><blockquote type="cite"><div>Begin forwarded message:</div><br><div><b>From: </b>KEEP2</div><blockquote type=cite>KEEP3</blockquote></blockquote>`,
		"Apple, forward in German": subjectFwd + asHTML + `KEEP1<br><blockquote type="cite"><div>Anfang der weitergeleiteten Nachricht:</div><br><div>KEEP2<br>--<br>KEEP3</div></blockquote>`,

		"Thunderbird":          asHTML + `<p>KEEP</p><div class="moz-cite-prefix">On 3/03/2025 10:12 am, LOSE wrote:<br></div><blockquote type="cite" cite="mid:a@example.com"><p>LOSE</p></blockquote><pre class="moz-signature" cols="72">-- <br>LOSE</pre>`,
		"Thunderbird, forward": asHTML + `<p>KEEP1</p><div class="moz-forward-container"><br>-------- Weitergeleitete Nachricht --------<table><tr><th>Von:<td>KEEP2</table>KEEP3<blockquote type=cite>KEEP4</blockquote><pre class="moz-signature">KEEP5</pre></div>`,

		"Yahoo":          asHTML + `<div>KEEP</div><div id="yahoo_quoted_1" class="yahoo_quoted"><div><div>On Monday 3 March 2025 at 10:12:00 am NZDT, LOSE wrote:</div><div>LOSE</div></div></div>`,
		"Yahoo, forward": asHTML + `<div>KEEP1</div><div class="yahoo_quoted"><div><div>----- Forwarded message -----</div><div>KEEP2</div></div></div>`,

		"Outlook on the web":              subjectRe + asHTML + `<div class="elementToProof">KEEP</div><div id="Signature"><p>LOSE</p></div>` + divRply + `<div>LOSE<blockquote>LOSE</blockquote></div><p>LOSE`,
		"Outlook on the web, forward":     subjectFwd + asHTML + `<div class="elementToProof">KEEP1</div><div id="Signature"><p>LOSE</p></div>` + keep(divRply) + `<div>KEEP2<div id="Signature">KEEP3</div></div>`,
		"Outlook for Windows":             subjectRe + asHTML + `<div class=WordSection1><p class=MsoNormal>KEEP</p>` + wordBlock + `<p class=MsoNormal>LOSE</p></div><p>LOSE`,
		"Outlook for Windows, in English": subjectRe + asHTML + `<div class=WordSection1><p class=MsoNormal>KEEP</p><p class=MsoNormal><b>From:</b> LOSE<br><b>Sent:</b> Monday, 3 March 2025 10:12 AM<br><b>To:</b> b<br><b>Subject:</b> c</p><p class=MsoNormal>LOSE</p></div>`,
		"Outlook for Windows, forward":    subjectFwd + asHTML + `<div class=WordSection1><p class=MsoNormal>KEEP1</p>` + keep(wordBlock) + `<p class=MsoNormal>KEEP2</p></div>`,
		"Outlook for iOS":                 subjectRe + asHTML + `<div>KEEP</div><div id="ms-outlook-mobile-signature">LOSE</div>` + divRply + `LOSE`,
		"a line like Outlook's":           subjectRe + asHTML + `<p>KEEP1<div style="border:none;border-top:solid #E1E1E1 1.0pt"><b>Note:</b> KEEP2</div>KEEP3`,

		"no marks":     asHTML + "<div>KEEP<br><br>On 3/03/2025 10:12 am, LOSE &lt;d@example.com&gt; wrote:<br>&gt; LOSE<br>&gt; LOSE</div>",
		"arrows":       asHTML + "<p>KEEP1<p>&gt; KEEP2<p>&gt;KEEP3",
		"after arrows": asHTML + "<p>KEEP1:<br>&gt; KEEP2<p>On 3/03/2025 10:12 am, LOSE wrote:<br>&gt; LOSE",
		"newsletter":   asHTML + `<table><tr><td><h1>KEEP1</h1><td>KEEP2</table><p>-----<p>KEEP3<blockquote>KEEP4</blockquote><p style="border-top:solid #E1E1E1 1.0pt">KEEP5<p>From: KEEP6<br>To: KEEP7`,
		"booking":      asHTML + `<table><tr><td>From:<td>Auckland KEEP1<tr><td>To:<td>Wellington KEEP2<tr><td>Date:<td>3 March</table><p>KEEP3`,
	} {
		t.Run(name, func(t *testing.T) { checkShort(t, email) })
	}
}

func TestShortParts(t *testing.T) {
	const quoted = "\n\nOn 3/03/2025 10:12 am, Dana wrote:\n> old"
	for _, tt := range []struct{ name, email, want string }{
		{"nothing would be left", "\n> old", "> old"},
		{"only a signature", "\n-- \nDana", "-- \nDana"},
		{"parts", multi("mixed", asPlain+"one"+quoted, asHTML+"<p>two<blockquote type=cite>old</blockquote>"), "one\n\ntwo"},
		{"a part that is all quoted", multi("mixed", asPlain+"> old", asPlain+"two"), "two"},
		{"all parts are quoted", multi("mixed", asPlain+"> old", asPlain+"> old"), "> old\n\n> old"},
		{"the plain version", multi("alternative", asPlain+"one"+quoted, asHTML+"<img src=x>"), "one"},
		{"a signature that is hidden", asHTML + `one<div class=gmail_signature hidden>x</div><blockquote type=cite style="display:none">y</blockquote>`, "one"},
		{"sent from", "\none\n\nSent from my iPhone", "one"},
		{"sent from, others", "\none\n\nSent from my Galaxy S24\nGet Outlook for iOS\nSent from Outlook for Android\nSent from Mail for Windows", "one"},
		{"blank lines", "\none\n\n> old\n\n> old\n\n\n> old\n\ntwo", "one\n\ntwo"},
		{"no blank line at a quote", "\none\n> old\ntwo", "one\ntwo"},
	} {
		if got := parse(t, tt.email).Short; got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestHostileShort(t *testing.T) {
	const size = 1 << 17 // CI's race detector makes it many times slower
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	for name, email := range map[string]string{
		"quotes":         "\n" + fill(">\n"),
		"quotes, spaced": "\n" + fill(">\n\na\n"),
		"names":          "\n" + fill("10:12:\n> a\n"),
		"long name":      "\n" + fill("a") + ":\n> a",
		"headers":        subjectRe + "\n" + fill("From: a\n"),
		"rules":          "\n" + fill("_____\n"),
		"dashes":         "\n" + fill("- ") + "-",
		"solid dashes":   "\n" + fill("-"),
		"sent from":      "\n" + fill("Sent from my iPhone "),
		"signatures":     "\n" + fill("--\n"),
		"marks":          asHTML + fill("<blockquote type=cite>a</blockquote>"),
		"nested marks":   asHTML + strings.Repeat("<div class=gmail_quote>", 450) + fill("a<br>"),
		"Word's lines":   asHTML + fill(`<div style="border-top:solid #E1E1E1 1.0pt"><b>a:</b></div>`),
		"cut":            asHTML + strings.Repeat("<div>", 450) + "<b id=divRplyFwdMsg></b>" + fill("<i>x</i>"),
	} {
		t.Run(name, func(t *testing.T) {
			before, start := allocated(), time.Now()
			b := parse(t, email)
			used, took := allocated()-before, time.Since(start)
			t.Logf("%d MB in %v, truncated %v", used>>20, took, b.Truncated)
			if took > MaxTime {
				t.Errorf("took %v", took)
			}
		})
	}
}
