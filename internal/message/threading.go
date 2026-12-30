package message

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jarrod-lowe/jmail-core/contract"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// The limits of thread keys. The first two are the contract's, and the first is in characters.
const (
	maxKey   = 1000
	maxJoins = 10
	weakDays = 30
)

// threading gives the keys that core puts the email into a thread by. An ID that is too long for a key has none. That
// doesn't mark the message as truncated, as nothing that is shown is lost. A suspect email has keys too, which core ignores.
func threading(h header.Header) contract.Threading {
	own := idKey(h.MessageID)
	joins := joinKeys(h, own)
	return contract.Threading{Own: own, Joins: joins, Weak: weakKeyOf(h, len(joins) > 0)}
}

// idKey gives the key of a message ID, whose case counts. It is empty if there can be none.
func idKey(id string) string {
	key := "id:" + id
	if id == "" || utf8.RuneCountInString(key) > maxKey {
		return ""
	}
	return key
}

// joinKeys gives the keys of the emails that this one follows, the nearest first. If there are too many, the last one kept
// is the oldest, which began the thread.
func joinKeys(h header.Header, own string) []string {
	ids := slices.Clone(h.InReplyTo)
	for _, id := range slices.Backward(h.References) {
		ids = append(ids, id)
	}
	var keys []string
	seen := map[string]bool{"": true, own: true}
	for _, id := range ids {
		if key := idKey(id); !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	if len(keys) > maxJoins {
		keys = append(keys[:maxJoins-1:maxJoins-1], keys[len(keys)-1])
	}
	return keys
}

// weakKeyOf gives the key made from the subject, or nil if that says nothing. It is only searched for if the email is a
// reply that names no other email, and that is certain only if all of the header was read.
func weakKeyOf(h header.Header, joins bool) *contract.Weak {
	subject, reply := cleanSubject(h.Subject)
	if subject == "" {
		return nil
	}
	return &contract.Weak{
		Key:    first("subject:"+strings.ToLower(subject), maxKey),
		Search: reply && !joins && !h.Truncated, WithinDays: weakDays, SharedParticipant: true,
	}
}

// subjectWords are what email programs put before the subject of a reply (true) or of a forwarded email (false), in lower
// case. The table is ours because the Go libraries know only English. For another language, add its words.
var subjectWords = map[string]bool{
	"re": true, "aw": true, "antw": true, "antwort": true, "sv": true, "vs": true, "res": true, "odp": true, "ynt": true,
	"回复": true, "回覆": true, "答复": true, "答覆": true,

	"fw": false, "fwd": false, "wg": false, "tr": false, "rv": false, "enc": false, "vb": false,
	"转发": false, "轉寄": false, "轉發": false,
}

// cleanSubject removes the tags, and the words for replies and forwarding, from the front of a subject. It says if the
// first of those words is one for a reply. Each step reads little more than it removes, or is the last one, so a hostile
// subject takes no longer than another of its length.
func cleanSubject(subject string) (cleaned string, reply bool) {
	for words := 0; ; {
		if rest, ok := cutTag(subject); ok {
			subject = rest
			continue
		}
		rest, isReply, ok := cutWord(subject)
		if !ok {
			return subject, reply
		}
		if words == 0 {
			reply = isReply
		}
		words++
		subject = rest
	}
}

// cutTag removes a tag, such as a mailing list's "[club]", unless the subject is nothing else.
func cutTag(subject string) (rest string, ok bool) {
	if !strings.HasPrefix(subject, "[") {
		return subject, false
	}
	_, rest, _ = strings.Cut(subject, "]")
	rest = strings.TrimLeft(rest, " ")
	return rest, rest != ""
}

// counter is how many replies there were, which some programs write after the word: "Re[2]:", "Re(2):" or "Re^2:".
var counter = regexp.MustCompile(`(\[[0-9]+\]|\([0-9]+\)|\^[0-9]+)$`)

// cutWord removes one of subjectWords, with its counter and its colon, which may be a Chinese one.
func cutWord(subject string) (rest string, reply, ok bool) {
	colon := strings.IndexAny(subject, ":：")
	if colon < 0 {
		return subject, false, false
	}
	word := counter.ReplaceAllString(strings.TrimSuffix(subject[:colon], " "), "")
	if reply, ok = subjectWords[strings.ToLower(word)]; !ok {
		return subject, false, false
	}
	_, width := utf8.DecodeRuneInString(subject[colon:])
	return strings.TrimLeft(subject[colon+width:], " "), reply, true
}
