package message

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/publicsuffix"

	"github.com/jarrod-lowe/jmail-core/contract"

	"github.com/jarrod-lowe/jmail-email/internal/header"
)

// The lists are ours, and short. Those of the Go libraries have thousands of entries, and some would make a company into
// a person, such as google.com. To know another role or provider, add it here.

// roles are what the part of an address before the @ is, or has as a word, if no one person has it. A word that is also a
// name, such as jobs, doesn't belong here. A "-" is any one character that isn't a letter or a digit.
var roles = []string{
	"no-reply", "noreply", "do-not-reply", "donotreply",
	"info", "hello", "contact", "enquiries", "enquiry", "inquiries", "admin", "office", "reception",
	"support", "help", "helpdesk", "service", "customerservice", "feedback",
	"sales", "order", "orders", "bookings", "reservations", "shipping", "delivery", "returns",
	"billing", "accounts", "invoice", "invoices", "payments", "receipts",
	"news", "newsletter", "newsletters", "marketing", "offers",
	"notification", "notifications", "alert", "alerts", "updates",
	"mailer-daemon", "postmaster", "webmaster",
}

// personalDomains are where people have their own mailboxes. Providers that have closed aren't here.
var personalDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true,
	"outlook.com": true, "msn.com": true,
	"ymail.com": true, "rocketmail.com": true, "aol.com": true,
	"icloud.com": true, "me.com": true, "mac.com": true,
	"proton.me": true, "protonmail.com": true, "pm.me": true,
	"fastmail.com": true, "fastmail.fm": true, "tutanota.com": true, "tuta.com": true,

	// Internet providers in New Zealand
	"xtra.co.nz": true, "slingshot.co.nz": true, "orcon.net.nz": true, "inspire.net.nz": true, "actrix.co.nz": true,
	"snap.net.nz": true, "kinect.co.nz": true,
}

// personalNames are the providers with a domain in many countries, such as hotmail.co.nz.
var personalNames = map[string]bool{"hotmail": true, "live": true, "yahoo": true, "gmx": true}

// sender guesses what sort of sender the email has, and says whether a program sent it by itself. It believes the headers,
// which a stranger wrote. It never says that an email is a notification, as that takes knowing the service that sent it.
func sender(h header.Header) (kind contract.SenderKind, automatic bool) {
	submitted := h.Keyword("Auto-Submitted") // RFC 3834
	replied := submitted == "auto-replied"
	kind = kindOf(h, replied)
	// Bulk email is all sent by programs, so saying it again would tell nobody anything.
	return kind, replied || submitted != "" && submitted != "no" && kind != contract.SenderBulk
}

func kindOf(h header.Header, replied bool) contract.SenderKind {
	if isBulk(h, replied) {
		return contract.SenderBulk
	}
	if len(h.From) != 1 {
		return contract.SenderUnknown
	}
	at := strings.LastIndexByte(h.From[0].Value, '@')
	local, domain := h.From[0].Value[:at], h.From[0].Value[at+1:]
	switch {
	case isRole(local):
		return contract.SenderOrganisation
	case isPersonal(domain):
		return contract.SenderPerson
	}
	return contract.SenderUnknown // such as somebody at work
}

// isBulk says if the email went to many people. An automatic reply can have a Precedence too, as Gmail's holiday replies
// do, but went to one.
func isBulk(h header.Header, replied bool) bool {
	if h.First("List-Unsubscribe") != "" || h.First("List-Id") != "" {
		return true
	}
	precedence := h.Keyword("Precedence")
	return !replied && (precedence == "bulk" || precedence == "list")
}

// isRole takes the part of an address before the @. What is after a + is left out, as people choose that themselves. So is
// a number at either end of a word, as in orders2.
func isRole(local string) bool {
	local, _, _ = strings.Cut(local, "+")
	words := strings.FieldsFunc(local, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, word := range words {
		words[i] = strings.Trim(word, "0123456789")
	}
	all := "-" + strings.Join(words, "-") + "-"
	return slices.ContainsFunc(roles, func(role string) bool { return strings.Contains(all, "-"+role+"-") })
}

func isPersonal(domain string) bool {
	if personalDomains[domain] {
		return true
	}
	name, ending, _ := strings.Cut(domain, ".")
	if !personalNames[name] {
		return false
	}
	suffix, official := publicsuffix.PublicSuffix(domain)
	return official && suffix == ending
}
