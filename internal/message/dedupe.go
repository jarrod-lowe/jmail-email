package message

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strconv"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// dedupeKey is the same each time that this email arrives, and never the same for another. Core makes the message's ID
// from it, so a change here stores every email that is sent again a second time.
//
// The Message-ID alone wouldn't do, as anyone can use a known one again to hide a real email. A suspect email gets a key
// of its own, so that a forged copy is never taken for the real one.
//
// Without a Message-ID, only the whole email tells it from others. Then a second copy that took another way here is
// another email. So it is if not all of the header was read, as nobody knows where the body begins.
func dedupeKey(h header.Header, raw, body []byte, suspect bool) string {
	hash := sha256.New()
	// Each part is written as its length in bytes, a colon, and itself, so that no two lists of parts look alike.
	add := func(part []byte) {
		_, _ = io.WriteString(hash, strconv.Itoa(len(part))+":") // a hash never fails
		_, _ = hash.Write(part)
	}
	if h.MessageID == "" || h.Truncated {
		add([]byte("whole"))
		add(raw)
	} else {
		add([]byte("parts"))
		add([]byte(h.MessageID))
		for _, name := range []string{"From", "Subject", "Date"} {
			add([]byte(h.First(name))) // as written, so that a better parser changes nothing
		}
		add(body)
	}
	if suspect {
		add([]byte("suspect"))
	}
	return hex.EncodeToString(hash.Sum(nil))
}
