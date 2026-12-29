package header

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// blockEnd finds, in the simplest way, how long the header block is and where the body begins.
func blockEnd(email []byte) (block, body int) {
	for line := range bytes.Lines(email) {
		if s := string(line); s == "\n" || s == "\r\n" {
			return block, block + len(line)
		}
		block += len(line)
	}
	return block, block
}

func FuzzRead(f *testing.F) {
	for _, s := range samples {
		f.Add([]byte(s.block+s.body), false)
		f.Add([]byte(strings.ReplaceAll(s.block, "\n", "\r\n")+s.body), true)
	}
	for _, block := range []string{
		"To: =?gb2312?B?1tDOxP8=?= <a@bücher.example>, \"b, c\" <d@[192.0.2.1]>, Team: e@example.com;, bad\r\n\r\n",
		"From : \"\\\"a b\"@example.com (=?us-ascii*en?Q?=E9?=)\nReferences: <a@b> <c\n d>\nDate: 20 Jan 2024 10:30 GMT\n\n",
		"Subject: =?utf-8?B?w6nD?= =?utf-8?B?qQ==?= caf\xe9\nList-Unsubscribe: <https://example.com>\n\n",
	} {
		f.Add([]byte(block), false)
	}
	f.Fuzz(func(t *testing.T, email []byte, small bool) {
		limit := MaxBytes
		if small {
			limit = 100 // the fuzzer seldom makes anything long
		}
		r := bufio.NewReaderSize(bytes.NewReader(email), 16)
		h, err := read(r, limit)
		if err != nil {
			t.Fatal(err)
		}

		block, body := blockEnd(email)
		if h.Truncated != (block > limit) {
			t.Errorf("Truncated is %v for %d bytes", h.Truncated, block)
		}
		if rest, _ := io.ReadAll(r); !h.Truncated && !bytes.Equal(rest, email[body:]) {
			t.Errorf("the body is %q", rest)
		}

		decoded := append([]string{h.Subject, h.MessageID}, h.InReplyTo...)
		decoded = append(decoded, h.References...)
		for _, field := range h.Fields {
			if !utf8.ValidString(field.Name) || !utf8.ValidString(field.Value) || strings.Contains(field.Value, "\n") {
				t.Errorf("bad field %q", field)
			}
			decoded = append(append(decoded, h.Text(field.Name)), h.Links(field.Name)...)
		}
		for _, list := range [][]Address{h.From, h.Sender, h.ReplyTo, h.To, h.Cc, h.Bcc} {
			for _, a := range list {
				decoded = append(decoded, a.Name, a.Value)
				if again, ok := NormalAddress(a.Value); !ok || again != a.Value {
					t.Errorf("%q becomes %q, %v", a.Value, again, ok)
				}
			}
		}
		for _, s := range decoded {
			if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
				t.Errorf("bad text %q", s)
			}
		}
		if sole, ok := h.SoleFrom(); ok && (len(h.From) != 1 || sole != h.From[0] || h.Truncated) {
			t.Errorf("SoleFrom trusts %+v", h)
		}
	})
}
