package receive

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"
	"github.com/jarrod-lowe/jmail-core/typekit/fakecore"

	"github.com/jarrod-lowe/jmail-email/internal/message"
	"github.com/jarrod-lowe/jmail-email/internal/rawemail"
	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

func TestManifest(t *testing.T) {
	m, err := contract.ParseManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != kind || !slices.Equal(m.AddressKinds, []string{kind}) || m.DetailSchema != message.DetailSchema {
		t.Errorf("the manifest is for %q, with addresses of %q and the detail %q", m.Type, m.AddressKinds, m.DetailSchema)
	}
}

// The manifest lists what emails can say, and no more. Core drops any other.
func TestManifestHasTheVariables(t *testing.T) {
	var listed struct {
		Variables []struct {
			Key    string   `json:"key"`
			Kind   string   `json:"kind"`
			Values []string `json:"values"`
		} `json:"variables"`
	}
	if err := json.Unmarshal(manifest, &listed); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{} // what each can be, or nothing for any text
	for _, v := range listed.Variables {
		if (v.Kind == "choice") != (len(v.Values) > 0) || v.Kind != "choice" && v.Kind != "text" {
			t.Errorf("%s is a %q of %q", v.Key, v.Kind, v.Values)
		}
		want[v.Key] = slices.Sorted(slices.Values(v.Values))
	}

	said := map[string]map[string]bool{}
	results := []string{"PASS", "GRAY", "FAIL", "PROCESSING_FAILED"} // all that SES has
	for _, spam := range results {
		for _, virus := range results {
			email, err := message.Read(message.Delivery{
				ID: "1", ReceivedAt: time.Now(), Verdicts: message.Verdicts{DMARC: "PASS", Spam: spam, Virus: virus},
			}, []byte("List-Id: <club.example>\r\n\r\nHello\r\n"))
			if err != nil {
				t.Fatal(err)
			}
			m, err := email.Message([]string{"me@example.com"})
			if err != nil {
				t.Fatal(err)
			}
			for key, value := range m.Envelope.Variables {
				if key == contract.VariableSuspect || key == contract.VariableAutomatic { // every type has these
					continue
				}
				text, ok := value.(string)
				if !ok {
					t.Fatalf("%s is a %T", key, value)
				}
				if said[key] == nil {
					said[key] = map[string]bool{}
				}
				if want[key] != nil {
					said[key][text] = true
				}
			}
		}
	}
	got := map[string][]string{}
	for key, values := range said {
		got[key] = slices.Sorted(maps.Keys(values))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("emails say %q, and the manifest has %q", got, want)
	}
}

func TestRegisters(t *testing.T) {
	core := fakecore.New(t)
	client, err := typekit.New(core.URL, kind, core.Config())
	if err != nil {
		t.Fatal(err)
	}
	log := logged(t)
	core.Fail(typekit.CallRegister, http.StatusBadRequest)
	if err := register(t.Context(), client); err != nil {
		t.Errorf("a manifest that core refuses stops the function: %v", err)
	}
	if !strings.Contains(log.String(), "core didn't take the manifest") {
		t.Error("the refusal isn't logged")
	}
	if err := register(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	if _, ok := core.Manifest(kind); !ok {
		t.Error("core doesn't know emails")
	}
}

// If core never answers, the function starts all the same, within AWS's 10 seconds.
func TestSlowRegistration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, err := typekit.New("https://core.example", kind, aws.Config{
			Region: "ap-southeast-2", Credentials: slowCredentials{},
		})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := register(t.Context(), client); err != nil {
			t.Error(err)
		}
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("it took %v", took)
		}
	})
}

type stored struct {
	account     string
	deliveredTo []string
	raw         string
}

func messages(core *fakecore.Core) []stored {
	var all []stored
	for _, m := range core.Messages() {
		all = append(all, stored{m.Account, m.DeliveredTo, string(m.Files["raw"].Data)})
	}
	return all
}

func TestStores(t *testing.T) {
	h, core, unrouted := newHandler(t)
	log := logged(t)
	claim(core, "account1", "me@example.com")
	claim(core, "account2", "*@other.example")
	m := newMessage(t, "me+shop@example.com", "nobody@madeup.example", "me@example.com", "you@other.example")

	for try := range 2 { // as a message can come twice
		if err := h.Received(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		if len(unrouted.sent) != try+1 {
			t.Errorf("%d messages were sent to unrouted", len(unrouted.sent))
		}
	}
	want := []stored{
		{"account1", []string{"me+shop@example.com", "me@example.com"}, rawEmail},
		{"account2", []string{"you@other.example"}, rawEmail},
	}
	if got := messages(core); !reflect.DeepEqual(got, want) {
		t.Errorf("core has %+v, want %+v", got, want)
	}
	if got := decode(t, unrouted.sent[0]).Recipients; !slices.Equal(got, []string{"nobody@madeup.example"}) {
		t.Errorf("unrouted got %q", got)
	}
	if !strings.Contains(log.String(), `"msg":"stored the email","queue":"received","message_id":"m1","correlation_id":"made-up-message-1"`) {
		t.Errorf("the log can't be followed by SES's message ID: %s", log)
	}
	for _, secret := range []string{"account1", "example", "ecret"} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("the log has %q", secret)
		}
	}

	e := core.Messages()[0].Envelope
	if e.DeliveryID != "made-up-message-1" || !e.SortAt.Equal(time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)) || e.Hints.Canary != "canary-1" ||
		e.SenderVerified != contract.VerifiedNo || e.Variables["suspect"] != true { // DMARC failed, and the policy is quarantine
		t.Errorf("the event didn't reach the envelope: %+v", e)
	}
}

func TestStoresWithoutUnownedRecipients(t *testing.T) {
	h, core, unrouted := newHandler(t)
	claim(core, "account1", "me@example.com")
	if err := h.Received(t.Context(), newMessage(t, "me@example.com")); err != nil {
		t.Fatal(err)
	}
	if len(core.Messages()) != 1 || len(unrouted.sent) != 0 {
		t.Errorf("%d are stored, and %d were sent to unrouted", len(core.Messages()), len(unrouted.sent))
	}
}

// Whoever has claimed an address since then gets the email. It isn't done while another is nobody's.
func TestUnroutedStores(t *testing.T) {
	h, core, unrouted := newHandler(t)
	m := newMessage(t, "me@example.com", "nobody@madeup.example")
	claim(core, "account1", "me@example.com")
	if err := h.Unrouted(t.Context(), m); !errors.Is(err, errNobody) {
		t.Errorf("got the error %v, want %v", err, errNobody)
	}
	claim(core, "account2", "nobody@madeup.example")
	if err := h.Unrouted(t.Context(), m); err != nil {
		t.Error(err)
	}
	if got := messages(core); len(got) != 2 || len(unrouted.sent) != 0 {
		t.Errorf("core has %+v, and %d were sent to unrouted", got, len(unrouted.sent))
	}
}

// An account that core can't store for keeps the email from nobody else, and from unrouted until it works.
func TestOneAccountFails(t *testing.T) {
	h, core, unrouted := newHandler(t)
	claim(core, "account1", "me@example.com")
	claim(core, "account2", "you@example.com")
	m := newMessage(t, "me@example.com", "you@example.com", "nobody@madeup.example")
	core.Fail(typekit.CallPrepare, http.StatusForbidden)

	err := h.Received(t.Context(), m)
	if e, ok := errors.AsType[*typekit.Error](err); !ok || e.Status != http.StatusForbidden {
		t.Errorf("got the error %v, want typekit's own", err)
	}
	if got := messages(core); len(got) != 1 || got[0].account != "account2" || len(unrouted.sent) != 0 {
		t.Errorf("core has %+v, and %d were sent to unrouted", got, len(unrouted.sent))
	}
	if err := h.Received(t.Context(), m); err != nil {
		t.Error(err)
	}
	if got := messages(core); len(got) != 2 || len(unrouted.sent) != 1 {
		t.Errorf("core has %+v, and %d were sent to unrouted", got, len(unrouted.sent))
	}
}

func TestMissingEmailFails(t *testing.T) {
	h, core, unrouted := newHandler(t)
	claim(core, "account1", "me@example.com")
	h.emails = &fakeEmails{t: t, fail: rawemail.ErrMissing}
	for _, handle := range []func(context.Context, queue.Message[Delivery]) error{h.Received, h.Unrouted} {
		if err := handle(t.Context(), newMessage(t, "me@example.com", "nobody@madeup.example")); !errors.Is(err, rawemail.ErrMissing) {
			t.Errorf("got the error %v", err)
		}
	}
	if len(core.Messages()) != 0 || len(unrouted.sent) != 0 {
		t.Error("something was stored or sent")
	}
}

// After a wipe core doesn't know emails any more, though the function has registered them.
func TestStoresAfterAWipe(t *testing.T) {
	h, _, _ := newHandler(t)
	wiped := fakecore.New(t)
	claim(wiped, "account1", "me@example.com")
	client, err := typekit.New(wiped.URL, kind, wiped.Config())
	if err != nil {
		t.Fatal(err)
	}
	wiped.Fail(typekit.CallRegister, http.StatusForbidden)
	if err := register(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	h.core = client
	if err := h.Received(t.Context(), newMessage(t, "me@example.com")); err != nil || len(wiped.Messages()) != 1 {
		t.Errorf("got the error %v, and %d are stored", err, len(wiped.Messages()))
	}
}

func TestEmailThatCannotBeParsedIsStored(t *testing.T) {
	h, core, _ := newHandler(t)
	claim(core, "account1", "me@example.com")
	const bad = "\x00\xff\r\r\nno header"
	h.emails = &fakeEmails{t: t, raw: bad}
	if err := h.Received(t.Context(), newMessage(t, "me@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := core.Messages(); len(got) != 1 || string(got[0].Files["raw"].Data) != bad || !got[0].Envelope.Hints.Lossy {
		t.Errorf("core has %+v", got)
	}
}
