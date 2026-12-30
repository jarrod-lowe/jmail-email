// Package verdict says how far an email can be trusted, from what SES found when it received it.
//
// Only the verdicts in ses-mail's event count. The ones in the email's own headers are never read, because a
// sender can forge them.
package verdict

import (
	"errors"
	"strings"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// SES is what SES found, as ses-mail's event gives it. SPF and DKIM aren't here, because on their own they say
// nothing about the From address: DMARC is what ties them to it.
type SES struct {
	DMARC       string
	DMARCPolicy string // what the sender's domain asks for when DMARC fails; empty if SES gave none
	Spam        string
	Virus       string
}

// Result is what the verdicts mean for the email.
type Result struct {
	SenderVerified contract.Verified
	Suspect        bool // there is a reason not to trust it
	Scan           Scan
}

// Scan is what the spam and virus checks found together.
type Scan string

// The findings.
const (
	Clean     Scan = "clean"
	Spam      Scan = "spam"
	Virus     Scan = "virus"
	Unsure    Scan = "unsure"    // SES checked, but couldn't tell
	Unchecked Scan = "unchecked" // a check didn't work, or gave an answer we don't know
)

// Judge works out the Result. A missing verdict is an error, so that the email is set aside and not guessed at.
// The error names the verdict and has nothing from the email.
func Judge(ses SES, h header.Header) (Result, error) {
	var missing []string
	for _, v := range []struct{ name, value string }{{"DMARC", ses.DMARC}, {"spam", ses.Spam}, {"virus", ses.Virus}} {
		if v.value == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) > 0 {
		return Result{}, errors.New("no verdict from SES for " + strings.Join(missing, ", "))
	}

	scan := scanned(ses.Spam, ses.Virus)
	return Result{
		SenderVerified: verified(ses.DMARC, h),
		// This leaves out the From address, or a sender could avoid it by writing a strange one.
		Suspect: scan == Spam || scan == Virus || is(ses.DMARC, "FAIL") &&
			(is(ses.DMARCPolicy, "quarantine") || is(ses.DMARCPolicy, "reject")),
		Scan: scan,
	}, nil
}

// verified vouches for the From address only if it is surely the one that SES checked.
func verified(dmarc string, h header.Header) contract.Verified {
	_, sole := h.SoleFrom()
	switch {
	case sole && is(dmarc, "PASS"):
		return contract.VerifiedYes
	case sole && is(dmarc, "FAIL"):
		return contract.VerifiedNo
	}
	return contract.VerifiedUnknown
}

// scanned gives the worst finding. Clean needs both to pass, so a value that SES adds later is never clean.
func scanned(spam, virus string) Scan {
	known := func(v string) bool { return is(v, "PASS") || is(v, "GRAY") }
	switch {
	case is(virus, "FAIL"):
		return Virus
	case is(spam, "FAIL"):
		return Spam
	case !known(spam) || !known(virus):
		return Unchecked
	case is(spam, "GRAY") || is(virus, "GRAY"):
		return Unsure
	}
	return Clean
}

// is ignores case, as ses-mail does.
func is(value, want string) bool {
	return strings.EqualFold(value, want)
}
