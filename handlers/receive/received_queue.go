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

// Received handles one email that ses-mail received. If nobody owns any of its recipients, it goes to the queue
// unrouted, so that it doesn't wait here with the others.
//
// If somebody does, it fails for now, and nothing goes to unrouted. That has to wait until the email is stored for its
// owners, as each try would send it again. A message can come twice, and not in the order of sending.
//
// The log has the text of the error, so it must not hold what is in the message.
func (h *Handler) Received(ctx context.Context, m queue.Message[Delivery]) error {
	found, err := h.owners(ctx, "received", m)
	if err != nil {
		return err
	}
	if len(found.accounts) > 0 {
		return errCannotStore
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
