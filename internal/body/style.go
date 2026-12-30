package body

import (
	"bytes"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tdewolff "github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

const (
	maxStyle  = 4096  // bytes in one style. Real ones have a few hundred
	maxNumber = 10000 // in a style, whatever its unit
	maxCloser = 2     // pixels that letter-spacing may take off
)

// fontName is all that a quoted text is for.
var fontName = regexp.MustCompile(`^("[\pL\pN ._-]*"|'[\pL\pN ._-]*')$`)

// properties are those that may stay. None can put something over what is outside the element's box, once its
// numbers can't be negative (but for a little letter-spacing) and the box scrolls, and none loads anything without
// a function.
var properties = func() map[string]bool {
	all := map[string]bool{}
	for _, p := range strings.Fields(`background-color border border-collapse border-color border-radius border-spacing
		border-style border-width box-sizing caption-side clear color direction display empty-cells float font font-family
		font-size font-style font-variant font-weight height letter-spacing line-height list-style list-style-position
		list-style-type margin max-height max-width min-height min-width opacity overflow overflow-wrap padding table-layout
		text-align text-decoration text-decoration-color text-decoration-line text-decoration-style text-indent text-overflow
		text-transform vertical-align visibility white-space width word-break word-spacing word-wrap`) {
		all[p] = true
	}
	for _, side := range []string{"top", "right", "bottom", "left"} {
		for _, p := range []string{"margin-" + side, "padding-" + side, "border-" + side,
			"border-" + side + "-color", "border-" + side + "-style", "border-" + side + "-width"} {
			all[p] = true
		}
	}
	for _, corner := range []string{"top-left", "top-right", "bottom-left", "bottom-right"} {
		all["border-"+corner+"-radius"] = true
	}
	return all
}()

// safeStyle gives the declarations of a style attribute that are safe. They lose "!important", which could
// overrule the client's own style sheet.
func safeStyle(style string) string {
	if len(style) > maxStyle {
		return ""
	}
	var out strings.Builder
	p := css.NewParser(tdewolff.NewInputString(style), true)
	for {
		kind, _, name := p.Next()
		if kind == css.ErrorGrammar && !p.HasParseError() {
			return out.String()
		}
		if kind != css.DeclarationGrammar {
			continue
		}
		if d, _ := safeDeclaration(string(name), p.Values()); d != "" {
			out.WriteString(d + ";")
		}
	}
}

// safeDeclaration writes a declaration again if it is safe, without its "!". The word after that comes apart.
func safeDeclaration(property string, tokens []css.Token) (declaration, word string) {
	if n := len(tokens); n > 2 && string(tokens[n-2].Data) == "!" {
		tokens, word = tokens[:n-2], string(tokens[n-1].Data)
	}
	if property == "background" {
		property, tokens = "background-color", onlyColour(tokens)
	}
	if value, ok := safeValue(property, tokens); ok && properties[property] {
		return property + ":" + value, word
	}
	return "", ""
}

// notColours are the other words that a background may have.
var notColours = strings.Fields(`auto border-box bottom center contain content-box cover fixed left local no-repeat none
	padding-box repeat repeat-x repeat-y right round scroll space top`)

// onlyColour gives the colour of a background, without its picture. Nothing depends on it being a real colour, as
// safeValue still has to agree.
func onlyColour(tokens []css.Token) []css.Token {
	depth := 0
	for i, t := range tokens {
		switch t.TokenType {
		case css.FunctionToken:
			if depth++; depth > 1 {
				continue
			}
			switch strings.ToLower(string(t.Data)) {
			case "rgb(", "rgba(", "hsl(", "hsla(":
				for end := i; end < len(tokens); end++ {
					if tokens[end].TokenType == css.RightParenthesisToken {
						return tokens[i : end+1]
					}
				}
			}
		case css.RightParenthesisToken:
			depth--
		case css.HashToken:
			if depth == 0 {
				return tokens[i : i+1]
			}
		case css.IdentToken:
			if depth == 0 && !slices.Contains(notColours, strings.ToLower(string(t.Data))) {
				return tokens[i : i+1]
			}
		}
	}
	return nil
}

// safeValue writes the value again if each token of it is harmless: words, positive numbers, quoted names and
// colours. Escapes are refused, as no real email needs them.
func safeValue(property string, tokens []css.Token) (string, bool) {
	var value strings.Builder
	open := false
	for _, t := range tokens {
		if bytes.IndexByte(t.Data, '\\') >= 0 {
			return "", false
		}
		switch t.TokenType {
		case css.IdentToken, css.HashToken, css.CommaToken, css.WhitespaceToken:
		case css.NumberToken, css.PercentageToken, css.DimensionToken:
			end := tdewolff.Number(t.Data)
			n, err := strconv.ParseFloat(string(t.Data[:end]), 64)
			closer := property == "letter-spacing" && n >= -maxCloser && strings.EqualFold(string(t.Data[end:]), "px")
			if err != nil || t.Data[0] == '-' && !closer || n > maxNumber {
				return "", false
			}
		case css.StringToken:
			if !fontName.Match(t.Data) {
				return "", false
			}
		case css.DelimToken:
			if string(t.Data) != "/" {
				return "", false
			}
		case css.FunctionToken:
			switch strings.ToLower(string(t.Data)) {
			case "rgb(", "rgba(", "hsl(", "hsla(":
			default:
				return "", false
			}
			if open {
				return "", false
			}
			open = true
		case css.RightParenthesisToken:
			if !open {
				return "", false
			}
			open = false
		default:
			return "", false
		}
		value.Write(t.Data)
	}
	return value.String(), value.Len() > 0 && !open
}
