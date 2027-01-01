package message

import (
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"
	"github.com/jarrod-lowe/jmail-core/typekit/fakecore"
)

var received = time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)

func delivery() Delivery {
	return Delivery{ID: "ses-1", ReceivedAt: received, Verdicts: Verdicts{SPF: "PASS", DKIM: "PASS", DMARC: "PASS", Spam: "PASS", Virus: "PASS"}}
}

const ordinary = "Message-ID: <1@example.com>\r\n" +
	"From: =?utf-8?Q?Ren=C3=A9e?= <Renee@Example.com>\r\n" +
	"Sender: office@example.com\r\n" +
	"Reply-To: Replies <replies@example.com>\r\n" +
	"To: me@example.org, Bob <bob@example.org>\r\n" +
	"Cc: carol@example.org\r\n" +
	"Subject: Lunch\r\n" +
	"Date: Wed, 30 Dec 2026 12:00:00 +1300\r\n" +
	"In-Reply-To: <0@example.com>\r\n" +
	"References: <a@example.com> <0@example.com>\r\n" +
	"List-Id: The lunch club <lunch.example.com>\r\n" +
	"List-Unsubscribe: <https://example.com/u/1>, <mailto:u@example.com>, <ftp://example.com>\r\n" +
	"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
	"\r\nHello\r\n"

// build makes the message of an email for me@example.org, and checks that core would take it.
func build(t testing.TB, d Delivery, raw string) typekit.Message {
	t.Helper()
	e, err := Read(d, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.Message([]string{"me@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, m)
	return m
}

// check does what typekit does before it sends anything.
func check(t testing.TB, m typekit.Message) {
	t.Helper()
	e, c := m.Envelope, m.Content
	e.ContractVersion, c.ContractVersion = contract.Version, contract.Version
	e.Content = contract.ContentRef{File: "content", SHA256: strings.Repeat("0", 64)}
	for _, f := range m.Files {
		e.Files = append(e.Files, contract.File{ID: f.ID, Role: f.Role, Name: f.Name})
	}
	if err := e.Validate(); err != nil {
		t.Errorf("the envelope: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("content.json: %v", err)
	}
	checkDetail(t, c.Detail)
}

func TestOrdinaryEmail(t *testing.T) {
	d := delivery()
	d.CanaryID = "canary-1"
	m := build(t, d, ordinary)

	person := func(role contract.Role, name, address string) contract.Participant {
		return contract.Participant{Role: role, Name: name, Address: contract.Address{Kind: "email", Value: address}}
	}
	from := person(contract.RoleFrom, "Renée", "renee@example.com")
	from.Domains = []string{"example.com"}
	want := contract.Envelope{
		DedupeKey: m.Envelope.DedupeKey, DeliveryID: "ses-1", Direction: contract.DirectionIn, SortAt: received,
		SenderVerified: contract.VerifiedYes, Title: "Lunch", Preview: "Hello",
		Participants: []contract.Participant{
			from, person(contract.RoleTo, "", "me@example.org"),
			person(contract.RoleTo, "Bob", "bob@example.org"), person(contract.RoleCc, "", "carol@example.org"),
		},
		DeliveredTo: []string{"me@example.org"},
		Threading: contract.Threading{
			Own: "id:1@example.com", Joins: []string{"id:0@example.com", "id:a@example.com"},
			Weak: &contract.Weak{Key: "subject:lunch", WithinDays: 30, SharedParticipant: true},
		},
		SenderKind: contract.SenderBulk,
		Variables:  map[string]any{"suspect": false, "automatic": false, "scan": "clean", "list": "lunch.example.com"},
		Hints:      contract.Hints{Canary: "canary-1"},
	}
	if !reflect.DeepEqual(m.Envelope, want) {
		t.Errorf("the envelope is %+v, want %+v", m.Envelope, want)
	}
	if len(m.Files) != 1 || m.Files[0].ID != "raw" || m.Files[0].Role != contract.FileRaw ||
		m.Files[0].MediaType != "message/rfc822" || string(m.Files[0].Data) != ordinary {
		t.Error("the only file is not the raw email")
	}
	if m.Content.Text.Subject != "Lunch" || m.Content.DetailSchema != "email/1" {
		t.Errorf("content.json is %+v", m.Content)
	}

	var detail Detail
	if err := json.Unmarshal(m.Content.Detail, &detail); err != nil {
		t.Fatal(err)
	}
	sent := received.Add(-time.Hour)
	wantDetail := Detail{
		MessageID: "1@example.com", InReplyTo: []string{"0@example.com"}, References: []string{"a@example.com", "0@example.com"},
		Date: &sent, Sender: []Address{{Value: "office@example.com"}}, ReplyTo: []Address{{"replies@example.com", "Replies"}},
		ListID:      "lunch.example.com",
		Unsubscribe: &Unsubscribe{Links: []string{"https://example.com/u/1", "mailto:u@example.com"}, OneClick: true},
		Verdicts:    d.Verdicts,
	}
	if !reflect.DeepEqual(detail, wantDetail) {
		t.Errorf("detail is %+v, want %+v", detail, wantDetail)
	}
}

func TestVerdicts(t *testing.T) {
	forged := delivery()
	forged.Verdicts.DMARC, forged.Verdicts.DMARCPolicy = "FAIL", "reject"
	m := build(t, forged, ordinary)
	if m.Envelope.SenderVerified != contract.VerifiedNo || m.Envelope.Variables["suspect"] != true {
		t.Errorf("a forged email has %v and %v", m.Envelope.SenderVerified, m.Envelope.Variables)
	}
	unknown := delivery()
	unknown.Verdicts.Virus = ""
	if _, err := Read(unknown, []byte(ordinary)); err == nil {
		t.Error("an email with no verdict on viruses is taken")
	}
}

func TestVariables(t *testing.T) {
	for name, tc := range map[string]struct {
		header      string
		spam, virus string
		scan        string
		list        any // nil if there is none
	}{
		"nothing to say":      {"", "PASS", "PASS", "clean", nil},
		"SES couldn't tell":   {"", "GRAY", "PASS", "unsure", nil},
		"a check didn't work": {"", "PASS", "PROCESSING_FAILED", "unchecked", nil},
		"spam":                {"", "FAIL", "PASS", "spam", nil},
		"a virus":             {"", "FAIL", "FAIL", "virus", nil},
		"a list":              {"List-Id: The club <Club.Shop.Example>\r\n", "PASS", "PASS", "clean", "Club.Shop.Example"},
		"a list, bare":        {"List-Id: club.shop.example\r\n", "PASS", "PASS", "clean", "club.shop.example"},
		"an empty list":       {"List-Id:\r\n", "PASS", "PASS", "clean", nil},
		"the longest list":    {"List-Id: <" + strings.Repeat("a", 500) + ">\r\n", "PASS", "PASS", "clean", strings.Repeat("a", 500)},
		"too long a list":     {"List-Id: <" + strings.Repeat("a", 501) + ">\r\n", "PASS", "PASS", "clean", nil}, // and not a part of it
	} {
		t.Run(name, func(t *testing.T) {
			d := delivery()
			d.Verdicts.Spam, d.Verdicts.Virus = tc.spam, tc.virus
			got := build(t, d, tc.header+"From: a@example.com\r\n\r\nHello\r\n").Envelope.Variables
			if list, has := got["list"]; got["scan"] != tc.scan || list != tc.list || has != (tc.list != nil) {
				t.Errorf("it has %v", got)
			}
		})
	}
}

// What can't be parsed is stored too, with whatever could be read.
func TestBadEmails(t *testing.T) {
	for name, tc := range map[string]struct {
		raw   string
		hints contract.Hints
	}{
		"nothing":                {"", contract.Hints{}},
		"not an email":           {"\x00\xff\xfe\r\r\n\x80 no header here", contract.Hints{Lossy: true}},
		"no blank line":          {"Subject: Lunch", contract.Hints{}},
		"a long header":          {"X: " + strings.Repeat("x", 300_000) + "\r\n\r\nHello", contract.Hints{Truncated: true}},
		"a long subject":         {"Subject: " + strings.Repeat("ā", 1001) + "\r\n\r\n", contract.Hints{Truncated: true}},
		"a long name":            {"From: " + strings.Repeat("a", 501) + " <a@example.com>\r\n\r\n", contract.Hints{Truncated: true}},
		"a long address":         {"From: " + strings.Repeat("a", 1000) + "@example.com\r\n\r\n", contract.Hints{Truncated: true}},
		"a long Message-ID":      {"Message-ID: <" + strings.Repeat("a", 1001) + ">\r\n\r\n", contract.Hints{Truncated: true}},
		"a long link":            {"List-Unsubscribe: <https://" + strings.Repeat("a", 2048) + ">\r\n\r\n", contract.Hints{Truncated: true}},
		"a date that is no date": {"Date: soon\r\n\r\n", contract.Hints{Lossy: true}},
	} {
		t.Run(name, func(t *testing.T) {
			m := build(t, delivery(), tc.raw)
			if m.Envelope.Hints != tc.hints {
				t.Errorf("the hints are %+v, want %+v", m.Envelope.Hints, tc.hints)
			}
			if string(m.Files[0].Data) != tc.raw {
				t.Error("the raw email was changed")
			}
		})
	}
}

func TestCutsKeepWhatTheyCan(t *testing.T) {
	m := build(t, delivery(), "Subject: "+strings.Repeat("ā", 1001)+"\r\nFrom: "+strings.Repeat("n", 501)+" <a@example.com>\r\n\r\n")
	if title := m.Envelope.Title; title != strings.Repeat("ā", 1000) {
		t.Errorf("the title has %d characters", utf8.RuneCountInString(title))
	}
	if from := m.Envelope.Participants[0]; from.Name != strings.Repeat("n", 500) || from.Address.Value != "a@example.com" {
		t.Errorf("the sender is %+v", from)
	}
}

// A stranger writes the domains, and core would refuse the whole email if they broke its contract. build checks that.
func TestDomainsOfTheSender(t *testing.T) {
	for name, tc := range map[string]struct {
		domain string
		want   int // how many domains
	}{
		"ordinary":           {"mail.shop.co.nz", 2},
		"the most labels":    {strings.Repeat("a.", 125) + "nz", 125},
		"the longest":        {strings.Repeat("a.", 125) + "com", 125},
		"too long":           {strings.Repeat("a.", 126) + "com", 0},
		"far too long":       {strings.Repeat("a.", 450) + "com", 0},
		"not ASCII":          {strings.Repeat("ā.", 100) + "\uff20.com", 0},
		"only dots":          {"...", 0},
		"a literal":          {"[192.0.2.1]", 0},
		"one label":          {"localhost", 1},
		"a public suffix":    {"github.io", 1},
		"not a name for DNS": {"!$%.-_-.*", 2},
	} {
		t.Run(name, func(t *testing.T) {
			m := build(t, delivery(), "From: a@"+tc.domain+"\r\nTo: b@mail.shop.example\r\nCc: c@mail.shop.example\r\n\r\n")
			people := m.Envelope.Participants
			if len(people) != 3 || people[0].Role != contract.RoleFrom {
				t.Fatalf("the participants are %+v", people)
			}
			if got := people[0].Domains; len(got) != tc.want {
				t.Errorf("there are %d domains, want %d: %q", len(got), tc.want, got)
			}
			if people[1].Domains != nil || people[2].Domains != nil {
				t.Errorf("a recipient has domains: %+v", people[1:])
			}
		})
	}
}

// Many senders with many domains each would make more than an envelope takes.
func TestManySendersWithManyDomains(t *testing.T) {
	m := build(t, delivery(), "From: a@example.com"+strings.Repeat(",\r\n a@"+strings.Repeat("a.", 125)+"nz", 900)+"\r\n\r\n")
	if n := len(m.Envelope.Participants); n < 2 || n >= 900 || !m.Envelope.Hints.Truncated {
		t.Errorf("%d participants are left, and truncated is %v", n, m.Envelope.Hints.Truncated)
	}
}

func TestManyReferences(t *testing.T) {
	var ids strings.Builder
	for i := range 60 {
		fmt.Fprintf(&ids, "\r\n <%d@example.com>", i)
	}
	m := build(t, delivery(), "References:"+ids.String()+"\r\n\r\n")
	var d Detail
	if err := json.Unmarshal(m.Content.Detail, &d); err != nil {
		t.Fatal(err)
	}
	if n := len(d.References); n != 50 || d.References[0] != "0@example.com" || d.References[1] != "11@example.com" || d.References[49] != "59@example.com" {
		t.Errorf("%d references are left: %q", n, d.References)
	}
	if !m.Envelope.Hints.Truncated {
		t.Error("it isn't marked as truncated")
	}
}

func TestManyParticipants(t *testing.T) {
	var to strings.Builder
	for i := range 1200 {
		fmt.Fprintf(&to, "%d@example.com,\r\n ", i)
	}
	m := build(t, delivery(), "To: "+to.String()+"last@example.com\r\nFrom: a@example.com\r\n\r\n")
	people := m.Envelope.Participants
	if len(people) != 1000 || people[0].Role != contract.RoleFrom || !m.Envelope.Hints.Truncated {
		t.Errorf("there are %d participants, the first is %s, and truncated is %v", len(people), people[0].Role, m.Envelope.Hints.Truncated)
	}
}

// A header can hardly say as much as an envelope takes, so this makes one that isn't from a header.
func TestEnvelopeIsKeptUnderTheLimit(t *testing.T) {
	person := contract.Participant{Role: contract.RoleTo, Name: strings.Repeat("字", 500), Address: contract.Address{Kind: Kind, Value: strings.Repeat("字", 1000)}}
	e := Email{typekit.Message{
		Envelope: contract.Envelope{DedupeKey: "k", DeliveryID: "d", Direction: contract.DirectionIn, SortAt: received,
			SenderVerified: contract.VerifiedUnknown, Participants: slices.Repeat([]contract.Participant{person}, 1000)},
		Content: contract.Content{Detail: []byte(`{"verdicts":{"spf":"x","dkim":"x","dmarc":"x","spam":"x","virus":"x"}}`), DetailSchema: DetailSchema},
	}}
	m, err := e.Message(slices.Repeat([]string{strings.Repeat("字", 1000)}, 101))
	if err != nil {
		t.Fatal(err)
	}
	check(t, m)
	if n := len(m.Envelope.Participants); n < 100 || n > 220 || !m.Envelope.Hints.Truncated || len(m.Envelope.DeliveredTo) != 100 {
		t.Errorf("%d participants and %d addresses are left, truncated %v", n, len(m.Envelope.DeliveredTo), m.Envelope.Hints.Truncated)
	}
	if len(e.message.Envelope.Participants) != 1000 {
		t.Error("the message for one account changed the email")
	}
}

func TestDedupeKey(t *testing.T) {
	key := func(raw string) string { return build(t, delivery(), raw).Envelope.DedupeKey }
	first := key(ordinary)
	if again := key("Received: by another way\r\n" + ordinary); again != first {
		t.Error("the same email by another way has another key")
	}
	if len(first) != 64 {
		t.Errorf("the key is %q", first)
	}
	for name, other := range map[string]string{
		"Message-ID": strings.Replace(ordinary, "<1@", "<2@", 1),
		"From":       strings.Replace(ordinary, "Renee@", "eve@", 1),
		"Subject":    strings.Replace(ordinary, "Lunch", "Dinner", 1),
		"Date":       strings.Replace(ordinary, "12:00", "12:01", 1),
		"body":       ordinary + ".",
	} {
		if key(other) == first {
			t.Errorf("another %s gives the same key", name)
		}
	}

	suspect := delivery()
	suspect.Verdicts.Spam = "FAIL"
	if build(t, suspect, ordinary).Envelope.DedupeKey == first {
		t.Error("a suspect copy has the key of the real one")
	}

	// Without a Message-ID the whole email counts, and so if the header was not all read.
	for _, raw := range []string{
		"Subject: Lunch\r\n\r\nHello",
		"Message-ID: <1@example.com>\r\nX: " + strings.Repeat("x", 300_000) + "\r\n\r\nHello",
	} {
		whole := key(raw)
		if key(raw) != whole || whole == key("Received: by another way\r\n"+raw) {
			t.Errorf("the key isn't that of the whole email: %.20q", raw)
		}
	}
}

// A key that changes would store every email that is sent again a second time. If this fails, that is what the change does.
func TestDedupeKeyNeverChanges(t *testing.T) {
	for raw, want := range map[string]string{
		"Message-ID: <1@example.com>\r\nFrom: a@example.com\r\nSubject: Lunch\r\nDate: Wed, 30 Dec 2026 12:00:00 +1300\r\n\r\nHello": "ef2df0387bbd6966e818fa54cd6b0435d41de0e66cdb1aa7c2f7faed0a689468",
		"Subject: Lunch\r\n\r\nHello": "831170ca469779b03b7178b712b94618ee66d48f61b7381e67bd36b5548fa258",
	} {
		if got := build(t, delivery(), raw).Envelope.DedupeKey; got != want {
			t.Errorf("the key is %s, want %s", got, want)
		}
	}
}

// register gives a client for a core that knows emails, and has account1.
func register(t testing.TB, core *fakecore.Core) *typekit.Client {
	t.Helper()
	core.AddAccount("account1")
	client, err := typekit.New(core.URL, Kind, core.Config())
	if err != nil {
		t.Fatal(err)
	}
	err = client.Register(t.Context(), contract.Manifest{
		Type: Kind, ContractVersion: contract.Version, Icon: contract.IconEnvelope, Tone: contract.TonePlain, Audience: contract.AudienceParticipants,
		Words: map[string]map[string]string{"en": {"name": "Email", "count": "{count, plural, one {# email} other {# emails}}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// Core's stand-in takes it, whole.
func TestCoreTakesIt(t *testing.T) {
	core := fakecore.New(t)
	client := register(t, core)
	if _, err := client.Store(t.Context(), "account1", build(t, delivery(), ordinary)); err != nil {
		t.Fatal(err)
	}
	if got := core.Messages(); len(got) != 1 || string(got[0].Files["raw"].Data) != ordinary {
		t.Error("core doesn't have the raw email")
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(ordinary))
	f.Add([]byte("From: \xff <a@b>, =?utf-8?Q?=00=ff?= <\"a b\"@c>\nMessage-ID: x y\nList-Id: <>\nDate: 1 Jan 0001 00:00 +2300\nReply-To: <a@b>\n\nx"))
	f.Add([]byte("List-Unsubscribe: <HTTP:>, <mailto:\xe9>\nReferences: <\x80> <<>> <a\nSender: \n\n"))
	f.Add([]byte("From: no-reply.2@Yahoo.co.nz\nAuto-Submitted: ((a) \"b;) no ; c=(\nPrecedence: (\\)) bulk\n\n"))
	f.Add([]byte(withFiles))
	f.Fuzz(func(t *testing.T, raw []byte) {
		build(t, delivery(), string(raw))
	})
}
