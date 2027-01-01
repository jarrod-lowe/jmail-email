// Package message makes an email into the message that core stores. It holds to the limits of core's contract, whatever a
// stranger wrote: what doesn't fit is cut or left out, and the message says that it is truncated.
package message

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"

	"github.com/jarrod-lowe/jmail-email/internal/body"
	"github.com/jarrod-lowe/jmail-email/internal/header"
	"github.com/jarrod-lowe/jmail-email/internal/verdict"
)

// Kind is the kind of an email address in core.
const Kind = "email"

// The most that the contract takes. The lengths are in characters.
const (
	maxTitle        = 1000
	maxPreview      = 500
	maxName         = 500
	maxAddress      = 1000
	maxParticipants = 1000
	maxDeliveredTo  = 100
	maxCanary       = 200
	maxVariable     = 500

	// typekit adds its own part to the envelope, and participants need their brackets.
	envelopeRoom = 1000
)

// Delivery is what ses-mail says of an email.
type Delivery struct {
	ID         string // the SES message ID
	ReceivedAt time.Time
	Verdicts   Verdicts
	CanaryID   string // empty unless it is a canary
}

// Email is one that was read. It becomes a message for each account that it is for.
type Email struct {
	message typekit.Message
}

// Read reads the raw email. However bad that is, it isn't an error. The errors have nothing of the email in them.
func Read(d Delivery, raw []byte) (Email, error) {
	source := bytes.NewReader(raw)
	r := bufio.NewReader(source)
	h, err := header.Read(r)
	if err != nil {
		return Email{}, errors.New("the raw email can't be read from memory")
	}
	rest := raw[len(raw)-source.Len()-r.Buffered():]
	var b body.Body
	if !h.Truncated { // or what follows would be more of the header, and not what the email says
		if b, err = body.Read(r, h); err != nil {
			return Email{}, errors.New("the body of the raw email can't be read from memory")
		}
	}

	found, err := verdict.Judge(verdict.SES{
		DMARC: d.Verdicts.DMARC, DMARCPolicy: d.Verdicts.DMARCPolicy, Spam: d.Verdicts.Spam, Virus: d.Verdicts.Virus,
	}, h)
	if err != nil {
		return Email{}, err
	}

	var t trimmer
	detail, err := json.Marshal(t.detail(h, d.Verdicts))
	if err != nil {
		return Email{}, errors.New("the details of the email can't be written as JSON")
	}
	content, files, err := t.content(b, contract.Content{
		Detail: detail, DetailSchema: DetailSchema,
		Text: contract.Text{Subject: t.text(h.Subject, maxTitle)},
	})
	if err != nil {
		return Email{}, err
	}
	kind, automatic := sender(h)
	m := typekit.Message{
		Envelope: contract.Envelope{
			DedupeKey: dedupeKey(h, raw, rest, found.Suspect), DeliveryID: d.ID,
			Direction: contract.DirectionIn, SortAt: d.ReceivedAt.UTC(),
			SenderVerified: found.SenderVerified,
			SenderKind:     kind,
			Title:          t.text(h.Subject, maxTitle),
			Preview:        t.text(b.Preview(), maxPreview),
			Participants:   t.participants(h),
			Threading:      threading(h),
			Variables:      variables(h, found, automatic),
		},
		Content: content,
		Files:   append([]typekit.File{{ID: "raw", Role: contract.FileRaw, MediaType: "message/rfc822", Data: raw}}, files...),
	}
	m.Envelope.Hints = contract.Hints{
		Lossy: h.Lossy || b.Lossy, Truncated: h.Truncated || b.Truncated || t.cut, Canary: first(d.CanaryID, maxCanary),
	}
	return Email{m}, nil
}

// Message gives the message for one account. The recipients are those of its addresses that the email came to.
func (e Email) Message(recipients []string) (typekit.Message, error) {
	m := e.message
	var t trimmer
	recipients = slices.DeleteFunc(slices.Clone(recipients), func(r string) bool { return t.tooLong(r, maxAddress) })
	m.Envelope.DeliveredTo = atMost(&t, recipients, maxDeliveredTo)
	if err := t.fit(&m); err != nil {
		return typekit.Message{}, err
	}
	m.Envelope.Hints.Truncated = m.Envelope.Hints.Truncated || t.cut
	return m, nil
}

// variables are what a rule can go by. Those that not every type has are in the manifest too, or core drops them.
func variables(h header.Header, found verdict.Result, automatic bool) map[string]any {
	all := map[string]any{
		contract.VariableSuspect: found.Suspect, contract.VariableAutomatic: automatic, "scan": string(found.Scan),
	}
	// A part of an ID could be that of another list. The message isn't truncated without it, as it is in the detail.
	if id := listID(h.Text("List-Id")); id != "" && utf8.RuneCountInString(id) <= maxVariable {
		all["list"] = id
	}
	return all
}

// trimmer cuts what is too long, and remembers that it did.
type trimmer struct{ cut bool }

func (t *trimmer) text(s string, most int) string {
	short := first(s, most)
	t.cut = t.cut || len(short) < len(s)
	return short
}

// tooLong is for what has no meaning once it is cut, such as an address, and so is left out.
func (t *trimmer) tooLong(s string, most int) bool {
	long := utf8.RuneCountInString(s) > most
	t.cut = t.cut || long
	return long
}

// first gives the first so many characters.
func first(s string, most int) string {
	for i := range s {
		if most == 0 {
			return s[:i]
		}
		most--
	}
	return s
}

func atMost[T any](t *trimmer, list []T, most int) []T {
	if len(list) <= most {
		return list
	}
	t.cut = true
	return list[:most:most]
}

func (t *trimmer) participants(h header.Header) []contract.Participant {
	var all []contract.Participant
	for _, in := range []struct {
		role contract.Role
		list []header.Address
	}{{contract.RoleFrom, h.From}, {contract.RoleTo, h.To}, {contract.RoleCc, h.Cc}, {contract.RoleBcc, h.Bcc}} {
		for _, a := range in.list {
			if t.tooLong(a.Value, maxAddress) {
				continue
			}
			p := contract.Participant{
				Role: in.role, Address: contract.Address{Kind: Kind, Value: a.Value}, Name: t.text(a.Name, maxName),
			}
			if in.role == contract.RoleFrom { // the contract allows them on no other
				p.Domains = a.Domains()
			}
			all = append(all, p)
		}
	}
	return atMost(t, all, maxParticipants)
}

// fit leaves out the last participants if the envelope would be too long as JSON. The rest of it can only be too long if
// it has the most files and addresses, with the longest names, and thread keys. Then it leaves out the keys, as core must
// have the message.
func (t *trimmer) fit(m *typekit.Message) error {
	rest := m.Envelope
	rest.Participants = nil
	for _, f := range m.Files {
		rest.Files = append(rest.Files, contract.File{ID: f.ID, Role: f.Role, Name: f.Name})
	}
	left := contract.MaxEnvelopeBytes - envelopeRoom
	length, err := jsonSize(rest)
	if err == nil && length > left {
		m.Envelope.Threading, rest.Threading = contract.Threading{}, contract.Threading{}
		length, err = jsonSize(rest)
	}
	if err != nil {
		return err
	}
	left -= length
	for i, p := range m.Envelope.Participants {
		if length, err = jsonSize(p); err != nil {
			return err
		}
		if left -= length + len(","); left < 0 {
			m.Envelope.Participants = atMost(t, m.Envelope.Participants, i)
			return nil
		}
	}
	return nil
}

func jsonSize(v any) (int, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return 0, errors.New("the envelope can't be written as JSON") // the cause could have a value in it
	}
	return len(data), nil
}
