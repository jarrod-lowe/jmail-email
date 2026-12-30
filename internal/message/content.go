package message

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"

	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"

	"github.com/jarrod-lowe/jmail-email/internal/body"
)

// The files for what is too long for content.json. The IDs of an email's own files begin with a p and a digit, and
// body.MaxFiles leaves room for these two and the raw email.
const (
	htmlFile = "html"
	textFile = "text"
)

// content puts what the email says into c, which has the rest, and gives the files. If it is all too long for core, the
// HTML goes into a file, and clients show the text. If that is still too long, the text is cut, and all of it is in a file.
func (t *trimmer) content(b body.Body, c contract.Content) (contract.Content, []typekit.File, error) {
	c.ContractVersion = contract.Version // as typekit does, so that it counts
	room, err := roomIn(c)
	if err != nil {
		return c, nil, err
	}
	c.Display = contract.Display{Text: b.Text, HTML: b.HTML}
	c.Text.Body, c.Text.Full = b.Short, b.Text

	var files []typekit.File
	texts := 2*size(b.Text) + size(b.Short)
	if b.HTML != "" && texts+size(b.HTML) > room {
		t.cut = true
		c.Display.HTML = ""
		files = append(files, bodyFile(htmlFile, "text/html", b.HTML))
	}
	if texts > room {
		t.cut = true
		c.Text.Body = fitting(b.Short, room/3)
		c.Text.Full = fitting(b.Text, (room-size(c.Text.Body))/2)
		c.Display.Text = c.Text.Full
		files = append(files, bodyFile(textFile, "text/plain", b.Text))
	}
	for _, f := range b.Files {
		files = append(files, typekit.File{
			ID: f.ID, Role: f.Role, Name: f.Name, MediaType: f.MediaType, Charset: f.Charset, Data: f.Content,
		})
	}
	return c, files, nil
}

func bodyFile(id, mediaType, text string) typekit.File {
	return typekit.File{ID: id, Role: contract.FileBody, MediaType: mediaType, Charset: "utf-8", Data: []byte(text)}
}

// roomIn gives how many bytes are left in content.json for the texts and the HTML, as JSON without their quotes.
func roomIn(c contract.Content) (int, error) {
	c.Display.HTML = "x" // or its name wouldn't count
	data, err := json.Marshal(c)
	if err != nil {
		return 0, errors.New("content.json can't be written as JSON") // the cause could have a value in it
	}
	return contract.MaxContentBytes - len(data) + len(c.Display.HTML), nil
}

// size gives the length of a text as JSON, where some characters take more bytes. Its quotes don't count.
func size(text string) int {
	quoted, _ := jsontext.AppendQuote(nil, text) // the error is for bad UTF-8, which body never gives
	return len(quoted) - len(`""`)
}

// fitting gives as much of the beginning of a text as takes at most so many bytes as JSON. No character is cut in two.
func fitting(text string, most int) string {
	for i, r := range text {
		if most -= size(string(r)); most < 0 {
			return text[:i]
		}
	}
	return text
}
