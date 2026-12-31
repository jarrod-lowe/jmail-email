package header

import (
	"bufio"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// parse reads a header block, which must not fail.
func parse(t *testing.T, block string) Header {
	t.Helper()
	h, err := Read(bufio.NewReader(strings.NewReader(block)))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestFields(t *testing.T) {
	tests := []struct {
		name, block string
		want        []Field
		lossy       bool
	}{
		{"in order", "B: 1\r\na: 2\r\nB: 3\r\n\r\nC: 4", []Field{{"B", "1"}, {"a", "2"}, {"B", "3"}}, false},
		{"folded", "A: Hello\r\n World\r\n\tagain\r\nB: x\r\n\r\n", []Field{{"A", "Hello World\tagain"}, {"B", "x"}}, false},
		{"folded, with a line of only space", "A: b\n \n c\n\n", []Field{{"A", "b  c"}}, false},
		{"spaces inside are kept", "A:  b   c \n\n", []Field{{"A", "b   c"}}, false},
		{"words aren't decoded", "A: =?utf-8?Q?b?=\n\n", []Field{{"A", "=?utf-8?Q?b?="}}, false},
		{"empty", "A:\n\n", []Field{{"A", ""}}, false},
		{"space before the colon", "A \t: b\n\n", []Field{{"A", "b"}}, false},
		{"UTF-8", "A: Héllo Wörld\n\n", []Field{{"A", "Héllo Wörld"}}, false},
		{"not UTF-8", "A: Hello \xff World, h\u00e9\n\n", []Field{{"A", "Hello ÿ World, hé"}}, true},
		{"no colon", "A: b\nrubbish\n more\nC: d\n\n", []Field{{"A", "b"}, {"C", "d"}}, true},
		{"bad name", "A b: c\n: d\n\u00e9: e\nF\x00: f\nG: g\n\n", []Field{{"G", "g"}}, true},
		{"continues nothing", " A: b\nC: d\n\n", []Field{{"C", "d"}}, true},
		{"mbox", "From alice@example.com Sat Jan 20 10:00:00 2024\nA: b\n\n", []Field{{"A", "b"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, tt.block)
			if !reflect.DeepEqual(h.Fields, tt.want) || h.Lossy != tt.lossy || h.Truncated {
				t.Errorf("got %+v", h)
			}
		})
	}
}

func TestLimit(t *testing.T) {
	const start = "From: a@example.com\r\n"
	fill := func(size int) string { return "X: " + strings.Repeat("x", size-len("X: \r\n")) + "\r\n" }
	recipient := "\r\n b@example.com,"
	tests := []struct {
		name, block string
		truncated   bool
		fields      int
	}{
		{"at the limit", start + fill(MaxBytes-len(start)), false, 2},
		{"one over", start + fill(MaxBytes-len(start)+1), true, 1},
		{"many lines", start + strings.Repeat("X: y\r\n", MaxBytes/6), true, 1 + (MaxBytes-len(start))/6},
		{"an endless line", start + "Subject: " + strings.Repeat("x", 3*MaxBytes), true, 1},
		{"only an endless line", strings.Repeat("x", 3*MaxBytes), true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := bufio.NewReader(strings.NewReader(tt.block + "\r\nbody"))
			h, err := Read(r)
			if err != nil || h.Truncated != tt.truncated || len(h.Fields) != tt.fields {
				t.Fatalf("Truncated %v, %d fields, %v", h.Truncated, len(h.Fields), err)
			}
			if tt.fields > 0 && len(h.From) != 1 {
				t.Errorf("From is %v", h.From)
			}
			if _, ok := h.SoleFrom(); ok == tt.truncated {
				t.Errorf("SoleFrom says %v", ok)
			}
			if rest, _ := io.ReadAll(r); !tt.truncated && string(rest) != "body" {
				t.Errorf("the body is %q", rest)
			}
		})
	}

	t.Run("a huge To", func(t *testing.T) {
		h := parse(t, start+"To: a@example.com,"+strings.Repeat(recipient, 2*MaxBytes/len(recipient))+"\r\nSubject: lost\r\n\r\n")
		if !h.Truncated || h.Lossy || h.Subject != "" || len(h.To) < MaxBytes/len(recipient)-5 {
			t.Errorf("Truncated %v, Lossy %v, %d in To", h.Truncated, h.Lossy, len(h.To))
		}
	})

	t.Run("reads no more than it needs", func(t *testing.T) {
		source := &counter{r: strings.NewReader(strings.Repeat("x", 4*MaxBytes))}
		if _, err := Read(bufio.NewReader(source)); err != nil || source.n > MaxBytes+8192 {
			t.Errorf("read %d bytes, %v", source.n, err)
		}
	})
}

// counter counts what is read through it.
type counter struct {
	r io.Reader
	n int
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestFailingReader(t *testing.T) {
	broken := errors.New("broken")
	h, err := Read(bufio.NewReader(io.MultiReader(strings.NewReader("From: a@example.com\nTo: b@exam"), iotest.ErrReader(broken))))
	if !errors.Is(err, broken) || !h.Truncated || len(h.From) != 1 || len(h.Fields) != 1 {
		t.Errorf("got %+v, %v", h, err)
	}
	if _, ok := h.SoleFrom(); ok {
		t.Error("SoleFrom trusts a block that wasn't all read")
	}
}

func TestText(t *testing.T) {
	tests := []struct {
		name, value, want string
		lossy             bool
	}{
		{"simple", "Hello World", "Hello World", false},
		{"Q", "=?UTF-8?Q?Hello_World?=", "Hello World", false},
		{"B", "=?UTF-8?B?SGVsbG8gV29ybGQ=?=", "Hello World", false},
		{"folded", "Hello\r\n World", "Hello World", false},
		{"spaces", "  Hello \t  World ", "Hello World", false},
		{"empty", "", "", false},
		{"already NFC", "café", "café", false},
		{"made NFC", "cafe\u0301", "café", false},
		{"control characters", "a\x00b\x1b[1mc =?utf-8?Q?d=0D=0ABcc:_e=7F?=", "ab[1mc d Bcc: e", false},
		{"beside plain text", "Re: =?utf-8?Q?caf=C3=A9?= now", "Re: café now", false},
		{"space between words is dropped", "=?utf-8?Q?a?=\r\n =?utf-8?Q?b?=", "ab", false},
		{"a character split between words", "=?utf-8?B?w6nD?= =?utf-8?B?qQ==?=", "éé", false},
		{"not quite a word", "=?utf-8?Q?a", "=?utf-8?Q?a", false},
		{"with a language", "=?utf-8*en?Q?caf=C3=A9?=", "café", false},

		{"ISO-8859-1", "=?iso-8859-1?Q?=E9=F1?=", "éñ", false},
		{"windows-1252 labelled as ISO-8859-1", "=?ISO-8859-1?Q?it=92s?=", "it’s", false},
		{"windows-1252", "=?windows-1252?Q?=80?=", "€", false},
		{"latin1", "=?latin1?Q?=E9?=", "é", false},
		{"us-ascii", "=?US-ASCII?Q?Hello?=", "Hello", false},
		{"us-ascii that is UTF-8", "=?us-ascii?Q?=C3=A9?=", "é", true},
		{"us-ascii that is neither", "=?us-ascii?Q?=E9?=", "é", true},
		{"ISO-2022-JP", "=?ISO-2022-JP?B?GyRCRnxLXBsoQg==?=", "日本", false},
		{"Shift_JIS", "=?Shift_JIS?B?k/qWew==?=", "日本", false},
		{"GB2312", "=?gb2312?B?1tDOxA==?=", "中文", false},
		{"KOI8-R", "=?koi8-r?B?8NLJ18XU?=", "Привет", false},
		{"UTF8 without the dash", "=?utf8?Q?=C3=A9?=", "é", false},

		{"unknown", "=?unknown-charset-xyz?Q?Hello?= there", "Hello there", true},
		{"unknown that is UTF-8", "=?x-unknown?Q?=C3=A9?=", "é", true},
		{"unknown that isn't", "=?x-unknown?Q?=E9?=", "é", true},
		{"replacement", "=?iso-2022-cn?Q?Hello?=", "Hello", true},
		{"bad UTF-8 in a word", "=?utf-8?Q?caf=E9_=C3=A9?=", "café é", true},
		{"GB2312 that is UTF-8", "=?gb2312?Q?=E2=82=AC1?=", "€1", true},
		{"GB2312 with a bad byte", "=?gb2312?B?1tDOxP8=?=", "中文\ufffd", true},
		{"raw UTF-8", "caf\xc3\xa9", "café", false},
		{"raw windows-1252", "caf\xe9 \x80", "café €", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, "Subject: "+tt.value+"\r\nSubject: second\r\n\r\n")
			if h.Subject != tt.want || h.Lossy != tt.lossy {
				t.Errorf("Subject is %q, Lossy %v; want %q, %v", h.Subject, h.Lossy, tt.want, tt.lossy)
			}
			if got := h.Text("SUBJECT"); got != tt.want {
				t.Errorf("Text gives %q, want %q", got, tt.want)
			}
		})
	}
	if got := parse(t, "A: b\n\n").Text("C"); got != "" {
		t.Errorf("Text of no field is %q", got)
	}
}

func TestMessageIDs(t *testing.T) {
	tests := []struct {
		name, value string
		want        []string
	}{
		{"one", "<msg-123@example.com>", []string{"msg-123@example.com"}},
		{"several", "<msg-1@example.com> <msg-2@example.com>", []string{"msg-1@example.com", "msg-2@example.com"}},
		{"more space", "  <msg-1@example.com>   <msg-2@example.com>  ", []string{"msg-1@example.com", "msg-2@example.com"}},
		{"no space", "<msg-1@example.com><msg-2@example.com>", []string{"msg-1@example.com", "msg-2@example.com"}},
		{"no brackets", "msg-123@example.com", []string{"msg-123@example.com"}},
		{"no brackets, several", "msg-1@example.com msg-2@example.com", []string{"msg-1@example.com", "msg-2@example.com"}},
		{"no brackets and no @", "msg-123", []string{"msg-123"}},
		{"empty", "", nil},
		{"empty brackets", "<>", nil},
		{"case is kept", "<Msg@Example.com>", []string{"Msg@Example.com"}},
		{"with prose", `Alice's message of "Sat, 20 Jan 2024" <msg-1@example.com>`, []string{"msg-1@example.com"}},
		{"only prose", "Your message of Saturday", nil},
		{"folded inside", "<msg-1\r\n @example.com>", []string{"msg-1@example.com"}},
		{"unclosed", "<msg-1@example.com", []string{"msg-1@example.com"}},
		{"control characters", "<msg\x00-1@example.com>", []string{"msg-1@example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, "References: "+tt.value+"\r\nIn-Reply-To: "+tt.value+"\r\nMessage-Id: "+tt.value+"\r\nMessage-ID: <second@example.com>\r\n\r\n")
			if !reflect.DeepEqual(h.References, tt.want) || !reflect.DeepEqual(h.InReplyTo, tt.want) {
				t.Errorf("got %q and %q, want %q", h.References, h.InReplyTo, tt.want)
			}
			if want := append(tt.want, "")[0]; h.MessageID != want {
				t.Errorf("MessageID is %q, want %q", h.MessageID, want)
			}
		})
	}
}

func TestDate(t *testing.T) {
	tests := []struct {
		name, value, want string
		lossy             bool
	}{
		{"standard", "Sat, 20 Jan 2024 10:30:00 +0000", "2024-01-20T10:30:00Z", false},
		{"with an offset", "Sat, 20 Jan 2024 10:30:00 -0500", "2024-01-20T15:30:00Z", false},
		{"with a comment, folded", "Sat, 20 Jan 2024\r\n\t10:30:00 +1300 (NZDT)", "2024-01-19T21:30:00Z", false},
		{"empty", "", "", false},
		{"not a date", "not a date", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, "Date: "+tt.value+"\r\nDate: Sun, 21 Jan 2024 10:30:00 +0000\r\n\r\n")
			got := ""
			if !h.Date.IsZero() {
				got = h.Date.Format(time.RFC3339)
			}
			if got != tt.want || h.Lossy != tt.lossy {
				t.Errorf("got %q, Lossy %v", got, h.Lossy)
			}
		})
	}
}

func TestKeyword(t *testing.T) {
	tests := []struct{ name, block, want string }{
		{"plain", "Auto-Submitted: no\r\n", "no"},
		{"capitals", "AUTO-SUBMITTED: Auto-Replied\r\n", "auto-replied"},
		{"parameters", "Auto-Submitted: no;a=b; c=\"(\"\r\n", "no"},
		{"comments", "Auto-Submitted: (a (b); c) no(d)\r\n", "no"},
		{"an escaped bracket", "Auto-Submitted: (a \\) b) no\r\n", "no"},
		{"an open bracket", "Auto-Submitted: no (a\r\n", "no"},
		{"only a comment", "Auto-Submitted: (no)\r\n", ""},
		{"empty", "Auto-Submitted:\r\n", ""},
		{"none", "Subject: no\r\n", ""},
		{"two", "Auto-Submitted: no\r\nAuto-Submitted: auto-replied\r\n", "no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := Read(bufio.NewReader(strings.NewReader(tt.block + "\r\n")))
			if err != nil {
				t.Fatal(err)
			}
			if got := h.Keyword("auto-submitted"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLinks(t *testing.T) {
	tests := []struct {
		name, value string
		want        []string
	}{
		{"one", "<mailto:unsubscribe@example.com>", []string{"mailto:unsubscribe@example.com"}},
		{"several", "<mailto:unsubscribe@example.com>, <https://example.com/unsubscribe>",
			[]string{"mailto:unsubscribe@example.com", "https://example.com/unsubscribe"}},
		{"empty", "", nil},
		{"with a comment", "<mailto:list@example.com> (Use this to subscribe)", []string{"mailto:list@example.com"}},
		{"case and folding", "<HTTP://example.com/a\r\n b>", []string{"HTTP://example.com/ab"}},
		{"other schemes", "<javascript:alert(1)>, <java\r\n script:x>, <data:x>, <//example.com>, <http>, <http://example.com>", []string{"http://example.com"}},
		{"no brackets", "https://example.com", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, "List-Unsubscribe: "+tt.value+"\r\n\r\n")
			if got := h.Links("list-unsubscribe"); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHostileTime has blocks at the limit that would take minutes in a parser that goes over them again and
// again.
func TestHostileTime(t *testing.T) {
	full := func(prefix, repeat string) string {
		return prefix + strings.Repeat(repeat, (MaxBytes-len(prefix)-2)/len(repeat)) + "\r\n\r\n"
	}
	var runes strings.Builder
	for r := rune(0x4e00); runes.Len() < MaxBytes-100; r++ {
		runes.WriteRune(r)
	}
	tests := map[string]string{
		"comments":                full("To: ", "("),
		"comments, then a comma":  full("To: ,", "()("),
		"nested commas":           full("To: ,(", "a,(b)"),
		"comments after a name":   full("To: a (", "()("),
		"comments in a date":      full("Date: ", "("),
		"backslashes":             full("To: \"", `\`),
		"escaped quotes":          full("To: a", `",\`),
		"open quote":              full(`To: "`, "a,"),
		"quotes":                  full("To: ", `"`),
		"quotes and commas":       full("To: ", `",`),
		"commas":                  full("To: ", ","),
		"addresses":               full("To: ", "a@b,"),
		"bad addresses":           full("To: ", "<a@,"),
		"semicolons":              full("To: ", "a:b@c;"),
		"open brackets":           full("To: ", "<"),
		"open brackets with an @": full("To: ", "<@"),
		"closed brackets":         full("To: ", "<@>"),
		"literals":                full("To: a@", "["),
		"many literals":           full("To: ", "a@[,"),
		"spaces":                  full("To: a", " "),
		"at signs":                full("To: ", "@"),
		"long local part":         full("To: ", "a.") + "@b",
		"words in a subject":      full("Subject: ", "=?a?q?b?= "),
		"words in a name":         full("To: ", "=?a?q?b?= "),
		"words in a quoted name":  strings.TrimSuffix(full("To: \"", "=?gbk?q?b?= "), "\r\n\r\n") + "\" <a@b>\r\n\r\n",
		"open words":              full("Subject: ", "=?"),
		"almost words":            full("Subject: ", "=?a?q?"),
		"bad words":               full("Subject: ", "=?a?q?=?="),
		"combining characters":    full("Subject: a", "\u0301\u0323"),
		"open ids":                full("References: ", "<a"),
		"ids":                     full("References: ", "<a>"),
		"folds":                   full("Subject: ", "\n a"),
		"fields":                  full("", "To:a\n"),
		"rubbish lines":           full("", "a\n"),
		"raw bytes":               full("Subject: ", "\xff"),
		"a domain to encode":      "To: a@" + runes.String() + "\r\n\r\n",
		"a domain to decode":      full("To: a@xn--", "a9"),
		"domains to encode":       full("To: ", "a@"+runes.String()[:1000]+","),
	}
	for name, block := range tests {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			h := parse(t, block)
			h.Text("Subject")
			h.Links("References")
			h.Keyword("References")
			took := time.Since(start)
			t.Log(took)
			if took > 5*time.Second {
				t.Errorf("it took %v", took)
			}
		})
	}
}

func TestReadSubject(t *testing.T) {
	for block, want := range map[string]string{
		"":                    "",
		"To: a\n\nSubject: x": "",
		"To: a\nsubject: =?utf-8?Q?Caf=C3=A9?=\n au lait\nSubject: b\n\nhi": "Café au lait",
	} {
		got, err := ReadSubject(bufio.NewReader(strings.NewReader(block)))
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v", block, got, err)
		}
	}
}
