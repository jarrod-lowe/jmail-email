package message

import (
	"testing"

	"github.com/jarrod-lowe/jmail-core/contract"
)

// guess gives the sender's kind and whether the email is automatic, from headers without the last line ending.
func guess(t *testing.T, headers string) (contract.SenderKind, any) {
	t.Helper()
	e := build(t, delivery(), headers+"\r\n\r\nHello\r\n").Envelope
	return e.SenderKind, e.Variables[contract.VariableAutomatic]
}

func TestKindOfAddress(t *testing.T) {
	const person, organisation, unknown = contract.SenderPerson, contract.SenderOrganisation, contract.SenderUnknown
	for address, want := range map[string]contract.SenderKind{
		"no-reply@shop.example":          organisation,
		"noreply@shop.example":           organisation,
		"DoNotReply@shop.example":        organisation,
		"do_not_reply@shop.example":      organisation,
		"info@shop.example":              organisation,
		"enquiries@shop.example":         organisation,
		"orders-nz@shop.example":         organisation,
		"no-reply.shop@shop.example":     organisation,
		"shop.no-reply@shop.example":     organisation,
		"shop.nz.support@shop.example":   organisation,
		"orders2@shop.example":           organisation,
		"support+123@shop.example":       organisation,
		`"the sales"@shop.example`:       organisation,
		"shop.orders@gmail.com":          organisation, // a small shop
		"information@shop.example":       unknown,      // info is only a part of the word
		"wholesales@shop.example":        unknown,
		"supporter@shop.example":         unknown,
		"noreplying@shop.example":        unknown,
		"no.jane.reply@shop.example":     unknown,
		"reply@shop.example":             unknown,
		"jane+info@shop.example":         unknown, // her own tag
		"jane@shop.example":              unknown, // at work
		"jane.doe@info.shop.example":     unknown,
		"jane@gmail.com":                 person,
		"Jane.Doe+shop-orders@GMail.com": person,
		"beth.salesman@gmail.com":        person,
		"jane@me.com":                    person,
		"jane@proton.me":                 person,
		"jane@xtra.co.nz":                person,
		"jane@hotmail.com":               person,
		"jane@hotmail.co.nz":             person,
		"jane@live.com.au":               person,
		"jane@yahoo.co.uk":               person,
		"jane@gmx.de":                    person,
		"jane@gmail.com.shop.example":    unknown,
		"jane@gmail.shop.example":        unknown,
		"jane@notgmail.com":              unknown,
		"jane@mail.gmail.com":            unknown,
		"jane@yahoo.shop.example":        unknown,
		"jane@yahoo":                     unknown,
		"jane@yahoo.example":             unknown, // not a real ending
		"jane@live.github.io":            unknown, // where anybody can have a name
		"jane@news.live.com":             unknown,
		"jane@[192.0.2.1]":               unknown,
		"jane@xn--gmail-9ta.example":     unknown,
		"facebook@company.example":       unknown,
	} {
		t.Run(address, func(t *testing.T) {
			if got, automatic := guess(t, "From: "+address); got != want || automatic != false {
				t.Errorf("it is %q, want %q, and automatic is %v", got, want, automatic)
			}
		})
	}
}

func TestKindWithoutOneSender(t *testing.T) {
	for name, headers := range map[string]string{
		"no From":         "Subject: Lunch",
		"a bad From":      "From: Jane",
		"two addresses":   "From: jane@gmail.com, bob@gmail.com",
		"two roles":       "From: info@shop.example, sales@shop.example",
		"two From":        "From: jane@gmail.com\r\nFrom: jane@gmail.com",
		"only in Sender":  "Sender: jane@gmail.com",
		"only in a name":  "From: \"jane@gmail.com\" <jane@shop.example>",
		"a role's name":   "From: Sales <jane@shop.example>",
		"a comment":       "From: jane@shop.example (jane@gmail.com)",
		"in an odd place": "From: \"info\" <@>",
	} {
		t.Run(name, func(t *testing.T) {
			if got, _ := guess(t, headers); got != contract.SenderUnknown {
				t.Errorf("it is %q", got)
			}
		})
	}
}

func TestBulkAndAutomatic(t *testing.T) {
	const person, bulk = contract.SenderPerson, contract.SenderBulk
	for name, tc := range map[string]struct {
		headers   string
		kind      contract.SenderKind
		automatic bool
	}{
		"neither":                    {"Subject: Lunch", person, false},
		"List-Unsubscribe":           {"List-Unsubscribe: <https://shop.example/u>", bulk, false},
		"List-Unsubscribe, no link":  {"list-unsubscribe: reply STOP", bulk, false},
		"List-Id":                    {"List-Id: The club <club.shop.example>", bulk, false},
		"an empty List-Id":           {"List-Id:", person, false},
		"Precedence bulk":            {"Precedence: bulk", bulk, false},
		"Precedence list":            {"Precedence:  List (the club)", bulk, false},
		"another Precedence":         {"Precedence: first-class", person, false},
		"a word in Precedence":       {"Precedence: bulky", person, false},
		"auto-generated":             {"Auto-Submitted: auto-generated", person, true},
		"auto-notified":              {"Auto-Submitted: auto-notified; owner-email=\"jane@shop.example\"", person, true},
		"a value nobody knows":       {"Auto-Submitted: x-made-up", person, true},
		"no":                         {"Auto-Submitted: no", person, false},
		"no, in capitals":            {"Auto-Submitted: NO", person, false},
		"no, with a comment":         {"Auto-Submitted: (sent (by hand); really) no(thing); x=y", person, false},
		"no, with a parameter":       {"Auto-Submitted: no;x=\"(\"", person, false},
		"no, with an open bracket":   {"Auto-Submitted: no (by hand", person, false},
		"no, on two lines":           {"Auto-Submitted:\r\n no", person, false},
		"an empty Auto-Submitted":    {"Auto-Submitted:", person, false},
		"only a comment":             {"Auto-Submitted: (auto-replied)", person, false},
		"auto-generated, with links": {"Auto-Submitted: auto-generated\r\nList-Unsubscribe: <https://shop.example/u>", bulk, false},
		"auto-generated, bulk":       {"Auto-Submitted: auto-generated\r\nPrecedence: bulk", bulk, false},
		"no, bulk":                   {"Auto-Submitted: no\r\nPrecedence: bulk", bulk, false},
		"auto-replied":               {"Auto-Submitted: auto-replied", person, true},
		"auto-replied, bulk":         {"Auto-Submitted: auto-replied\r\nPrecedence: bulk", person, true},
		"auto-replied, whole":        {"Auto-Submitted: (a) Auto-Replied (holiday; back soon) ; x=y\r\nPrecedence: Bulk", person, true},
		"auto-replied, from a list":  {"Auto-Submitted: auto-replied\r\nPrecedence: list\r\nList-Id: <club.shop.example>", bulk, true},
	} {
		t.Run(name, func(t *testing.T) {
			kind, automatic := guess(t, "From: jane@gmail.com\r\n"+tc.headers)
			if kind != tc.kind || automatic != tc.automatic {
				t.Errorf("it is %q and automatic is %v, want %q and %v", kind, automatic, tc.kind, tc.automatic)
			}
		})
	}
}

// Bulk goes before what the address says, and needs none.
func TestBulkFromAnybody(t *testing.T) {
	for _, from := range []string{"From: info@shop.example\r\n", "From: a@gmail.com, b@gmail.com\r\n", ""} {
		if got, _ := guess(t, from+"Precedence: bulk"); got != contract.SenderBulk {
			t.Errorf("with %q it is %q", from, got)
		}
	}
}
