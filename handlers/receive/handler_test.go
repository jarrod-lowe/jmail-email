package receive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go"
	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"
	"github.com/jarrod-lowe/jmail-core/typekit/fakecore"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

const unroutedURL = "https://sqs.example/unrouted"

// fakeQueue keeps what is sent to it, or refuses it.
type fakeQueue struct {
	t      *testing.T
	sent   []string
	refuse error
}

func (q *fakeQueue) SendMessage(_ context.Context, in *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	if q.refuse != nil {
		return nil, q.refuse
	}
	if *in.QueueUrl != unroutedURL {
		q.t.Errorf("sent to the queue %s", *in.QueueUrl)
	}
	q.sent = append(q.sent, *in.MessageBody)
	return &sqs.SendMessageOutput{}, nil
}

// newHandler gives a handler with a fake core and a fake queue unrouted.
func newHandler(t *testing.T) (*Handler, *fakecore.Core, *fakeQueue) {
	t.Helper()
	core := fakecore.New(t)
	client, err := typekit.New(core.URL, kind, core.Config())
	if err != nil {
		t.Fatal(err)
	}
	unrouted := &fakeQueue{t: t}
	return &Handler{core: client, sqs: unrouted, unroutedURL: unroutedURL}, core, unrouted
}

func claim(core *fakecore.Core, account, address string) {
	core.Claim(account, contract.Address{Kind: kind, Value: address})
}

// message is a message with the agreed event, but for these recipients.
func message(t *testing.T, recipients ...string) queue.Message[Delivery] {
	t.Helper()
	d := decode(t, agreed)
	d.Recipients = recipients
	return queue.Message[Delivery]{ID: "m1", Try: 1, Body: d}
}

// logged catches the log until the test ends.
func logged(t *testing.T) *bytes.Buffer {
	t.Helper()
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &log
}

func TestNew(t *testing.T) {
	t.Setenv("AWS_REGION", "ap-southeast-2")
	t.Setenv("CORE_URL", "https://core.example")
	t.Setenv("UNROUTED_QUEUE_URL", unroutedURL)
	h, err := New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if h.unroutedURL != unroutedURL {
		t.Errorf("the queue unrouted is at %q", h.unroutedURL)
	}
	t.Setenv("CORE_URL", "")
	if _, err := New(t.Context()); err == nil {
		t.Error("it starts without core's address")
	}
}

func TestCandidates(t *testing.T) {
	for address, want := range map[string][]string{
		"me@example.com":           {"me@example.com", "*@example.com"},
		"me+shop@example.com":      {"me+shop@example.com", "me@example.com", "*@example.com"},
		"me+shop+old@example.com":  {"me+shop+old@example.com", "me@example.com", "*@example.com"},
		"me+@example.com":          {"me+@example.com", "me@example.com", "*@example.com"},
		"+shop@example.com":        {"+shop@example.com", "*@example.com"},
		`"a b+shop"@example.com`:   {`"a b+shop"@example.com`, `"a b"@example.com`, "*@example.com"},
		`"me+a shop"@example.com`:  {`"me+a shop"@example.com`, "me@example.com", "*@example.com"},
		`"+a shop"@example.com`:    {`"+a shop"@example.com`, "*@example.com"},
		`"me+a@b"@example.com`:     {`"me+a@b"@example.com`, "me@example.com", "*@example.com"},
		`"a\\+b"@example.com`:      {`"a\\+b"@example.com`, `"a\\"@example.com`, "*@example.com"},
		"me@xn--bcher-kva.example": {"me@xn--bcher-kva.example", "*@xn--bcher-kva.example"},
		"me+shop@[192.0.2.1]":      {"me+shop@[192.0.2.1]", "me@[192.0.2.1]", "*@[192.0.2.1]"},
	} {
		var got []string
		for _, c := range candidates(address) {
			if c.Kind != "email" {
				t.Errorf("%s: a candidate has the kind %q", address, c.Kind)
			}
			got = append(got, c.Value)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", address, got, want)
		}
	}
}

func TestOwners(t *testing.T) {
	h, core, _ := newHandler(t)
	claim(core, "exact", "me+shop@example.com")
	claim(core, "untagged", "me@example.com")
	claim(core, "domain", "*@example.com")

	got, err := h.owners(t.Context(), "received", message(t,
		"ME+Shop@Example.com", "me+other@example.com", "me@example.com", "Me@example.com", "anyone@example.com",
		"nobody@madeup.example", "not an address", "nobody@madeup.example", ""))
	if err != nil {
		t.Fatal(err)
	}
	want := owners{
		accounts: map[string][]string{
			"exact":    {"me+shop@example.com"},
			"untagged": {"me+other@example.com", "me@example.com"},
			"domain":   {"anyone@example.com"},
		},
		unowned: []string{"nobody@madeup.example", "not an address", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestReceivedSendsWhatNobodyOwnsToUnrouted(t *testing.T) {
	h, _, unrouted := newHandler(t)
	log := logged(t)
	m := message(t, "Nobody+shop@madeup.example", "not an address")
	m.Body.DMARCPolicy, m.Body.CanaryID = "", "" // as when ses-mail sent null
	if err := h.Received(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if len(unrouted.sent) != 1 {
		t.Fatalf("%d messages were sent, not 1", len(unrouted.sent))
	}
	if got := decode(t, unrouted.sent[0]); !reflect.DeepEqual(got, m.Body) {
		t.Errorf("got %+v, want %+v", got, m.Body)
	}

	var line map[string]any
	if err := json.Unmarshal(log.Bytes(), &line); err != nil { // which also fails if there are two lines
		t.Fatal(err)
	}
	delete(line, "time")
	want := map[string]any{
		"level": "INFO", "msg": "looked up the recipients", "queue": "received", "message_id": "m1", "try": 1.0,
		"recipients": 2.0, "accounts": 0.0, "unowned": 2.0,
	}
	if !reflect.DeepEqual(line, want) {
		t.Errorf("the log has %v, want %v", line, want)
	}

	// Unrouted takes what Received sent, and never sends it again.
	m.Body = decode(t, unrouted.sent[0])
	if err := h.Unrouted(t.Context(), m); !errors.Is(err, errNobody) {
		t.Errorf("got the error %v, want %v", err, errNobody)
	}
	if len(unrouted.sent) != 1 {
		t.Error("Unrouted sent the message again")
	}
}

// Until receive can store an email, one that somebody owns has to fail, so that none is lost. Nothing goes to
// unrouted before that works, or each try would send it again.
func TestOwnedEmailsFailUntilTheyCanBeStored(t *testing.T) {
	h, core, unrouted := newHandler(t)
	log := logged(t)
	claim(core, "account1", "me@example.com")
	for name, recipients := range map[string][]string{
		"all owned":  {"me@example.com"},
		"some owned": {"nobody@madeup.example", "me+shop@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, handle := range []func(context.Context, queue.Message[Delivery]) error{h.Received, h.Unrouted} {
				if err := handle(t.Context(), message(t, recipients...)); !errors.Is(err, errCannotStore) {
					t.Errorf("got the error %v, want %v", err, errCannotStore)
				}
			}
		})
	}
	if len(unrouted.sent) != 0 {
		t.Error("something was sent to unrouted")
	}
	for _, secret := range []string{"account1", "example"} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("the log has %q", secret)
		}
	}
}

func TestFailedLookupSendsNothing(t *testing.T) {
	h, core, unrouted := newHandler(t)
	for _, handle := range []func(context.Context, queue.Message[Delivery]) error{h.Received, h.Unrouted} {
		core.Fail(typekit.CallResolve, http.StatusForbidden)
		err := handle(t.Context(), message(t, "nobody@madeup.example", "someone@madeup.example"))
		if e, ok := errors.AsType[*typekit.Error](err); !ok || e.Status != http.StatusForbidden {
			t.Errorf("got the error %v, want typekit's own", err)
		}
	}
	if len(unrouted.sent) != 0 {
		t.Error("something was sent to unrouted")
	}
}

// A core that never answers is an error in time, and not a crash of the function.
func TestSlowCoreIsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, err := typekit.New("https://core.example", kind, aws.Config{
			Region: "ap-southeast-2", Credentials: slowCredentials{},
		})
		if err != nil {
			t.Fatal(err)
		}
		h, start := &Handler{core: client}, time.Now()
		if err := h.Received(t.Context(), message(t, "me@example.com")); err == nil {
			t.Error("the message counts as done")
		}
		if took := time.Since(start); took >= 30*time.Second { // the function's timeout, in rdk/receive.yaml
			t.Errorf("it took %v", took)
		}
	})
}

// slowCredentials hold up a request until its time is over, before anything is sent.
type slowCredentials struct{}

func (slowCredentials) Retrieve(ctx context.Context) (aws.Credentials, error) {
	<-ctx.Done()
	return aws.Credentials{}, ctx.Err()
}

// AWS's own text has the account's number in it, and can quote what was sent.
func TestReceivedFailsIfUnroutedRefuses(t *testing.T) {
	h, _, unrouted := newHandler(t)
	for want, refuse := range map[string]error{
		"send to unrouted: AccessDenied":              &smithy.GenericAPIError{Code: "AccessDenied", Message: "secret"},
		"send to unrouted: there is no usable answer": errors.New("secret"),
	} {
		unrouted.refuse = refuse
		if err := h.Received(t.Context(), message(t, "nobody@madeup.example")); err == nil || err.Error() != want {
			t.Errorf("got the error %v, want %s", err, want)
		}
	}
}

func TestBadEventsAreRefused(t *testing.T) {
	const all = "version, sesMessageId, receivedAt, recipients, verdicts.spf, verdicts.dkim, verdicts.dmarc, verdicts.spam, verdicts.virus"
	h, core, unrouted := newHandler(t)
	for name, tc := range map[string]struct {
		change func(d *Delivery)
		fields string
	}{
		"nothing in it":      {func(d *Delivery) { *d = Delivery{} }, all},
		"another version":    {func(d *Delivery) { d.Version = 2 }, "version"},
		"no message ID":      {func(d *Delivery) { d.SESMessageID = "" }, "sesMessageId"},
		"a strange time":     {func(d *Delivery) { d.ReceivedAt = "yesterday" }, "receivedAt"},
		"no recipients":      {func(d *Delivery) { d.Recipients = nil }, "recipients"},
		"verdicts not there": {func(d *Delivery) { d.Verdicts.DMARC, d.Verdicts.Virus = "", "" }, "verdicts.dmarc, verdicts.virus"},
	} {
		t.Run(name, func(t *testing.T) {
			m := message(t, "nobody@madeup.example")
			tc.change(&m.Body)
			want := "the event lacks these fields, or they are wrong: " + tc.fields
			if err := h.Received(t.Context(), m); err == nil || err.Error() != want {
				t.Errorf("got the error %v, want %s", err, want)
			}
		})
	}
	if core.Requests(typekit.CallResolve) != 0 || len(unrouted.sent) != 0 {
		t.Error("a bad event got further than the check")
	}
}
