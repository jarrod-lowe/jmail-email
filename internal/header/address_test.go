package header

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalAddress(t *testing.T) {
	tests := []struct{ in, want string }{ // no want means that it isn't an address
		{"alice@example.com", "alice@example.com"},
		{"Alice+Tag@EXAMPLE.com", "alice+tag@example.com"},
		{"a@bücher.example", "a@xn--bcher-kva.example"},
		{"a@BÜCHER.example", "a@xn--bcher-kva.example"},
		{"a@xn--bcher-kva.example", "a@xn--bcher-kva.example"},
		{"a@straße.example", "a@xn--strae-oqa.example"},
		{"a@my_host.example", "a@my_host.example"},
		{"a@r1---x.example", "a@r1---x.example"},
		{"a@xn--a.example", "a@xn--a.example"},
		{"a@foo\uff20bar.example", "a@foo\uff20bar.example"}, // the ASCII form of this one has a second @
		{"a@[192.0.2.1]", "a@[192.0.2.1]"},
		{"a@[IPv6:2001:DB8::1]", "a@[ipv6:2001:db8::1]"},
		{"JOSÉ@example.com", "josé@example.com"},
		{"\u212a@example.com", "\u212a@example.com"}, // Kelvin, which would become k
		{"\u0130@example.com", "\u0130@example.com"}, // dotted I, which would become i
		{"a..b.@example.com", "a..b.@example.com"},
		{`"alice"@example.com`, "alice@example.com"},
		{`"A b"@example.com`, `"a b"@example.com`},
		{`"a\"\b"@example.com`, `"a\"b"@example.com`},
		{`"a@b"@example.com`, `"a@b"@example.com`},
		{"", ""},
		{"alice", ""},
		{"@example.com", ""},
		{"alice@", ""},
		{`""@example.com`, ""},
		{`"a"b"@example.com`, ""},
		{"a@b@example.com", ""},
		{"a b@example.com", ""},
		{"a@exam ple.com", ""},
		{"a@example.com>", ""},
		{"a@[[]", ""},
		{"a\x00@example.com", ""},
		{"a\xff@example.com", ""},
		{"Alice <alice@example.com>", ""},
	}
	for _, tt := range tests {
		got, ok := NormalAddress(tt.in)
		if got != tt.want || ok != (tt.want != "") {
			t.Errorf("NormalAddress(%q) = %q, %v, want %q", tt.in, got, ok, tt.want)
		}
		if again, _ := NormalAddress(got); again != got {
			t.Errorf("NormalAddress(%q) = %q, so it isn't stable", got, again)
		}
	}
}

func TestDomains(t *testing.T) {
	label := strings.Repeat("a", 60)
	tests := []struct {
		in   string
		want []string
	}{
		{"a@shop.example", []string{"shop.example"}},
		{"a@mail.shop.example", []string{"mail.shop.example", "shop.example"}},
		{"a@x.shop.co.nz", []string{"x.shop.co.nz", "shop.co.nz"}},
		{"a@1.2.shop.co.nz", []string{"1.2.shop.co.nz", "2.shop.co.nz", "shop.co.nz"}},
		{`"b@shop.co.nz"@MAIL.Shop.example`, []string{"mail.shop.example", "shop.example"}},
		{"a@x.bücher.example", []string{"x.xn--bcher-kva.example", "xn--bcher-kva.example"}},

		// Where anybody can have a name, the owner of one isn't the owner of another.
		{"a@mail.someone.github.io", []string{"mail.someone.github.io", "someone.github.io"}},
		{"a@x.shop.公司.cn", []string{"x.shop.xn--55qx5d.cn", "shop.xn--55qx5d.cn"}},
		{"a@x.shop.anything.ck", []string{"x.shop.anything.ck", "shop.anything.ck"}}, // *.ck is in the list
		{"a@x.www.ck", []string{"x.www.ck", "www.ck"}},                               // and !www.ck

		// Nothing above these has the same owner.
		{"a@github.io", []string{"github.io"}},
		{"a@co.nz", []string{"co.nz"}},
		{"a@com", []string{"com"}},
		{"a@localhost", []string{"localhost"}},

		// These aren't names in DNS.
		{"a@[192.0.2.1]", nil},
		{"a@[ipv6:2001:db8::1]", nil},
		{"a@192.0.2.1", nil},
		{"a@shop.example.", nil},
		{"a@.shop.example", nil},
		{"a@mail..shop.example", nil},
		{"a@.", nil},
		{"a@foo\uff20bar.公司.cn", nil}, // it has no ASCII form, and the list has only those
		{"a@" + strings.Repeat(label+".", 4) + "a.example", []string{
			strings.Repeat(label+".", 4) + "a.example", strings.Repeat(label+".", 3) + "a.example",
			strings.Repeat(label+".", 2) + "a.example", label + ".a.example", "a.example",
		}}, // 253 characters
		{"a@" + strings.Repeat(label+".", 4) + "aa.example", nil},
	}
	for _, tt := range tests {
		value, ok := NormalAddress(tt.in)
		if !ok {
			t.Errorf("%q isn't an address", tt.in)
		}
		if got := (Address{Value: value}).Domains(); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("the domains of %q are %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := (Address{}).Domains(); got != nil {
		t.Errorf("no address has the domains %q", got)
	}
}

func TestAddresses(t *testing.T) {
	a, b := Address{"", "a@example.com"}, Address{"", "b@example.com"}
	tests := []struct {
		name, value string
		want        []Address
		lossy       bool
	}{
		{"one", "alice@example.com", []Address{{"", "alice@example.com"}}, false},
		{"with a name", "Alice <alice@example.com>", alice, false},
		{"quoted name", `"Alice Smith" <alice@example.com>`, []Address{{"Alice Smith", "alice@example.com"}}, false},
		{"several", "Alice <alice@example.com>, Bob <bob@example.com>", []Address{alice[0], bob[0]}, false},
		{"empty", "", nil, false},
		{"group", "Team: a@example.com, B <b@example.com>;, c@example.com",
			[]Address{a, {"B", "b@example.com"}, {"", "c@example.com"}}, false},
		{"empty group", "undisclosed-recipients:;", nil, false},
		{"name in a comment", "a@example.com (Alice)", []Address{{"Alice", "a@example.com"}}, false},
		{"empty entries", "a@example.com,, b@example.com,", []Address{a, b}, false},
		{"folded", "a@example.com,\r\n\tb@example.com", []Address{a, b}, false},
		{"normalised", "A@EXAMPLE.com", []Address{a}, false},
		{"quoted local part", `"a b"@example.com`, []Address{{"", `"a b"@example.com`}}, false},

		{"encoded name", "=?utf-8?Q?Andr=C3=A9?= Smith <a@example.com>", []Address{{"André Smith", "a@example.com"}}, false},
		{"encoded name in quotes", `"=?utf-8?Q?Andr=C3=A9?=" <a@example.com>`, []Address{{"André", "a@example.com"}}, false},
		{"unknown charset", "=?x-unknown?Q?Al=E9?= <a@example.com>, b@example.com", []Address{{"Alé", "a@example.com"}, b}, true},
		{"raw windows-1252", "Andr\xe9 <a@example.com>", []Address{{"André", "a@example.com"}}, true},
		{"an address in a word", "=?utf-8?Q?x=40example.org=2C_=3Cy=40example.org=3E=2C?= <a@example.com>",
			[]Address{{"x@example.org, <y@example.org>,", "a@example.com"}}, false},
		{"only an address in a word", "=?utf-8?Q?x=40example.org?=", nil, true},
		{"an address in a word, in a bad list", "=?utf-8?Q?=3Cx=40example.org=3E?= <a@example.com>, bad",
			[]Address{{"<x@example.org>", "a@example.com"}}, true},

		{"one bad entry", "a@example.com, rubbish, b@example.com", []Address{a, b}, true},
		{"special in a name", "Alice [Acme] <a@example.com>, b@example.com", []Address{{"Alice [Acme]", "a@example.com"}, b}, true},
		{"address as the name", "b@example.com <a@example.com>", []Address{{"b@example.com", "a@example.com"}}, true},
		{"open quote", `"Alice <a@example.com>, b@example.com`, []Address{{"Alice", "a@example.com"}, b}, true},
		{"comma in quotes", `"Smith, A" <a@example.com>, bad`, []Address{{"Smith, A", "a@example.com"}}, true},
		{"semicolons", "a@example.com; b@example.com", []Address{a, b}, true},
		{"name without brackets", "Alice a@example.com", []Address{a}, true},
		{"group with a bad entry", "Team: a@example.com, bad;", []Address{a}, true},
		{"double brackets", "<<a@example.com>>", []Address{a}, true},
		{"empty brackets", "Mailer <>", nil, true},
		{"open comment", "a@example.com (Alice, b@example.com", []Address{a, b}, true},
		{"dots", "a..b@example.com", []Address{{"", "a..b@example.com"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, "To: "+tt.value+"\r\n\r\n")
			if !reflect.DeepEqual(h.To, tt.want) || h.Lossy != tt.lossy {
				t.Errorf("got %q, Lossy %v, want %q", h.To, h.Lossy, tt.want)
			}
		})
	}

	h := parse(t, "To: a@example.com\r\nCC: b@example.com\r\nto: b@example.com\r\ncc: a@example.com\r\n\r\n")
	if !reflect.DeepEqual(h.To, []Address{a, b}) || !reflect.DeepEqual(h.Cc, []Address{b, a}) {
		t.Errorf("several headers give %+v", h)
	}
}

func TestSoleFrom(t *testing.T) {
	const good = "From: Alice <alice@example.com>\r\n"
	tests := []struct {
		name, block string
		want        bool
	}{
		{"good", good, true},
		{"space before the colon", "From : alice@example.com\r\n", true},
		{"folded", "From: Alice\r\n <alice@example.com>\r\n", true},
		{"address as a quoted name", `From: "alice@example.com" <alice@example.com>` + "\r\n", true},
		{"other lossy headers", good + "Date: never\r\nTo: ,bad\r\n", true},
		{"UTF-8 name", "From: André <alice@example.com>\r\n", true},

		{"none", "To: alice@example.com\r\n", false},
		{"empty", "From:\r\n", false},
		{"two", good + good, false},
		{"two, in another case", good + "FROM: x@example.org\r\n", false},
		{"two, with a space", good + "From : x@example.org\r\n", false},
		{"two, with a tab", good + "From\t: x@example.org\r\n", false},
		{"one empty", good + "From:\r\n", false},
		{"two addresses", "From: alice@example.com, x@example.org\r\n", false},
		{"group", "From: Team: alice@example.com;\r\n", false},
		{"salvaged", "From: x@example.org <alice@example.com>\r\n", false},
		{"brackets in a quoted name", `From: "<x@example.org>" <alice@example.com>` + "\r\n", false},
		{"brackets in a comment", "From: Al (<x@example.org>) <alice@example.com>\r\n", false},
		{"brackets in a word", "From: =?utf-8?Q?=3Cx=40example.org=3E?= <alice@example.com>\r\n", false},
		{"not ASCII", "From: alice@example\u212a.com\r\n", false},
		{"not UTF-8", "From: \xff <alice@example.com>\r\n", false},
		{"NUL", "From: alice@example.com\x00\r\n", false},
		{"no colon", good + "From x@example.org\r\n", false},
		{"bad name", good + "From\x00: x@example.org\r\n", false},
		{"continues nothing", " From: x@example.org\r\n" + good, false},
		{"mbox", "From x@example.org Sat Jan 20 10:00:00 2024\r\n" + good, false},
		{"bare CR", "Subject: a\rFrom: x@example.org\r\n" + good, false},
		{"CR before the end of the line", "Subject: a\r\r\n" + good, false},
		{"mixed line endings", "Received: x\r\nSubject: a\n" + good, false},
		{"another end of the block", "Received: x\r\n" + good + "\nX: y\r\nFrom: x@example.org\r\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parse(t, tt.block+"\r\n").SoleFrom()
			if ok != tt.want || ok != (got.Value == "alice@example.com") {
				t.Errorf("got %q, %v", got, ok)
			}
		})
	}
}

func TestNamesAreDecodedOnce(t *testing.T) {
	for in, want := range map[string]string{
		`=?utf-8?Q?=3D=3Futf-8=3FQ=3FAlice=3F=3D?= <a@example.com>`:   "=?utf-8?Q?Alice?=",
		`"=?utf-8?Q?=3D=3Futf-8=3FQ=3FAlice=3F=3D?=" <a@example.com>`: "=?utf-8?Q?Alice?=",
		`=?utf-8?Q?Al?= =?utf-8?Q?ice?= Smith <a@example.com>`:        "Alice Smith",
		`"=?utf-8?Q?Al=C3=AFce?=" <a@example.com>`:                    "Alïce",
	} {
		got := newDecoder().addresses(in)
		if len(got) != 1 || got[0] != (Address{Name: want, Value: "a@example.com"}) {
			t.Errorf("addresses(%q) = %+v, want the name %q", in, got, want)
		}
	}
}

func TestSalvageLeavesComments(t *testing.T) {
	for in, want := range map[string]string{
		`a@example.com (old contact, b@example.com), invalid`:          "a@example.com",
		`a@example.com (old (very; b@example.com), c@example.com), no`: "a@example.com",
		`no such (b@example.com), a@example.com`:                       "a@example.com",
		`no such (was <b@example.com>) <a@example.com>`:                "a@example.com",
		`a@example.com (\), b@example.com), no`:                        "a@example.com",
		`"Smith (Al" <a@example.com>, no, b@example.com (x)`:           "a@example.com b@example.com",
		`Al :( <a@example.com>, b@example.com`:                         "a@example.com b@example.com",
		`"Al <a@example.com>, b@example.com`:                           "a@example.com b@example.com",
		`"Al, Smith" x: <a@example.com>, b@example.com`:                "a@example.com b@example.com",
	} {
		var got []string
		for _, a := range newDecoder().addresses(in) {
			got = append(got, a.Value)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("addresses(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHidingCharacterInAnAddress(t *testing.T) {
	for _, in := range []string{"a\uE000?@example.com", "a\uE000\uE000?@example.com", "a\uE000=?@example.com"} {
		d := newDecoder()
		got := d.addresses(in)
		if len(got) != 1 || got[0].Value != in {
			t.Errorf("addresses(%q) = %+v, want it unchanged", in, got)
		}
		if d.unambiguous(in) {
			t.Errorf("unambiguous(%q) = true, want false", in)
		}
	}
}

func TestQuotesInALocalPart(t *testing.T) {
	for in, want := range map[string]string{
		`"\"alice\""@example.com`:      `"\"alice\""@example.com`,
		`"alice"@example.com`:          `alice@example.com`,
		`Al <"al ice"@example.com>`:    `"al ice"@example.com`,
		`Al <"a\\b"@example.com>`:      `"a\\b"@example.com`,
		`Al, <"alice"@example.com>, x`: `alice@example.com`, // salvaged
	} {
		got := newDecoder().addresses(in)
		if len(got) != 1 || got[0].Value != want {
			t.Errorf("addresses(%q) = %+v, want %q", in, got, want)
		}
	}
}
