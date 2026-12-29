package header

import (
	"bufio"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"
)

var sent = time.Date(2024, 1, 20, 10, 0, 0, 0, time.UTC)

var (
	alice = []Address{{"Alice", "alice@example.com"}}
	bob   = []Address{{"Bob", "bob@example.com"}}
)

const plainBody = "This is a simple plain text email body.\nIt has multiple lines.\n"

const multipartBody = `--boundary1
Content-Type: text/plain; charset="utf-8"

This is the plain text version.
--boundary1
Content-Type: text/html; charset="utf-8"

<html><body><p>This is the HTML version.</p></body></html>
--boundary1--
`

const attachmentBody = `--boundary2
Content-Type: text/plain; charset="utf-8"

Here is the document you requested.
--boundary2
Content-Type: application/pdf; name="document.pdf"
Content-Disposition: attachment; filename="document.pdf"
Content-Transfer-Encoding: base64

JVBERi0xLjQKJeLjz9MKMyAwIG9iago8PC9UeXBlL1BhZ2UvUGFyZW50IDEgMCBSPj4KZW5kb2Jq
--boundary2--
`

// samples are the emails that jmap-service-email was tested with. Fields isn't compared.
var samples = []struct {
	name, block, body string
	want              Header
}{
	{
		"simple",
		`From: Alice <alice@example.com>
To: Bob <bob@example.com>
Subject: Hello World
Date: Sat, 20 Jan 2024 10:00:00 +0000
Message-ID: <msg-123@example.com>

`, plainBody,
		Header{From: alice, To: bob, Subject: "Hello World", Date: sent, MessageID: "msg-123@example.com"},
	},
	{
		"several recipients",
		`From: Alice <alice@example.com>
To: Bob <bob@example.com>, Charlie <charlie@example.com>
Cc: Dave <dave@example.com>
Reply-To: Alice Reply <alice-reply@example.com>
Subject: Multiple Recipients
Date: Sat, 20 Jan 2024 10:00:00 +0000
Message-ID: <msg-456@example.com>
In-Reply-To: <msg-000@example.com>
References: <msg-000@example.com> <msg-001@example.com>

`, "Body text here.\n",
		Header{
			From: alice, To: []Address{bob[0], {"Charlie", "charlie@example.com"}},
			Cc: []Address{{"Dave", "dave@example.com"}}, ReplyTo: []Address{{"Alice Reply", "alice-reply@example.com"}},
			Subject: "Multiple Recipients", Date: sent, MessageID: "msg-456@example.com",
			InReplyTo:  []string{"msg-000@example.com"},
			References: []string{"msg-000@example.com", "msg-001@example.com"},
		},
	},
	{
		"multipart",
		`From: Alice <alice@example.com>
To: Bob <bob@example.com>
Subject: Multipart Email
Date: Sat, 20 Jan 2024 10:00:00 +0000
Message-ID: <msg-789@example.com>
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="boundary1"

`, multipartBody,
		Header{From: alice, To: bob, Subject: "Multipart Email", Date: sent, MessageID: "msg-789@example.com"},
	},
	{
		"attachment",
		`From: Alice <alice@example.com>
To: Bob <bob@example.com>
Subject: Email with Attachment
Date: Sat, 20 Jan 2024 10:00:00 +0000
Message-ID: <msg-att@example.com>
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="boundary2"

`, attachmentBody,
		Header{From: alice, To: bob, Subject: "Email with Attachment", Date: sent, MessageID: "msg-att@example.com"},
	},
	{
		"sender",
		`From: Alice <alice@example.com>
Sender: Secretary <secretary@example.com>
To: Bob <bob@example.com>
Subject: Email with Sender
Date: Sat, 20 Jan 2024 10:00:00 +0000
Message-ID: <msg-sender@example.com>

`, "Body text here.\n",
		Header{
			From: alice, Sender: []Address{{"Secretary", "secretary@example.com"}}, To: bob,
			Subject: "Email with Sender", Date: sent, MessageID: "msg-sender@example.com",
		},
	},
	{
		"bcc",
		`From: Alice <alice@example.com>
To: Bob <bob@example.com>
Bcc: Secret <secret@example.com>, Hidden <hidden@example.com>
Subject: Email with Bcc
Date: Sat, 20 Jan 2024 10:00:00 +0000
Message-ID: <msg-bcc@example.com>

`, "Body text here.\n",
		Header{
			From: alice, To: bob, Bcc: []Address{{"Secret", "secret@example.com"}, {"Hidden", "hidden@example.com"}},
			Subject: "Email with Bcc", Date: sent, MessageID: "msg-bcc@example.com",
		},
	},
	{
		"minimal",
		"From: alice@example.com\nSubject: Minimal\nDate: Sat, 20 Jan 2024 10:00:00 +0000\n\n", "Body.\n",
		Header{From: []Address{{"", "alice@example.com"}}, Subject: "Minimal", Date: sent},
	},
	{
		"large",
		"From: alice@example.com\n" + strings.Repeat("X-Custom-Header-"+strings.Repeat("a", 40)+": value\n", 100) + "\n",
		"Body after large headers.",
		Header{From: []Address{{"", "alice@example.com"}}},
	},
	{"no body", "From: alice@example.com\nSubject: Test\n\n", "", Header{From: []Address{{"", "alice@example.com"}}, Subject: "Test"}},
	{"no blank line", "From: alice@example.com\nSubject: Test", "", Header{From: []Address{{"", "alice@example.com"}}, Subject: "Test"}},
	{"nothing", "", "", Header{}},
	{"no headers", "\n", "Body\n\nmore", Header{}},
}

func TestSamples(t *testing.T) {
	for _, tt := range samples {
		for ending, newline := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
			t.Run(tt.name+" "+ending, func(t *testing.T) {
				r := bufio.NewReader(strings.NewReader(strings.ReplaceAll(tt.block, "\n", newline) + tt.body))
				got, err := Read(r)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := got.SoleFrom(); ok != (len(tt.want.From) == 1) {
					t.Errorf("SoleFrom says %v", ok)
				}
				got.Fields, got.soleFrom = nil, false
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("got  %+v\nwant %+v", got, tt.want)
				}
				if rest, err := io.ReadAll(r); err != nil || string(rest) != tt.body {
					t.Errorf("the body is %q, %v", rest, err)
				}
			})
		}
	}
}
