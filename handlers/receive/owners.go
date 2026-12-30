package receive

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jarrod-lowe/jmail-core/contract"

	"github.com/jarrod-lowe/jmail-email/internal/header"
	"github.com/jarrod-lowe/jmail-email/rdk-managed/queue"
)

// errCannotStore is for an email that somebody owns. It has to fail, so that it isn't lost.
var errCannotStore = errors.New("somebody owns a recipient, and storing an email isn't built yet (step 3.18)")

// lookupLimit is for all of an email's lookups. It ends before the function's own time does (rdk/receive.yaml), so that a
// slow core is an ordinary failure, and not a crash.
const lookupLimit = 20 * time.Second

// owners says whose an email is.
type owners struct {
	accounts map[string][]string // each account's recipients, as a header.NormalAddress
	unowned  []string            // the recipients that are nobody's, as they came
}

// owners checks the event, then asks core who owns each recipient. It logs how many there are, and never who.
func (h *Handler) owners(ctx context.Context, from string, m queue.Message[Delivery]) (owners, error) {
	if err := m.Body.check(); err != nil {
		return owners{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, lookupLimit)
	defer cancel()
	found := owners{accounts: map[string][]string{}}
	for _, recipient := range m.Body.Recipients {
		address, ok := header.NormalAddress(recipient)
		account := ""
		if ok {
			var err error
			if account, ok, err = h.core.Resolve(ctx, candidates(address)); err != nil {
				return owners{}, err // typekit's errors are safe to log
			}
		}
		if !ok {
			found.unowned = addOnce(found.unowned, recipient)
			continue
		}
		found.accounts[account] = addOnce(found.accounts[account], address)
	}
	slog.InfoContext(ctx, "looked up the recipients", "queue", from, "message_id", m.ID, "try", m.Try,
		"recipients", len(m.Body.Recipients), "accounts", len(found.accounts), "unowned", len(found.unowned))
	return found, nil
}

// candidates are what somebody may have claimed to get the mail of a normal address, the closest first: the address,
// then without its +tag, then its whole domain.
func candidates(address string) []contract.Address {
	at := strings.LastIndexByte(address, '@')
	local, domain := address[:at], address[at:]
	all := []contract.Address{{Kind: kind, Value: address}}
	if name, _, tagged := strings.Cut(local, "+"); tagged {
		if strings.HasPrefix(name, `"`) {
			name += `"` // as the tag took the closing one with it
		}
		if untagged, ok := header.NormalAddress(name + domain); ok { // not if nothing is left
			all = append(all, contract.Address{Kind: kind, Value: untagged})
		}
	}
	return append(all, contract.Address{Kind: kind, Value: "*" + domain})
}

func addOnce(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
