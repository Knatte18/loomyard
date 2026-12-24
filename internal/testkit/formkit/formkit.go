// Package formkit reads the forms of a page's markup the way a browser would post them.
//
// A test that drives a server through the forms it drew posts what the page holds, not values it composes itself.
// The kit imports the standard library only.
package formkit

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var (
	formTag   = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	fieldTag  = regexp.MustCompile(`(?s)<textarea\b([^>]*)>(.*?)</textarea>|<select\b([^>]*)>(.*?)</select>|<input\b([^>]*)>`)
	optionTag = regexp.MustCompile(`<option\b([^>]*)>`)
	attrTag   = regexp.MustCompile(`([\w-]+)(?:="([^"]*)")?`)
)

// Form is one form of a page: the URL an htmx form posts to and the values a browser would send for its fields.
type Form struct {
	// Action is the form's hx-post URL, unescaped.
	Action string
	Values url.Values
}

// attrsOf returns the attributes of a tag's text;
// an attribute with no value reads as empty.
func attrsOf(text string) map[string]string {
	attrs := map[string]string{}
	for _, match := range attrTag.FindAllStringSubmatch(text, -1) {
		attrs[match[1]] = html.UnescapeString(match[2])
	}
	return attrs
}

// Parse returns every form of markup.
// A text field sends its value, and a checkbox its value when checked.
// A select sends the option it marks selected, or its first.
// A text area sends its text with the first line end dropped, as a parser drops it.
func Parse(markup string) []Form {
	var forms []Form
	for _, form := range formTag.FindAllStringSubmatch(markup, -1) {
		parsed := Form{Action: attrsOf(form[1])["hx-post"], Values: url.Values{}}
		for _, field := range fieldTag.FindAllStringSubmatch(form[2], -1) {
			switch {
			case strings.HasPrefix(field[0], "<textarea"):
				text := strings.TrimPrefix(html.UnescapeString(field[2]), "\n")
				parsed.Values.Add(attrsOf(field[1])["name"], text)
			case strings.HasPrefix(field[0], "<select"):
				chosen := ""
				for i, option := range optionTag.FindAllStringSubmatch(field[4], -1) {
					attrs := attrsOf(option[1])
					if _, selected := attrs["selected"]; selected || i == 0 {
						chosen = attrs["value"]
					}
				}
				parsed.Values.Add(attrsOf(field[3])["name"], chosen)
			default:
				attrs := attrsOf(field[5])
				if _, checked := attrs["checked"]; attrs["type"] == "checkbox" && !checked {
					continue
				}
				parsed.Values.Add(attrs["name"], attrs["value"])
			}
		}
		forms = append(forms, parsed)
	}
	return forms
}

// Find returns the first form of markup that match accepts, and fails the test when there is none.
func Find(t testing.TB, markup string, match func(Form) bool) Form {
	t.Helper()
	for _, form := range Parse(markup) {
		if match(form) {
			return form
		}
	}
	t.Fatalf("the page holds no such form: %s", markup)
	return Form{}
}
