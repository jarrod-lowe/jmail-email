package verdict

import (
	"bufio"
	"strings"
	"testing"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-email/internal/header"
)

const (
	oneFrom  = "From: Alice <alice@example.com>\r\n"
	twoFroms = oneFrom + "From: bob@example.com\r\n"
)

// parse reads a header block, which must not fail.
func parse(t *testing.T, block string) header.Header {
	t.Helper()
	h, err := header.Read(bufio.NewReader(strings.NewReader(block + "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestSender(t *testing.T) {
	const yes, no, unknown = contract.VerifiedYes, contract.VerifiedNo, contract.VerifiedUnknown
	tests := []struct {
		name, dmarc, policy, block string
		verified                   contract.Verified
		suspect                    bool
	}{
		{"pass", "PASS", "reject", oneFrom, yes, false},
		{"pass, in lower case", "pass", "", oneFrom, yes, false},
		{"grey", "GRAY", "reject", oneFrom, unknown, false},
		{"processing failed", "PROCESSING_FAILED", "reject", oneFrom, unknown, false},
		{"not a value we know", "NEW", "reject", oneFrom, unknown, false},

		{"fail, reject", "FAIL", "reject", oneFrom, no, true},
		{"fail, quarantine", "FAIL", "quarantine", oneFrom, no, true},
		{"fail, in another case", "Fail", "REJECT", oneFrom, no, true},
		{"fail, policy none", "FAIL", "none", oneFrom, no, false},
		{"fail, no policy", "FAIL", "", oneFrom, no, false},
		{"fail, not a policy we know", "FAIL", "new", oneFrom, no, false},

		{"pass, two Froms", "PASS", "reject", twoFroms, unknown, false},
		{"pass, no From", "PASS", "reject", "", unknown, false},
		{"fail, two Froms", "FAIL", "reject", twoFroms, unknown, true},
		{"fail, no From", "FAIL", "quarantine", "", unknown, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Judge(SES{DMARC: tt.dmarc, DMARCPolicy: tt.policy, Spam: "PASS", Virus: "PASS"}, parse(t, tt.block))
			want := Result{SenderVerified: tt.verified, Suspect: tt.suspect, Scan: Clean}
			if err != nil || got != want {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestScan(t *testing.T) {
	tests := []struct {
		spam, virus string
		scan        Scan
		suspect     bool
	}{
		{"PASS", "PASS", Clean, false},
		{"pass", "Pass", Clean, false},

		{"FAIL", "PASS", Spam, true},
		{"fail", "PASS", Spam, true},
		{"FAIL", "GRAY", Spam, true},
		{"FAIL", "PROCESSING_FAILED", Spam, true},
		{"FAIL", "NEW", Spam, true},

		{"PASS", "FAIL", Virus, true},
		{"PASS", "fail", Virus, true},
		{"FAIL", "FAIL", Virus, true},
		{"GRAY", "FAIL", Virus, true},
		{"PROCESSING_FAILED", "FAIL", Virus, true},
		{"NEW", "FAIL", Virus, true},

		{"PROCESSING_FAILED", "PASS", Unchecked, false},
		{"PASS", "PROCESSING_FAILED", Unchecked, false},
		{"PROCESSING_FAILED", "GRAY", Unchecked, false},
		{"GRAY", "PROCESSING_FAILED", Unchecked, false},
		{"NEW", "PASS", Unchecked, false},
		{"PASS", "NEW", Unchecked, false},
		{"GRAY", "NEW", Unchecked, false},

		{"GRAY", "PASS", Unsure, false},
		{"PASS", "GRAY", Unsure, false},
		{"gray", "gray", Unsure, false},
	}
	for _, tt := range tests {
		t.Run("spam "+tt.spam+", virus "+tt.virus, func(t *testing.T) {
			got, err := Judge(SES{DMARC: "PASS", Spam: tt.spam, Virus: tt.virus}, parse(t, oneFrom))
			want := Result{SenderVerified: contract.VerifiedYes, Suspect: tt.suspect, Scan: tt.scan}
			if err != nil || got != want {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestMissing(t *testing.T) {
	tests := []struct {
		name string
		ses  SES
		want string
	}{
		{"DMARC", SES{Spam: "PASS", Virus: "PASS"}, "no verdict from SES for DMARC"},
		{"spam, though there is a virus", SES{DMARC: "PASS", Virus: "FAIL"}, "no verdict from SES for spam"},
		{"virus, though it is spam", SES{DMARC: "PASS", Spam: "FAIL"}, "no verdict from SES for virus"},
		{"all", SES{DMARCPolicy: "reject"}, "no verdict from SES for DMARC, spam, virus"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Judge(tt.ses, parse(t, oneFrom))
			if err == nil || err.Error() != tt.want || got != (Result{}) {
				t.Errorf("got %+v, %v, want the error %q", got, err, tt.want)
			}
		})
	}
}

// A sender can write these headers, so they must change nothing, whichever way they disagree with SES.
func TestForged(t *testing.T) {
	forge := func(result string) string {
		return "Authentication-Results: amazonses.com; spf=" + result + "; dkim=" + result + "; dmarc=" + result +
			" header.from=example.com;\r\n" +
			"X-SES-Spam-Verdict: " + strings.ToUpper(result) + "\r\n" +
			"X-SES-Virus-Verdict: " + strings.ToUpper(result) + "\r\n"
	}
	tests := []struct {
		name, forged string
		ses          SES
		want         Result
	}{
		{"pass", forge("pass"), SES{DMARC: "FAIL", DMARCPolicy: "reject", Spam: "FAIL", Virus: "FAIL"},
			Result{SenderVerified: contract.VerifiedNo, Suspect: true, Scan: Virus}},
		{"fail", forge("fail"), SES{DMARC: "PASS", DMARCPolicy: "reject", Spam: "PASS", Virus: "PASS"},
			Result{SenderVerified: contract.VerifiedYes, Scan: Clean}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := parse(t, tt.forged+oneFrom)
			if len(h.Fields) != 4 {
				t.Fatalf("the forged headers weren't read: %+v", h.Fields)
			}
			if got, err := Judge(tt.ses, h); err != nil || got != tt.want {
				t.Errorf("got %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}
	t.Run("pass, but SES gave none", func(t *testing.T) {
		if got, err := Judge(SES{}, parse(t, forge("pass")+oneFrom)); err == nil {
			t.Errorf("got %+v, want an error", got)
		}
	})
}
