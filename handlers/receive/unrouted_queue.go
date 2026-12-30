package receive

import (
	"context"
	"errors"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

var errNobody = errors.New("nobody owns some of the recipients")

// Unrouted handles one email with recipients that nobody owned. It looks them up again on each try, in case somebody has
// claimed one since, and stores the email for those who have. While any are still nobody's, it fails. After the last try
// the message is set aside, with an alarm. It never sends to unrouted, or an email could go round for ever.
//
// The log has the text of the error, so it must not hold what is in the message.
func (h *Handler) Unrouted(ctx context.Context, m queue.Message[Delivery]) error {
	ctx, cancel := context.WithTimeout(ctx, handleLimit)
	defer cancel()
	found, err := h.owners(ctx, "unrouted", m)
	if err != nil {
		return err
	}
	if err := h.store(ctx, "unrouted", m, found); err != nil {
		return err
	}
	if len(found.unowned) > 0 {
		return errNobody
	}
	return nil
}
