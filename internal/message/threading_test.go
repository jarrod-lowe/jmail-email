package message

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"

	"github.com/jarrod-lowe/jmail-email/internal/body"
	"github.com/jarrod-lowe/jmail-email/internal/header"
)

func weakKey(key string, search bool) *contract.Weak {
	return &contract.Weak{Key: key, Search: search, WithinDays: 30, SharedParticipant: true}
}

func TestThreadingOfAReply(t *testing.T) {
	const raw = "Message-ID: <New@Example.com>\r\nIn-Reply-To: <b@example.com>\r\n" +
		"References: <a@example.com> <b@example.com>\r\nSubject: Re: Lunch\r\n\r\nYes"
	want := contract.Threading{
		Own: "id:New@Example.com", Joins: []string{"id:b@example.com", "id:a@example.com"}, Weak: weakKey("subject:lunch", false),
	}
	if got := build(t, delivery(), raw).Envelope.Threading; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	suspect := delivery()
	suspect.Verdicts.Spam = "FAIL"
	if got := build(t, suspect, raw).Envelope.Threading; !reflect.DeepEqual(got, want) {
		t.Errorf("a suspect email has %+v, want %+v", got, want)
	}
}

func TestNoThreading(t *testing.T) {
	if got := build(t, delivery(), "\r\nHello").Envelope.Threading; !reflect.DeepEqual(got, contract.Threading{}) {
		t.Errorf("an email with no headers has %+v", got)
	}
}

func TestJoins(t *testing.T) {
	numbered := func(from, to int) []string {
		var ids []string
		for i := from; i <= to; i++ {
			ids = append(ids, fmt.Sprint(i))
		}
		return ids
	}
	fits, tooLong := strings.Repeat("ā", 997), strings.Repeat("ā", 998)
	for name, tc := range map[string]struct {
		inReplyTo, references, want []string
	}{
		"none":                       {nil, nil, nil},
		"only In-Reply-To":           {[]string{"1"}, nil, []string{"1"}},
		"every In-Reply-To":          {[]string{"1", "2"}, nil, []string{"1", "2"}},
		"the newest reference first": {nil, []string{"1", "2", "3"}, []string{"3", "2", "1"}},
		"In-Reply-To before them":    {[]string{"0"}, []string{"1", "2"}, []string{"0", "2", "1"}},
		"In-Reply-To among them":     {[]string{"1"}, []string{"1", "2", "1"}, []string{"1", "2"}},
		"itself":                     {[]string{"own"}, []string{"1", "own"}, []string{"1"}},
		"case counts":                {[]string{"a"}, []string{"A", "OWN"}, []string{"a", "OWN", "A"}},
		"too long":                   {[]string{tooLong}, []string{"1", tooLong, fits}, []string{fits, "1"}},
		"ten":                        {[]string{"10"}, numbered(1, 9), []string{"10", "9", "8", "7", "6", "5", "4", "3", "2", "1"}},
		"more than ten":              {[]string{"20"}, numbered(1, 19), []string{"20", "19", "18", "17", "16", "15", "14", "13", "12", "1"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := threading(header.Header{MessageID: "own", InReplyTo: tc.inReplyTo, References: tc.references}).Joins
			for i := range tc.want {
				tc.want[i] = "id:" + tc.want[i]
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWeakKey(t *testing.T) {
	for subject, want := range map[string]*contract.Weak{
		"":                              nil,
		"Re:":                           nil,
		"Re: Fwd:":                      nil,
		"[club] Re:":                    nil,
		"Lunch":                         weakKey("subject:lunch", false),
		"Re: Lunch":                     weakKey("subject:lunch", true),
		"RE:Lunch":                      weakKey("subject:lunch", true),
		"re : LUNCH":                    weakKey("subject:lunch", true),
		"AW: Re: Antw: Lunch":           weakKey("subject:lunch", true),
		"Re[2]: Lunch":                  weakKey("subject:lunch", true),
		"Re(12) : Lunch":                weakKey("subject:lunch", true),
		"Re^3: Lunch":                   weakKey("subject:lunch", true),
		"回复：Lunch":                      weakKey("subject:lunch", true),
		"答覆: Lunch":                     weakKey("subject:lunch", true),
		"Fwd: Lunch":                    weakKey("subject:lunch", false),
		"转发：Lunch":                      weakKey("subject:lunch", false),
		"Fwd: Re: Lunch":                weakKey("subject:lunch", false),
		"Re: Fwd: Lunch":                weakKey("subject:lunch", true),
		"[club] Lunch":                  weakKey("subject:lunch", false),
		"[club] Re: Lunch":              weakKey("subject:lunch", true),
		"[club] [b:c] Re: [club] Lunch": weakKey("subject:lunch", true),
		"[club] Fwd: Re: Lunch":         weakKey("subject:lunch", false),
		"[club]":                        weakKey("subject:[club]", false),
		"[a] [club]":                    weakKey("subject:[club]", false),
		"Re: [club]":                    weakKey("subject:[club]", true),
		"[club Re: Lunch":               weakKey("subject:[club re: lunch", false),
		"Lunch: Re: when":               weakKey("subject:lunch: re: when", false),
		"Regarding: Lunch":              weakKey("subject:regarding: lunch", false),
		"Re Lunch":                      weakKey("subject:re lunch", false),
		"Re[x]: Lunch":                  weakKey("subject:re[x]: lunch", false),
		": Lunch":                       weakKey("subject:: lunch", false),
		"Re: ÅRSMØTE":                   weakKey("subject:årsmøte", true),
	} {
		if got := threading(header.Header{Subject: subject}).Weak; !reflect.DeepEqual(got, want) {
			t.Errorf("%q gives %+v, want %+v", subject, got, want)
		}
	}
}

// A reply that has lost the headers which name the original is still found by its subject.
func TestReplyWithoutHeadersSharesTheWeakKey(t *testing.T) {
	original := build(t, delivery(), "Message-ID: <1@example.com>\r\nSubject: [club] Lunch on Friday\r\n\r\n").Envelope.Threading
	reply := build(t, delivery(), "Message-ID: <2@example.com>\r\nSubject: =?utf-8?B?5Zue5aSN77ya?= [club]  Lunch\r\n on friday\r\n\r\n").Envelope.Threading
	if original.Weak.Key != reply.Weak.Key || original.Weak.Search || !reply.Weak.Search {
		t.Errorf("the original has %+v, and the reply %+v", original.Weak, reply.Weak)
	}
}

// Nothing that is shown is lost with a key, so the message isn't marked as truncated for it.
func TestLongIDsHaveNoKeys(t *testing.T) {
	for length, want := range map[int]int{997: 1, 998: 0} {
		id := strings.Repeat("a", length)
		m := build(t, delivery(), "Message-ID: <"+id+">\r\nIn-Reply-To: <b"+id[1:]+">\r\nSubject: Re: Lunch\r\n\r\n")
		got := m.Envelope.Threading
		if (got.Own != "") != (want == 1) || len(got.Joins) != want || got.Weak.Search != (want == 0) {
			t.Errorf("IDs of %d characters give %+v", length, got)
		}
		if m.Envelope.Hints.Truncated {
			t.Errorf("IDs of %d characters mark it as truncated", length)
		}
	}
}

// The subject is cut after it is cleaned, so a long one and its reply still have the same key.
func TestLongSubject(t *testing.T) {
	long := strings.Repeat("Ā", 995)
	want := weakKey("subject:"+strings.Repeat("ā", 992), false)
	original := build(t, delivery(), "Subject: "+long+"\r\n\r\n")
	if got := original.Envelope.Threading.Weak; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if original.Envelope.Hints.Truncated {
		t.Error("the shorter key marks it as truncated")
	}
	want.Search = true
	if got := build(t, delivery(), "Subject: Re: "+long+"\r\n\r\n").Envelope.Threading.Weak; !reflect.DeepEqual(got, want) {
		t.Errorf("the reply has %+v", got)
	}
}

// The part that wasn't read may name the original, so the subject isn't searched for.
func TestTruncatedHeaderDoesNotSearch(t *testing.T) {
	got := build(t, delivery(), "Message-ID: <1@example.com>\r\nSubject: Re: Lunch\r\nX: "+strings.Repeat("x", 300_000)+"\r\n\r\n").Envelope.Threading
	if want := (contract.Threading{Own: "id:1@example.com", Weak: weakKey("subject:lunch", false)}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// These are about as long as a header can be. Each takes milliseconds, or far longer if the work grows with the square of that.
func TestHostileSubjectsAreQuick(t *testing.T) {
	const n = 1 << 16
	for _, part := range []string{"re:", "re: ", "[a]", "[", "[]", "re[", "re[2]", "(1", "^1", "1", ":", "：", "[a] fwd：", "re"} {
		start := time.Now()
		cleanSubject(strings.Repeat(part, n))
		cleanSubject("re" + strings.Repeat(part, n) + ":")
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("many of %q take %v", part, took)
		}
	}
}

// The most of everything else that an email can have, each as long as it can be, still leaves an envelope that core takes.
func TestThreadKeysNeverMakeTheEnvelopeTooLong(t *testing.T) {
	long := func(n int) string { return strings.Repeat("🙂", n) }
	keys := contract.Threading{Own: long(1000), Joins: slices.Repeat([]string{long(1000)}, 10), Weak: weakKey(long(1000), false)}
	person := contract.Participant{Role: contract.RoleTo, Name: long(500), Address: contract.Address{Kind: Kind, Value: long(1000)}}
	for name, tc := range map[string]struct {
		files int
		keep  bool
	}{
		"few files":      {10, true},
		"the most files": {1000, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := Email{typekit.Message{
				Envelope: contract.Envelope{DedupeKey: strings.Repeat("0", 64), DeliveryID: strings.Repeat("d", 256), Direction: contract.DirectionIn,
					SortAt: received, SenderVerified: contract.VerifiedUnknown, Title: long(1000), Preview: long(500), Threading: keys,
					Participants: slices.Repeat([]contract.Participant{person}, 1000)},
				Content: contract.Content{Detail: []byte(`{"verdicts":{"spf":"x","dkim":"x","dmarc":"x","spam":"x","virus":"x"}}`), DetailSchema: DetailSchema},
			}}
			for i := range tc.files {
				e.message.Files = append(e.message.Files, typekit.File{ID: fmt.Sprintf("p%d", 1000+i), Role: contract.FileAttachment, Name: strings.Repeat(`"`, body.MaxName)})
			}
			m, err := e.Message(slices.Repeat([]string{long(1000)}, 100))
			if err != nil {
				t.Fatal(err)
			}
			check(t, m)
			if kept := m.Envelope.Threading.Own != ""; kept != tc.keep {
				t.Errorf("the keys are kept: %v", kept)
			}
			if len(m.Envelope.Participants) == 0 {
				t.Error("no participant is left")
			}
			if !reflect.DeepEqual(e.message.Envelope.Threading, keys) {
				t.Error("the message for one account changed the email")
			}
		})
	}
}
