package receive

import (
	"errors"
	"strings"
	"time"
)

// Delivery is one email that ses-mail received. It is the body of a message in the queues received and unrouted, and
// has only the fields agreed in jmail-core's SES-MAIL-CHANGES.md: no subject, header or content.
//
// ses-mail sends a field that it couldn't find as null instead of holding the email up. So an event where any
// field but dmarcPolicy and canaryId is empty is refused, to end in the queue of set-aside messages.
//
// The recipients are personal data, so never log them or put them in an error.
type Delivery struct {
	Version      int      `json:"version"`      // 1; goes up if the fields change
	SESMessageID string   `json:"sesMessageId"` // also what ses-mail knows the raw email by
	ReceivedAt   string   `json:"receivedAt"`   // when SES received it
	Recipients   []string `json:"recipients"`   // only the addresses whose routing rule asks for jmail
	Verdicts     Verdicts `json:"verdicts"`
	DMARCPolicy  string   `json:"dmarcPolicy"` // the sender's; empty if SES gave none
	CanaryID     string   `json:"canaryId"`    // empty unless ses-mail's canary sent it
}

// Verdicts are SES's own results, as SES gave them, such as PASS or FAIL. A sender can forge the ones that
// are in the email itself, so those are never used.
type Verdicts struct {
	SPF   string `json:"spf"`
	DKIM  string `json:"dkim"`
	DMARC string `json:"dmarc"`
	Spam  string `json:"spam"`
	Virus string `json:"virus"`
}

// check refuses an event that lacks a field. The error has the names of the fields, and never a value.
func (d Delivery) check() error {
	_, err := time.Parse(time.RFC3339, d.ReceivedAt)
	var wrong []string
	for _, field := range []struct {
		name string
		ok   bool
	}{
		{"version", d.Version == 1},
		{"sesMessageId", d.SESMessageID != ""},
		{"receivedAt", err == nil},
		{"recipients", len(d.Recipients) > 0},
		{"verdicts.spf", d.Verdicts.SPF != ""},
		{"verdicts.dkim", d.Verdicts.DKIM != ""},
		{"verdicts.dmarc", d.Verdicts.DMARC != ""},
		{"verdicts.spam", d.Verdicts.Spam != ""},
		{"verdicts.virus", d.Verdicts.Virus != ""},
	} {
		if !field.ok {
			wrong = append(wrong, field.name)
		}
	}
	if wrong != nil {
		return errors.New("the event lacks these fields, or they are wrong: " + strings.Join(wrong, ", "))
	}
	return nil
}
