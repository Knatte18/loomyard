// text.go holds Text, the title and body a pull request or its merge commit carries, and the search for secrets in both.

package pullrequest

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/secretform"
)

// Text is the title and body of a pull request, or of the commit its merge makes.
// It holds no secret of a known form.
// The zero value is an empty title and body.
type Text struct {
	title string
	body  string
}

// SecretError is the error of a title or body that holds a secret.
// It never holds the secret itself.
type SecretError struct {
	// Places names each secret's kind and whether the title or the body holds it.
	// A secret in the body also has its line, counted from one at the body's first line of text.
	Places []string
}

// Error implements error.
func (e *SecretError) Error() string {
	return "the pull request's text holds a secret, so it is not sent to GitHub: " + strings.Join(e.Places, "; ")
}

// NewText returns the Text of title and body, which must hold no secret of a known form.
func NewText(title, body string) (Text, error) {
	var places []string
	for _, match := range secretform.Find(title) {
		places = append(places, fmt.Sprintf("%s in the title", match.Form))
	}
	for _, match := range secretform.Find(body) {
		places = append(places, fmt.Sprintf("%s on line %d of the body, counted from its first line of text", match.Form, match.Line+1))
	}
	if len(places) > 0 {
		return Text{}, &SecretError{Places: places}
	}
	return Text{title: title, body: body}, nil
}

// Title returns the title.
func (t Text) Title() string { return t.title }

// Body returns the body.
func (t Text) Body() string { return t.body }

// Numbered returns the text with ` (#<number>)` after its title.
// That is the form GitHub's own squash merge writes, so the landed commit names the pull request it came from.
func (t Text) Numbered(number int) Text {
	return Text{title: fmt.Sprintf("%s (#%d)", t.title, number), body: t.body}
}

// Matches reports whether a pull request holding title and body on GitHub carries this text.
// A difference in line endings or in trailing whitespace is none.
func (t Text) Matches(title, body string) bool {
	// GitHub may store a body with \r\n line endings.
	normalised := func(s string) string {
		return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), " \t\r\n")
	}
	return normalised(t.title) == normalised(title) && normalised(t.body) == normalised(body)
}
