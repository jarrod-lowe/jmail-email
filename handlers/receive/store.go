package receive

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/jarrod-lowe/jmail-email/internal/message"
	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

// handleLimit is for all that is done for one message. It ends before the function's own time does (rdk/receive.yaml), so
// that anything slow is an ordinary failure, and not a crash.
const handleLimit = 110 * time.Second

// store gives the email to each account that owns a recipient. One that fails doesn't keep it from the others. The whole
// message is then tried again, which changes nothing for those that have the email.
func (h *Handler) store(ctx context.Context, from string, m queue.Message[Delivery], found owners) error {
	if len(found.accounts) == 0 {
		return nil
	}
	raw, err := h.emails.Get(ctx, m.Body.SESMessageID)
	if err != nil {
		return err
	}
	email, err := message.Read(m.Body.forMessage(), raw)
	if err != nil {
		return err
	}
	var failed []error
	for _, account := range slices.Sorted(maps.Keys(found.accounts)) {
		if err := h.storeFor(ctx, account, email, found.accounts[account]); err != nil {
			failed = append(failed, err)
		}
	}
	slog.InfoContext(ctx, "stored the email", "queue", from, "message_id", m.ID, "correlation_id", m.Body.SESMessageID, "try", m.Try,
		"bytes", len(raw), "accounts", len(found.accounts)-len(failed), "failed", len(failed))
	return errors.Join(failed...)
}

func (h *Handler) storeFor(ctx context.Context, account string, email message.Email, recipients []string) error {
	m, err := email.Message(recipients)
	if err != nil {
		return err
	}
	_, err = h.core.Store(ctx, account, m)
	return err // typekit's errors are safe to log
}

// forMessage gives what the message needs of a delivery that check has passed.
func (d Delivery) forMessage() message.Delivery {
	at, _ := time.Parse(time.RFC3339, d.ReceivedAt)
	return message.Delivery{
		ID: d.SESMessageID, ReceivedAt: at, CanaryID: d.CanaryID,
		Verdicts: message.Verdicts{
			SPF: d.Verdicts.SPF, DKIM: d.Verdicts.DKIM, DMARC: d.Verdicts.DMARC, DMARCPolicy: d.DMARCPolicy,
			Spam: d.Verdicts.Spam, Virus: d.Verdicts.Virus,
		},
	}
}
