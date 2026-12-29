package receive

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

// agreed is a made-up event with every field that ses-mail has agreed to send.
const agreed = `{
	"version": 1,
	"sesMessageId": "made-up-message-1",
	"receivedAt": "2026-12-30T00:00:00.000Z",
	"recipients": ["someone@example.com", "someone+shop@example.com"],
	"verdicts": {"spf": "PASS", "dkim": "PASS", "dmarc": "FAIL", "spam": "PASS", "virus": "PASS"},
	"dmarcPolicy": "quarantine",
	"canaryId": "canary-1"
}`

// decode reads a delivery, and fails if the JSON has a field that Delivery doesn't know.
func decode(t *testing.T, body string) Delivery {
	t.Helper()
	var d Delivery
	decoder := json.NewDecoder(bytes.NewBufferString(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDeliveryHasTheAgreedFields(t *testing.T) {
	want := Delivery{
		Version:      1,
		SESMessageID: "made-up-message-1",
		ReceivedAt:   "2026-12-30T00:00:00.000Z",
		Recipients:   []string{"someone@example.com", "someone+shop@example.com"},
		Verdicts:     Verdicts{SPF: "PASS", DKIM: "PASS", DMARC: "FAIL", Spam: "PASS", Virus: "PASS"},
		DMARCPolicy:  "quarantine",
		CanaryID:     "canary-1",
	}
	if got := decode(t, agreed); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// ses-mail sends null when SES gave no policy, and when the email isn't a canary.
func TestDeliveryWithoutPolicyOrCanary(t *testing.T) {
	got := decode(t, `{"dmarcPolicy": null, "canaryId": null}`)
	if got.DMARCPolicy != "" || got.CanaryID != "" {
		t.Errorf("got %+v, want both empty", got)
	}
}

// Until receive can store an email, every message has to fail, so that none is lost.
func TestReceivedAlwaysFails(t *testing.T) {
	h, err := New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	delivery := decode(t, agreed)
	err = h.Received(t.Context(), queue.Message[Delivery]{ID: "m1", Try: 1, Body: delivery})
	if err == nil {
		t.Fatal("the message counts as done, so it would be lost")
	}
	// rdk writes the error to the log, which must not hold an address.
	for _, recipient := range delivery.Recipients {
		if strings.Contains(err.Error(), recipient) {
			t.Error("the error names a recipient")
		}
	}
}
