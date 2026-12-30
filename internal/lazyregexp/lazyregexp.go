// Package lazyregexp declares a regular expression that is compiled at its first use, not when the process starts.
// It serves a package variable that most runs of a program never read.
package lazyregexp

import (
	"regexp"
	"sync"
)

// New returns a function that returns the compiled form of pattern, the same one on every call.
// Its first call compiles the pattern, and calls at the same time are safe.
// pattern must be a valid regular expression.
func New(pattern string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern) })
}
