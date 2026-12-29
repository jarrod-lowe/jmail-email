package receive

import (
	"context"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

// Received handles one email that ses-mail received. For now it always fails, so each message is tried five
// times and then set aside, and none is lost. A message can come twice, and not in the order of sending.
//
// The log has the text of the error, so it must not hold what is in the message.
func (h *Handler) Received(_ context.Context, _ queue.Message[Delivery]) error {
	return queue.ErrNotImplemented
}
