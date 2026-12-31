package receive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

// Received handles one email that ses-mail received. It is stored for each account that owns a recipient. Only once that
// has worked do the recipients that nobody owns go to the queue unrouted, as each try would send them again.
//
// A message can come twice, and not in the order of sending.
//
// The log has the text of the error, so it must not hold what is in the message.
//
// correlation_id in the log is SES's message ID, by which the email can be followed: ses-mail logs it, and core gets it as
// the delivery's ID and logs it too.
func (h *Handler) Received(ctx context.Context, m queue.Message[Delivery]) error {
	ctx, cancel := context.WithTimeout(ctx, handleLimit)
	defer cancel()
	found, err := h.owners(ctx, "received", m)
	if err != nil {
		return err
	}
	if err := h.store(ctx, "received", m, found); err != nil {
		return err
	}
	if len(found.unowned) == 0 {
		return nil
	}
	return h.sendToUnrouted(ctx, m.Body, found.unowned)
}

// sendToUnrouted sends a copy of the event that has only these recipients.
func (h *Handler) sendToUnrouted(ctx context.Context, d Delivery, recipients []string) error {
	d.Recipients = recipients
	body, err := json.Marshal(d)
	if err != nil {
		return errors.New("the event can't be written as JSON") // the cause could have a value in it
	}
	text := string(body)
	if _, err := h.sqs.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: &h.unroutedURL, MessageBody: &text}); err != nil {
		// Only the code, as AWS's text can have the account's number or what was sent.
		if api, ok := errors.AsType[smithy.APIError](err); ok {
			return fmt.Errorf("send to unrouted: %s", api.ErrorCode())
		}
		return errors.New("send to unrouted: there is no usable answer")
	}
	return nil
}
