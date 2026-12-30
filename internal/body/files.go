package body

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"
	"github.com/jhillyerd/enmime/v2"
	"github.com/jhillyerd/enmime/v2/mediatype"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-email/internal/header"
)

const (
	// MaxFiles leaves room among the 1,000 files that core takes for the original, and for a text and an HTML that
	// are too long for core's content.json.
	MaxFiles = 997
	// MaxName is the most bytes in a file's name: all that common filesystems take. The contract allows more.
	MaxName = 255

	maxEnding     = 20 // of a name that is too long, in bytes
	generalType   = "application/octet-stream"
	attachedEmail = "message/rfc822"
)

// File is an attachment, or a picture that the HTML shows.
type File struct {
	ID        string // from its place in the email, so it is the same each time that the email is read
	Role      contract.FileRole
	Name      string // empty if it has none. Two files may have the same
	MediaType string // without parameters. For a picture that the HTML shows, it is what the content is
	Charset   string // of a text, if the sender gave it or it could be told
	SHA256    string // of Content, in lowercase hex
	Content   []byte // not to be changed
}

var (
	validType    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]*/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]*$`)
	validCharset = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,39}$`)
	shownFile    = regexp.MustCompile(`data-file="([^"]*)"`) // it can't be in a text, where quotes are escaped
	folders      = strings.NewReplacer("/", "_", `\`, "_")
)

// vague types say only that there is a file.
var vague = map[string]bool{
	generalType: true, "application/binary": true, "application/download": true, "application/force-download": true,
	"application/octetstream": true, "application/unknown": true, "application/x-binary": true,
	"application/x-download": true, "application/x-force-download": true, "application/x-octet-stream": true,
	"application/x-unknown": true, "binary/octet-stream": true, "unknown/unknown": true,
}

func partID(p *enmime.Part) string { return "p" + strings.ReplaceAll(p.PartID, ".", "-") }

// leaves gives the parts with content, in order.
func leaves(root *enmime.Part) []*enmime.Part {
	return root.DepthMatchAll(func(p *enmime.Part) bool { return p.FirstChild == nil })
}

// pictures finds the pictures that HTML may show, by their content IDs.
func pictures(root *enmime.Part) map[string][]*enmime.Part {
	found := map[string][]*enmime.Part{}
	for _, p := range leaves(root) {
		// enmime's own ContentID has spaces for its plus signs.
		id := strings.Trim(p.Header.Get("Content-ID"), "<> \t")
		if id == "" || pictureType(p.Content) == "" {
			continue
		}
		unescaped, err := url.PathUnescape(id)
		if err != nil {
			unescaped = id
		}
		found[id] = append(found[id], p)
		if unescaped != id {
			found[unescaped] = append(found[unescaped], p)
		}
	}
	return found
}

// near gives the ID of the file with the picture that page means by a content ID. If an email has versions that each
// have a picture with that ID, it is the one in the smallest multipart that has the page too.
func near(page *enmime.Part, pictures map[string][]*enmime.Part) func(cid string) string {
	found := map[string]string{} // as a page may ask for the same one very often
	return func(cid string) string {
		id, ok := found[cid]
		if !ok && len(pictures[cid]) > 0 {
			around := map[*enmime.Part]int{}
			for p := page; p != nil; p = p.Parent {
				around[p] = len(around)
			}
			best := len(around)
			for _, picture := range pictures[cid] {
				p := picture
				for p.Parent != nil && around[p] == 0 { // no picture is the page, which has 0
					p = p.Parent
				}
				if around[p] < best {
					id, best = partID(picture), around[p]
				}
			}
			found[cid] = id
		}
		return id
	}
}

// pictureType gives the type of a picture that is safe to show, going by its content as a browser does.
func pictureType(content []byte) string {
	switch kind := http.DetectContentType(content); kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return kind
	}
	return ""
}

// files gives all that isn't the text of the email, or another version of it. page is the HTML that will be shown.
func (w *walker) files(root *enmime.Part, page string) []File {
	shown := map[string]bool{}
	for _, m := range shownFile.FindAllStringSubmatch(page, -1) {
		shown[m[1]] = true
	}
	parts := leaves(root)
	if w.cut { // the last may not be whole
		parts = parts[:len(parts)-1]
	}

	var files []File
	calendars := map[[sha256.Size]byte]bool{}
	for _, p := range parts { // those that aren't an alternative come first, as they have the better names
		if isCalendar(p) && !isVersion(p) {
			calendars[calendarHash(p)] = true
		}
	}
	for _, p := range parts {
		inline := shown[partID(p)]
		if !inline && !w.isFile(p) {
			continue
		}
		w.note(p)
		if !inline && isCalendar(p) && isVersion(p) {
			hash := calendarHash(p)
			if calendars[hash] {
				continue
			}
			calendars[hash] = true
		}
		files = append(files, w.file(p, inline))
	}
	return files
}

// isFile says whether to keep a part that the HTML doesn't show as a picture.
func (w *walker) isFile(p *enmime.Part) bool {
	kind := p.ContentType
	switch {
	case p.FileName == "" && len(p.Content) == 0, p.Boundary != "" && len(p.Content) == 0:
		return false
	case p.Parent != nil && p.Parent.ContentType == "multipart/signed" && strings.HasSuffix(kind, "-signature"):
		return false // the original has it
	case isAttached(p), isCalendar(p):
		return true
	case isVersion(p):
		return false
	case p.FileName != "":
		return true
	case w.seen[p]:
		return false
	}
	return !(kind == "text/plain" || kind == "text/html") || !inAlternative(p)
}

// isVersion says whether p is one of the versions of a text. Those have names now and then, which say nothing.
func isVersion(p *enmime.Part) bool {
	return p.Parent != nil && p.Parent.ContentType == "multipart/alternative" && strings.HasPrefix(p.ContentType, "text/") &&
		!isAttached(p)
}

// isAttached says whether p, or a multipart that it is in, is marked as an attachment. The text has nothing of those.
func isAttached(p *enmime.Part) bool {
	for ; p != nil; p = p.Parent {
		if strings.EqualFold(p.Disposition, "attachment") {
			return true
		}
	}
	return false
}

func inAlternative(p *enmime.Part) bool {
	for p = p.Parent; p != nil; p = p.Parent {
		if p.ContentType == "multipart/alternative" {
			return true
		}
	}
	return false
}

func isCalendar(p *enmime.Part) bool {
	return p.ContentType == "text/calendar" || p.ContentType == "application/ics"
}

// calendarHash leaves out the last line end, which a part has or not by how it was encoded.
func calendarHash(p *enmime.Part) [sha256.Size]byte { return sha256.Sum256(bytes.TrimSpace(p.Content)) }

func (w *walker) file(p *enmime.Part, inline bool) File {
	hash := sha256.Sum256(p.Content)
	f := File{ID: partID(p), Role: contract.FileAttachment, SHA256: hex.EncodeToString(hash[:]), Content: p.Content}
	f.MediaType, f.Charset = fileType(p)
	if inline {
		f.Role, f.MediaType, f.Charset = contract.FileInline, pictureType(p.Content), ""
	}
	f.Name = fileName(p.FileName)
	if f.Name == "" && f.MediaType == attachedEmail && time.Now().Before(w.deadline) {
		subject, err := header.ReadSubject(bufio.NewReader(bytes.NewReader(p.Content)))
		if err == nil && subject != "" {
			f.Name = fileName(folders.Replace(subject) + ".eml")
		}
	}
	return f
}

// fileType gives the type that the sender gave, or what the content is if that says nothing.
func fileType(p *enmime.Part) (kind, charset string) {
	_, params, _, _ := mediatype.Parse(p.Header.Get("Content-Type")) // the parser has seen it, but not kept all
	kind = p.ContentType
	switch {
	case kind == "" && p.Parent != nil && p.Parent.ContentType == "multipart/digest":
		return attachedEmail, ""
	case vague[kind] || len(kind) > 127 || !validType.MatchString(kind):
		if len(p.Content) == 0 {
			return generalType, ""
		}
		kind, params, _, _ = mediatype.Parse(mimetype.Detect(p.Content).String())
	}
	charset, _, _ = strings.Cut(params["charset"], ";")
	if !strings.HasPrefix(kind, "text/") || !validCharset.MatchString(charset) {
		charset = ""
	}
	return kind, charset
}

// fileName makes a name safe to save under and to read: on one line, with no folders, and with nothing that hides
// what it ends in.
func fileName(name string) string {
	name = strings.Join(strings.Fields(tidy(name)), " ")
	name = strings.TrimSpace(name[strings.LastIndexAny(name, `/\`)+1:])
	if name == "." || name == ".." {
		return ""
	}
	if len(name) <= MaxName {
		return name
	}
	ending := ""
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 && len(name)-dot <= maxEnding {
		name, ending = name[:dot], name[dot:]
	}
	end := MaxName - len(ending)
	for !utf8.RuneStart(name[end]) {
		end--
	}
	return strings.TrimSpace(name[:end]) + ending
}
