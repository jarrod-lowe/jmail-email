package message

import (
	"regexp"
	"strings"
	"time"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// DetailSchema names the schema of Detail, which is in schemas/email-1.json. Stored messages keep to it for ever, so a
// change that a client could trip over needs a new number and a new file.
const DetailSchema = "email/1"

// The most that is kept of what a stranger can write a lot of. A header is at most header.MaxBytes long in all.
const (
	maxID         = 1000
	maxReferences = 50
	maxAddresses  = 50
	maxLinks      = 10
	maxLink       = 2048
)

// Detail is what only an email has. A client that knows emails can use it. A stranger wrote all of it but the verdicts.
type Detail struct {
	MessageID   string       `json:"messageId,omitempty"` // like the two below, without its angle brackets
	InReplyTo   []string     `json:"inReplyTo,omitempty"`
	References  []string     `json:"references,omitempty"` // the oldest first
	Date        *time.Time   `json:"date,omitempty"`       // when the sender says that they sent it, in UTC
	Sender      []Address    `json:"sender,omitempty"`     // who sent it for the from address
	ReplyTo     []Address    `json:"replyTo,omitempty"`
	ListID      string       `json:"listId,omitempty"` // of the mailing list
	Unsubscribe *Unsubscribe `json:"unsubscribe,omitempty"`
	Verdicts    Verdicts     `json:"verdicts"`
}

// Address is somebody's address and, if there is one, their name.
type Address struct {
	Value string `json:"value"`
	Name  string `json:"name,omitempty"`
}

// Unsubscribe says how to leave a mailing list.
type Unsubscribe struct {
	Links    []string `json:"links"` // http, https or mailto
	OneClick bool     `json:"oneClick"`
}

// Verdicts are what SES found, as it said it. They are never from the email itself.
type Verdicts struct {
	SPF         string `json:"spf"`
	DKIM        string `json:"dkim"`
	DMARC       string `json:"dmarc"`
	DMARCPolicy string `json:"dmarcPolicy,omitempty"` // what the sender's domain asks for if DMARC fails
	Spam        string `json:"spam"`
	Virus       string `json:"virus"`
}

func (t *trimmer) detail(h header.Header, v Verdicts) Detail {
	d := Detail{
		InReplyTo: t.ids(h.InReplyTo), References: t.ids(h.References),
		Sender: t.addresses(h.Sender), ReplyTo: t.addresses(h.ReplyTo), Verdicts: v,
	}
	if !t.tooLong(h.MessageID, maxID) {
		d.MessageID = h.MessageID
	}
	// JSON has no way to write another year.
	if year := h.Date.Year(); !h.Date.IsZero() && year >= 0 && year <= 9999 {
		d.Date = &h.Date
	}
	if id := listID(h.Text("List-Id")); !t.tooLong(id, maxID) {
		d.ListID = id
	}
	var links []string
	for _, link := range h.Links("List-Unsubscribe") {
		if !t.tooLong(link, maxLink) {
			links = append(links, link)
		}
	}
	if links = atMost(t, links, maxLinks); links != nil {
		post := strings.ReplaceAll(h.First("List-Unsubscribe-Post"), " ", "") // RFC 8058
		d.Unsubscribe = &Unsubscribe{Links: links, OneClick: strings.EqualFold(post, "List-Unsubscribe=One-Click")}
	}
	return d
}

// ids keeps the first and the newest, which say the most about the thread.
func (t *trimmer) ids(all []string) []string {
	var ids []string
	for _, id := range all {
		if !t.tooLong(id, maxID) {
			ids = append(ids, id)
		}
	}
	if len(ids) > maxReferences {
		t.cut = true
		ids = append(ids[:1:1], ids[len(ids)-maxReferences+1:]...)
	}
	return ids
}

func (t *trimmer) addresses(list []header.Address) []Address {
	var all []Address
	for _, a := range list {
		if !t.tooLong(a.Value, maxAddress) {
			all = append(all, Address{Value: a.Value, Name: t.text(a.Name, maxName)})
		}
	}
	return atMost(t, all, maxAddresses)
}

var inBrackets = regexp.MustCompile(`<([^<>]+)>\s*$`)

// listID gives the ID in a List-Id header, which can have a description before it.
func listID(value string) string {
	if match := inBrackets.FindStringSubmatch(value); match != nil {
		return strings.TrimSpace(match[1])
	}
	return value
}
