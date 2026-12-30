package receive

import (
	"context"
	"errors"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

var errNobody = errors.New("nobody owns any of the recipients")

// Unrouted handles one email whose recipients nobody owned. It looks them up again on each try, in case somebody has
// claimed one since. After the last try the message is set aside, with an alarm. It never sends to unrouted, or an email
// could go round for ever.
//
// The log has the text of the error, so it must not hold what is in the message.
func (h *Handler) Unrouted(ctx context.Context, m queue.Message[Delivery]) error {
	found, err := h.owners(ctx, "unrouted", m)
	if err != nil {
		return err
	}
	if len(found.accounts) > 0 {
		return errCannotStore
	}
	return errNobody
}
