package body

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// parse reads a whole email, which must not fail.
func parse(t testing.TB, email string) Body {
	t.Helper()
	b, err := parseFrom(strings.NewReader(email), MaxBytes, MaxText)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parseFrom(source io.Reader, maxBytes, maxText int) (Body, error) {
	r := bufio.NewReader(source)
	h, err := header.Read(r)
	if err != nil {
		return Body{}, err
	}
	return read(r, h, maxBytes, maxText, MaxHTML)
}

// multi is a multipart email. Each part begins with its header block.
func multi(kind string, parts ...string) string {
	return "Content-Type: multipart/" + kind + "; boundary=B\n\n" + inside("B", parts...)
}

func inside(boundary string, parts ...string) string {
	return "--" + boundary + "\n" + strings.Join(parts, "\n--"+boundary+"\n") + "\n--" + boundary + "--\n"
}

const (
	asPlain = "Content-Type: text/plain; charset=utf-8\n\n"
	asHTML  = "Content-Type: text/html; charset=utf-8\n\n"
)

type sample struct {
	name, email, want string
	lossy             bool
}

// check looks at all but the HTML and the files.
func check(t *testing.T, tests []sample) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, want := parse(t, tt.email), Body{Text: tt.want, Short: tt.want, Lossy: tt.lossy}
			if got.HTML, got.Files = "", nil; !reflect.DeepEqual(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestParts(t *testing.T) {
	attached := "Content-Type: text/plain\nContent-Disposition: attachment; filename=a.txt\n\nattached"
	image := "Content-Type: image/png\nContent-ID: <pic>\nContent-Transfer-Encoding: base64\n\niVBORw0KGgo="
	forwarded := "Content-Type: message/rfc822\n\nSubject: inner\n\ninner"
	check(t, []sample{
		{"nothing", "", "", false},
		{"no header block", "\nhi", "hi", false},
		{"no body", "Subject: x\n\n", "", false},
		{"plain", "Subject: x\r\n\r\nHello\r\n\r\nBob\r\n", "Hello\n\nBob", false},
		{"HTML", asHTML + "<p>Hello</p><p>Bob</p>", "Hello\n\nBob", false},
		{"another type", "Content-Type: application/pdf\n\n%PDF", "", false},
		{"only an attachment", "Content-Disposition: ATTACHMENT; filename=a.txt\n\nhi", "", false},

		{"alternative", multi("alternative", asPlain+"plain", asHTML+"<p>html"), "html", false},
		{"alternative, HTML first", multi("alternative", asHTML+"<p>html", asPlain+"plain"), "html", false},
		{"alternative, HTML shows nothing", multi("alternative", asPlain+"plain", asHTML+"<img src=x>"), "plain", false},
		{"alternative, HTML has only filler", multi("alternative", asPlain+"plain", asHTML+"<p>&#8203;&nbsp;&zwnj;</p>"), "plain", false},
		{"alternative with a calendar", multi("alternative", asPlain+"plain", "Content-Type: text/calendar\n\nBEGIN"), "plain", false},
		{"alternative with pictures", multi("alternative", asPlain+"plain",
			"Content-Type: multipart/related; boundary=C\n\n"+inside("C", asHTML+"<p>html", image)), "html", false},
		{"alternative of nothing", multi("alternative", image), "", false},

		{"related", multi("related", asHTML+"<p>page", asHTML+"<p>frame", image), "page", false},
		{"related with a start", multi("related; start=\"<b@x>\"", asPlain+"one", "Content-ID: <b@x>\n"+asHTML+"<p>two"), "two", false},
		{"related with a start that isn't there", multi("related; start=c", image, asHTML+"<p>page"), "page", false},

		{"mixed", multi("mixed", asPlain+"one", attached, image, asHTML+"<p>two", forwarded), "one\n\ntwo", false},
		{"inline text file", multi("mixed", asPlain+"one", "Content-Disposition: inline; filename=a.txt\n"+asPlain+"two"), "one\n\ntwo", false},
		{"no type", multi("mixed", "\none"), "one", false},
		{"digest", multi("digest", "\nSubject: inner\n\ninner", asPlain+"end"), "end", false},
		{"signed", multi("signed; protocol=\"application/pgp-signature\"", asPlain+"hi", "Content-Type: application/pgp-signature\n\nabc"), "hi", false},
	})
}

func TestDecoding(t *testing.T) {
	quoted := "Content-Transfer-Encoding: quoted-printable\n" + asPlain
	base64 := "Content-Transfer-Encoding: base64\n" + asPlain
	labelled := func(charset, text string) string {
		return "Content-Type: text/plain; charset=" + charset + "\n\n" + text
	}
	untitled := "Content-Type: text/html\n\n"
	check(t, []sample{
		{"quoted-printable", quoted + "caf=C3=A9 a=\nb", "café ab", false},
		{"quoted-printable, badly", quoted + "50% =ZZ =", "50% =ZZ =", false},
		{"quoted-printable, in capitals and a space", strings.Replace(quoted, "quoted-printable", "Quoted-Printable ", 1) + "=41", "A", false},
		{"base64", base64 + "Y2Fmw6k=\n", "café", false},
		{"base64 with rubbish", base64 + "aGVs*bG8=\n", "hello", true},
		{"base64 cut short", base64 + "aGVsb", "hel", true},
		{"unknown encoding", "Content-Transfer-Encoding: x-foo\n" + asPlain + "hi", "hi", true},

		{"no charset", "Subject: x\n\ncafé", "café", false},
		{"no charset, not UTF-8", "Subject: x\n\ncaf\xe9", "café", true},
		{"no charset in a part", multi("mixed", "\ncafé"), "café", false},
		{"some bad UTF-8", asPlain + "caf\xe9 café", "café café", true},
		{"windows-1252 labelled as ISO-8859-1", labelled("iso-8859-1", "it\x92s"), "it’s", false},
		{"8 bits labelled as ASCII", labelled("us-ascii", "caf\xe9"), "café", true},
		{"unknown charset", labelled("x-foo", "café \xe9"), "café é", true},
		{"GB2312", "Content-Transfer-Encoding: base64\n" + labelled("gb2312", "1tDOxA=="), "中文", false},
		{"ISO-2022-JP", labelled("iso-2022-jp", "\x1b$B$3$s\x1b(B"), "こん", false},
		{"UTF-16 with a mark", labelled("utf-16", "\xfe\xff\x00h\x00i"), "hi", false},
		{"UTF-8 with a mark", labelled("iso-8859-1", "\xef\xbb\xbfcafé"), "café", false},
		{"long UTF-8 that looks like something else", labelled("utf-8", strings.Repeat("Привет, Боб. ", 30)+"."), strings.Repeat("Привет, Боб. ", 30) + ".", false},

		{"HTML that says its charset", untitled + "<meta charset=windows-1251><p>\xcf\xf0", "Пр", false},
		{"HTML that says it the old way", untitled + `<meta http-equiv="Content-Type" content="text/html; charset=windows-1251">` + "\xcf\xf0", "Пр", false},
		{"HTML that says another than its header", asHTML + "<meta charset=windows-1251>é", "é", false},
		{"HTML in UTF-8 that says windows-1252", untitled + "<meta charset=windows-1252><p>é", "é", false},
		{"HTML with no charset", untitled + "<p>é", "é", false},
	})
}

func TestBrokenMIME(t *testing.T) {
	check(t, []sample{
		{"no closing boundary", "Content-Type: multipart/mixed; boundary=B\n\n--B\n\none\n--B\n" + asHTML + "<p>two", "one\n\ntwo", false},
		{"no boundary given", "Content-Type: multipart/mixed\n\n--B\n\none", "--B\n\none", true},
		{"another boundary", "Content-Type: multipart/mixed; boundary=B\n\n--C\n\none\n--C--", "", true},
		{"a bad line in a part's header", multi("mixed", "this is bad\nContent-Type: text/plain\n\none", "\ntwo"), "two", true},
		{"a part with no blank line", multi("mixed", "Content-Type: text/plain", "\ntwo"), "two", false},
		{"an inner multipart that isn't closed", multi("mixed", "Content-Type: multipart/alternative; boundary=C\n\n--C\n\none", "\ntwo"), "one\n\ntwo", true},
		{"a quote that isn't closed", "Content-Type: text/html; charset=\"utf-8; foo\n\n<p>é", "é", false},
		{"the charset twice", "Content-Type: text/html; charset=utf-8; charset=utf-8\n\n<p>hi", "hi", false},
		{"half a type", "Content-Type: text\n\nhi", "hi", false},
		{"rubbish for a type", "Content-Type: ;;=\n\nhi", "hi", false},
		{"a bad line in the header", "Subject x\n" + asHTML + "<p>hi", "hi", false},
		{"mbox", "From alice@example.com Sat Jan 20 10:00:00 2024\n" + asHTML + "<p>hi", "hi", false},
	})
}

func TestHTML(t *testing.T) {
	tests := []struct{ name, html, want string }{
		{"blocks", "<h1>Big news</h1><div>Hello\n <b>Bob</b>,</div><div>see <a href=https://example.com>it</a>.</div>", "Big news\n\nHello Bob,\nsee it."},
		{"words stay whole", "un<b>bel</b>ievable", "unbelievable"},
		{"table", "<table><tr><td>One<td>Two<tr><td>3</table>", "One\tTwo\n3"},
		{"text beside blocks", "a<div>b</div>c<p>d</p>e<center>f</center>g", "a\nb\nc\n\nd\n\ne\nf\ng"},
		{"nested blocks", "<div><div><p>a</p></div></div><div>b</div>", "a\n\nb"},
		{"list and breaks", "<ul><li>a<li>b</ul>c<br>d", "a\nb\n\nc\nd"},
		{"entities", "1 &lt; 2 &amp; &copy; &nbsp;x", "1 < 2 & © x"},
		{"pre", "<pre>a\n  b</pre>", "a\n  b"},
		{"what is never shown", "<title>t</title><style>s</style><!--c--><script>s</script><noscript>n</noscript><template>t</template>a" +
			"<script type='math/tex'>m</script><textarea>t</textarea><select><option>o</select>", "a"},
		{"title in the body", "<p>a</p><title>t</title>", "a"},
		{"hidden", "<div hidden>x</div>a", "a"},
		{"display", `<div style="color:red; Display: NONE !important">x<p>y</div>a`, "a"},
		{"visibility", `<div style="visibility:hidden">x</div>a`, "a"},
		{"spaces in a style", "<div style='display :  none'>x</div><div style='color:red;\n\tvisibility:\n hidden ;'>x</div>a", "a"},
		{"styles that only look like hiding", `<p style="--display:none">a<p style="x-visibility:hidden">b<p style="display:none-such">c`, "a\n\nb\n\nc"},
		{"a wrapper with no size", `<div style="font-size:0"><p style="font-size:13px">x</p></div>`, "x"},
		{"hidden in one another", "<div hidden><p hidden>x</p></div><select><option hidden>o</select>a", "a"},
		{"hidden from screen readers only", "<p aria-hidden=true>x", "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, want := parse(t, asHTML+tt.html), Body{Text: tt.want, Short: tt.want}
			if got.HTML, got.Files = "", nil; !reflect.DeepEqual(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestTidy(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"line endings", "a\r\nb\rc\nd", "a\nb\nc\nd"},
		{"blank lines", "\n\na\n\n \n\t\n\u00a0\nb\n\nc\n\n", "a\n\nb\n\nc"},
		{"spaces are kept", "-- \n  a  b", "-- \n  a  b"},
		{"control characters", "a\x00b\x1b[1m\tc\u0085", "ab[1m\tc"},
		{"made NFC", "cafe\u0301", "café"},
		{"characters that show nothing", "a\u200bb\u00adc\ufeffd\u202ee\U000e0041f", "abcdef"},
		{"the filler of newsletters", "Hi\u00a0\u200c\u00a0\u200c \u034f \u200d\ufe0f\nBob", "Hi\u00a0\u00a0  \nBob"},
		{"emoji", "\U0001f468\u200d\U0001f4bb \u2764\ufe0f\u200d\U0001f525.", "\U0001f468\u200d\U0001f4bb \u2764\ufe0f\u200d\U0001f525."},
		{"Persian", "می\u200cخواهم", "می\u200cخواهم"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parse(t, asPlain+tt.text).Text; got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestPreview(t *testing.T) {
	x := func(n int) string { return strings.Repeat("ā", n) }
	tests := []struct{ name, text, want string }{
		{"empty", "", ""},
		{"short", "Hello", "Hello"},
		{"one line", " Hello\n\n\tBob,\u00a0 again ", "Hello Bob, again"},
		{"at the limit", x(MaxPreview), x(MaxPreview)},
		{"space after the limit", x(MaxPreview) + " \n", x(MaxPreview)},
		{"one over", x(MaxPreview + 1), x(MaxPreview-1) + "…"},
		{"cut at a word", x(230) + " " + x(100), x(230) + "…"},
		{"cut where a word ends", x(MaxPreview-1) + " b", x(MaxPreview-1) + "…"},
		{"no word near", x(100) + " " + x(300), x(100) + " " + x(MaxPreview-102) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Body{Text: tt.text}).Preview(); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// The email of each limit is as big as it may be, or bigger by one. It always keeps the text before the limit.
func TestLimits(t *testing.T) {
	parts := func(n int) string {
		return multi("mixed", append([]string{asPlain + "hi"}, make([]string, n-1)...)...)
	}
	nested := func(depth int) string {
		var email strings.Builder
		for i := range depth {
			fmt.Fprintf(&email, "Content-Type: multipart/mixed; boundary=b%d\n\n--b%d\n\nhi\n--b%d\n", i, i, i)
		}
		for i := depth - 1; i >= 0; i-- {
			fmt.Fprintf(&email, "\n--b%d--\n", i)
		}
		return email.String()
	}
	const size, text = 1000, 100
	sized := func(n int) string {
		_, body, _ := strings.Cut(multi("mixed", asPlain+"hi", "Content-Disposition: attachment\n\n"), "\n\n")
		return "Content-Type: multipart/mixed; boundary=B\n\n" + strings.Repeat("\n", size)[:n-len(body)] + body
	}
	texts := func(n int) string { return multi("mixed", asPlain+"hi", asPlain+strings.Repeat("é", n/2-1)) }
	open := func(n int) string { return asHTML + strings.Repeat("<div>", n) + "hi" }
	tests := []struct {
		name  string
		email string
		want  bool
	}{
		{"parts", parts(MaxParts), false},
		{"depth", nested(MaxDepth), false},
		{"one level too deep", nested(MaxDepth + 1), true},
		{"bytes", sized(size), false},
		{"a byte too many", sized(size + 1), true},
		{"text", texts(text), false},
		{"too much text", texts(text + 2), true},
		{"open elements", open(500), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			maxBytes, maxText := MaxBytes, MaxText
			if strings.Contains(tt.name, "byte") {
				maxBytes = size
			} else if strings.Contains(tt.name, "text") {
				maxText = text
			}
			b, err := parseFrom(strings.NewReader(tt.email), maxBytes, maxText)
			if err != nil || b.Truncated != tt.want || !strings.HasPrefix(b.Text, "hi") {
				t.Errorf("Truncated %v, Text %.20q", b.Truncated, b.Text)
			}
			if tt.name == "too much text" && (b.Lossy || strings.HasSuffix(b.Text, "Ã")) {
				t.Errorf("a character was cut in two: Lossy %v", b.Lossy)
			}
		})
	}

	// These two lose the text that they apply to, as nothing comes back from the libraries.
	if b := parse(t, parts(MaxParts+1)); !reflect.DeepEqual(b, Body{Truncated: true}) {
		t.Errorf("with a part too many, got %+v", b)
	}
	if b := parse(t, open(600)); !reflect.DeepEqual(b, Body{Truncated: true}) {
		t.Errorf("with too many open elements, got %+v", b)
	}
	if b := parse(t, multi("alternative", asPlain+"plain", open(600))); !reflect.DeepEqual(b, Body{Text: "plain", Short: "plain", Truncated: true}) {
		t.Errorf("with too many open elements and an alternative, got %+v", b)
	}
}

func TestMemoryLimit(t *testing.T) {
	var open strings.Builder // each b that isn't closed is opened again in every paragraph
	for i := range 450 {
		fmt.Fprintf(&open, "<b a%d>", i)
	}
	for name, email := range map[string]string{
		"tree":   asHTML + "<p>hi</p><table>" + open.String() + "</table>" + strings.Repeat("<p>x</p>", MaxText/10),
		"errors": multi("mixed", asPlain+"hi", "Content-Transfer-Encoding: base64\n\n"+strings.Repeat("*A", 5<<20)),
	} {
		t.Run(name, func(t *testing.T) {
			before, start := allocated(), time.Now()
			b := parse(t, email)
			used, took := allocated()-before, time.Since(start)
			t.Logf("%d MB in %v", used>>20, took)
			if !b.Truncated || !strings.HasPrefix(b.Text, "hi") || used > 3*MaxMemory {
				t.Errorf("Truncated %v, Text %.20q, %d bytes", b.Truncated, b.Text, used)
			}
		})
	}
}

func TestTimeLimit(t *testing.T) {
	for _, tt := range []struct {
		name      string
		wait      time.Duration
		truncated bool
	}{{"in time", MaxTime, false}, {"too late", MaxTime + 1, true}} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := io.MultiReader(strings.NewReader("Subject: x\n\none\n"), &slow{strings.NewReader("two\n"), tt.wait}, strings.NewReader("three\n"))
				b, err := parseFrom(source, MaxBytes, MaxText)
				if err != nil || b.Truncated != tt.truncated || !strings.HasPrefix(b.Text, "one\ntwo") || strings.HasSuffix(b.Text, "three") == tt.truncated {
					t.Errorf("got %+v, %v", b, err)
				}
			})
		})
	}
}

// slow waits before each read.
type slow struct {
	r    io.Reader
	wait time.Duration
}

func (s *slow) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		time.Sleep(s.wait)
	}
	return n, err
}

func TestFailingReader(t *testing.T) {
	broken := errors.New("broken")
	for name, email := range map[string]string{
		"plain":     "Subject: x\n\none",
		"multipart": "Content-Type: multipart/mixed; boundary=B\n\n--B\n\none",
		"HTML":      asHTML + "<p>one",
	} {
		b, err := parseFrom(io.MultiReader(strings.NewReader(email), iotest.ErrReader(broken)), MaxBytes, MaxText)
		if !errors.Is(err, broken) || b.Text != "one" || !b.Truncated {
			t.Errorf("%s: got %+v, %v", name, b, err)
		}
	}
}

// Time must grow with the size of the email, whatever is in it.
func TestSlowest(t *testing.T) {
	fill := func(s string, n int) string { return strings.Repeat(s, n/len(s)) }
	mixed := "Content-Type: multipart/mixed; boundary=B\n\n--B\n\n"
	const size = 1 << 17 // CI's race detector makes it many times slower
	for name, email := range map[string]string{
		"nearly boundaries": mixed + fill("\n--", size),
		"line ends":         mixed + fill("\r\n", size),
		"equals signs":      "Content-Transfer-Encoding: quoted-printable\n\n" + fill("=", size),
		"bad base64":        "Content-Transfer-Encoding: base64\n\n" + fill("*A", size),
		"spaces":            "Subject: x\n\n" + fill(" \n", size),
		"joiners":           "Subject: x\n\n" + fill(" \u200d", size),
		"accents":           "Subject: x\n\na" + fill("\u0301", size),
		"tags":              asHTML + fill("<b>x</b>", size),
		"angles":            asHTML + fill("<", size),
		"blocks":            asHTML + fill("<div>x</div>", size),
		"nested blocks":     asHTML + fill(strings.Repeat("<div hidden>", 400)+strings.Repeat("</div>", 400), size),
		"nested tables":     asHTML + fill(strings.Repeat("<table><tr><td>", 100)+strings.Repeat("</table>", 100), size),
		"styles":            asHTML + "<p style='" + fill("a:b;", size) + "'>",
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			parse(t, email)
			took := time.Since(start)
			t.Log(took)
			if took > MaxTime/4 {
				t.Errorf("took %v", took)
			}
		})
	}
}
