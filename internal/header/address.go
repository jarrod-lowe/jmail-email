package header

import (
	"net/mail"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"github.com/jarrod-lowe/jmail-email/internal/charset"
)

// Address is somebody in a header. Value is a NormalAddress, and Name is for showing.
type Address struct {
	Name, Value string
}

// maxName is the longest name in DNS, in bytes.
const maxName = 253

// Domains gives the address's domain and each one above it that has the same owner, the nearest first. It stops below a
// public suffix, such as co.nz or github.io, as anybody can have a name there. There are none if the domain can't be a
// name in DNS.
func (a Address) Domains() []string {
	domain := a.Value[strings.LastIndexByte(a.Value, '@')+1:]
	if len(domain) > maxName || slices.Contains(strings.Split(domain, "."), "") || strings.HasPrefix(domain, "[") ||
		strings.ContainsFunc(domain, charset.NotASCII) { // the list has only ASCII, so it would miss a suffix
		return nil
	}
	if _, err := netip.ParseAddr(domain); err == nil {
		return nil
	}
	all := []string{domain}
	top, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil { // it is a public suffix itself
		return all
	}
	for domain != top {
		_, domain, _ = strings.Cut(domain, ".")
		all = append(all, domain)
	}
	return all
}

// special is what a local part may have only in quotes, and a domain not at all.
const special = "\"(),:;<>@[\\]"

// maxDomain is the longest domain that is converted, as the time that takes grows with the square. DNS allows
// 253 bytes in ASCII.
const maxDomain = 1024

var (
	quotedLocal = regexp.MustCompile(`^"((?:[^"\\]|\\.)+)"$`)
	escaped     = regexp.MustCompile(`\\(.)`)
	quote       = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

	// domains accepts what is used, such as underscores, and not only what the standards allow.
	domains = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false), idna.CheckHyphens(false))
)

// NormalAddress gives the one form in which an address is stored and compared: in lower case, with an
// internationalised domain in ASCII, and with quotes only if it needs them. A +tag stays. ok is false if it
// isn't a local part, an @ and a domain.
func NormalAddress(address string) (normal string, ok bool) {
	at := strings.LastIndexByte(address, '@')
	if at < 0 || !utf8.ValidString(address) || strings.ContainsFunc(address, unicode.IsControl) {
		return "", false
	}
	local, domain := lower(address[:at]), lower(address[at+1:])

	if match := quotedLocal.FindStringSubmatch(local); match != nil {
		local = escaped.ReplaceAllString(match[1], "$1")
		if hasSpecial(local) {
			local = `"` + quote.Replace(local) + `"`
		}
	} else if local == "" || hasSpecial(local) {
		return "", false
	}

	if literal, isLiteral := strings.CutPrefix(domain, "["); isLiteral {
		literal, closed := strings.CutSuffix(literal, "]")
		if !closed || hasSpecial(strings.ReplaceAll(literal, ":", "")) {
			return "", false
		}
		return local + "@" + domain, true
	}
	if domain == "" || hasSpecial(domain) {
		return "", false
	}
	if len(domain) <= maxDomain {
		if ascii, err := domains.ToASCII(domain); err == nil && ascii != "" && !hasSpecial(ascii) {
			domain = ascii
		}
	}
	return local + "@" + domain, true
}

func hasSpecial(s string) bool {
	return strings.ContainsAny(s, special) || strings.ContainsFunc(s, unicode.IsSpace)
}

// lower is strings.ToLower, but no other character becomes an ASCII one, such as the Kelvin sign a k. That
// would make one person's address into another's.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if l := unicode.ToLower(r); charset.NotASCII(l) || !charset.NotASCII(r) {
			return l
		}
		return r
	}, s)
}

// entry is one part of a list, as written and without its comments.
type entry struct {
	whole, bare string
}

// entries splits a list at each comma or semicolon that isn't in quotes or a comment. A quote or bracket that
// nothing closes is only a character.
func entries(list string) []entry {
	quotes, comments := pairs(list)
	var all []entry
	var bare strings.Builder
	start := 0
	for i := 0; i < len(list); i++ {
		if end := quotes[i]; end > 0 {
			bare.WriteString(list[i : end+1])
			i = end
		} else if end := comments[i]; end > 0 {
			bare.WriteByte(' ')
			i = end
		} else if list[i] == ',' || list[i] == ';' {
			all = append(all, entry{list[start:i], bare.String()})
			bare.Reset()
			start = i + 1
		} else {
			bare.WriteByte(list[i])
		}
	}
	return append(all, entry{list[start:], bare.String()})
}

// pairs gives where each quote and round bracket would close, if something closes it. It looks at each
// character once, as looking for the end of each one would take too long when there are many.
func pairs(list string) (quotes, comments map[int]int) {
	quotes, comments = map[int]int{}, map[int]int{}
	var open []int
	quote := -1
	for i := 0; i < len(list); i++ {
		switch list[i] {
		case '\\':
			i++
		case '"':
			if quote >= 0 {
				quotes[quote] = i
			}
			quote = i
		case '(':
			open = append(open, i)
		case ')':
			if len(open) > 0 {
				comments[open[len(open)-1]] = i
				open = open[:len(open)-1]
			}
		}
	}
	return quotes, comments
}

// asWritten hides encoded words from net/mail, which would decode some of the names that it gives and not the
// quoted ones. Nobody could then tell which are done. If the character that hides them is there already, it is doubled.
var (
	asWritten = strings.NewReplacer("=?", "\uE000?", "\uE000", "\uE000\uE000")
	shown     = strings.NewReplacer("\uE000?", "=?", "\uE000\uE000", "\uE000")
)

// parseList reads a valid list, and leaves the encoded words in its names.
func parseList(value string) ([]*mail.Address, error) {
	list, err := mail.ParseAddressList(asWritten.Replace(value))
	for _, a := range list {
		a.Name, a.Address = shown.Replace(a.Name), requote(shown.Replace(a.Address))
	}
	return list, err
}

// addresses reads a list. If any of it is wrong, it reads each entry alone, so that a bad one doesn't take the
// others with it.
func (d *decoder) addresses(value string) []Address {
	if strings.Trim(value, " \t") == "" {
		return nil
	}
	if list, err := parseList(value); err == nil {
		return d.normal(list)
	}
	d.lossy = true
	var all []Address
	for _, e := range entries(value) {
		list, err := parseList(e.whole)
		if err != nil {
			list = salvage(e.bare)
		}
		all = append(all, d.normal(list)...)
	}
	return all
}

var angleAddress = regexp.MustCompile(`<([^<>]*@[^<>]*)>`)

// salvage finds the address in an entry that isn't valid: the last in angle brackets, or else the only word
// with an @.
func salvage(entry string) []*mail.Address {
	if all := angleAddress.FindAllStringSubmatchIndex(entry, -1); all != nil {
		last := all[len(all)-1]
		return []*mail.Address{{Name: strings.Trim(entry[:last[0]], " \t\"<"), Address: strings.TrimSpace(entry[last[2]:last[3]])}}
	}
	var found []*mail.Address
	for _, word := range strings.Fields(entry) {
		if strings.Contains(word, "@") {
			found = append(found, &mail.Address{Address: strings.Trim(word, "<>()\"':")})
		}
	}
	if len(found) != 1 {
		return nil
	}
	return found
}

// normal leaves out what NormalAddress refuses. Names are decoded only here, so what is in an encoded word
// can't become an address.
func (d *decoder) normal(list []*mail.Address) []Address {
	var all []Address
	for _, a := range list {
		value, ok := NormalAddress(a.Address)
		if !ok {
			d.lossy = true
			continue
		}
		all = append(all, Address{Name: d.text(a.Name), Value: value})
	}
	return all
}

// requote puts quotes round a local part, as net/mail takes them off. Any that are left are part of the address.
// NormalAddress removes those that aren't needed.
func requote(address string) string {
	at := max(strings.LastIndexByte(address, '@'), 0)
	return `"` + quote.Replace(address[:at]) + `"` + address[at:]
}

// unambiguous says whether any parser would find the same single address in a From header. Strictness costs
// little: the sender is then only not known to be verified.
func (d *decoder) unambiguous(from string) bool {
	list, err := parseList(from)
	return err == nil && len(list) == 1 && !strings.ContainsFunc(list[0].Address, charset.NotASCII) &&
		strings.Count(from, "<") <= 1 && !strings.Contains(d.text(list[0].Name), "<") && // <...> in a name or a comment
		!(strings.Contains(from, ":") && strings.Contains(from, ";")) // a group
}
