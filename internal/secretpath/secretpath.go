// secretpath.go holds the shipped secret-file patterns and the Matcher over them and a hub's.

package secretpath

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// shippedPatterns are the secret-file patterns every Matcher refuses, whatever a hub adds.
// Each is in lower case and matches a base name in any case.
var shippedPatterns = []string{
	".env", ".env.*",
	"*.pem", "*.pfx", "*.p12", "*.ppk",
	"id_rsa", "id_ecdsa", "id_ed25519",
	"credentials*", "secrets.y*ml",
	".netrc", ".pypirc",
}

// settingsNames are the lower-case base names of package manager settings files that may hold a registry's token.
// Projects commit them with settings and with a reference to a variable in the token's place.
var settingsNames = []string{".npmrc", ".yarnrc.yml", "nuget.config"}

// shippedExceptions are the lower-case base names of files that show a format and hold no secret.
// No shipped pattern matches them, in any case.
var shippedExceptions = []string{".env.example", ".env.sample", ".env.template"}

// Matcher matches repository-relative paths against lym's shipped secret-file patterns and a hub's added ones.
// A shipped pattern matches the path's base name in any case.
// An added pattern matches in the case it is written in:
// one holding a slash matches the whole slash-separated path, any other the path's base name.
// The zero Matcher matches the shipped patterns alone.
type Matcher struct {
	added []string
}

// New returns a Matcher over the shipped patterns and added.
func New(added []string) (Matcher, error) {
	for _, p := range added {
		if _, err := path.Match(p, ""); err != nil {
			return Matcher{}, fmt.Errorf("secretpath: malformed pattern %q: %w", p, err)
		}
	}
	return Matcher{added: slices.Clone(added)}, nil
}

// Hit is one path a Matcher refuses, with the first pattern it matched.
type Hit struct {
	Path    string
	Pattern string
}

// Match returns the first pattern relPath matches, shipped patterns first, and whether any did.
func (m Matcher) Match(relPath string) (pattern string, matched bool) {
	slashed := filepath.ToSlash(relPath)
	base := path.Base(slashed)
	if p, ok := matchShipped(strings.ToLower(base)); ok {
		return p, true
	}
	for _, p := range m.added {
		target := base
		if strings.Contains(p, "/") {
			target = slashed
		}
		// New refused every pattern path.Match cannot parse, so the error is always nil.
		if ok, _ := path.Match(p, target); ok {
			return p, true
		}
	}
	return "", false
}

// MatchUncommitted returns the first pattern that relPath, a file no commit holds, matches, and whether any did.
// Beside the patterns of Match, the name of a package manager's settings file counts, in any case.
// Such a file is fit to commit, but one left uncommitted may hold a registry's token.
func (m Matcher) MatchUncommitted(relPath string) (pattern string, matched bool) {
	if p, ok := m.Match(relPath); ok {
		return p, true
	}
	base := strings.ToLower(path.Base(filepath.ToSlash(relPath)))
	if slices.Contains(settingsNames, base) {
		return base, true
	}
	return "", false
}

// matchShipped returns the first shipped pattern that matches lowerBase, a base name in lower case, and whether any did.
func matchShipped(lowerBase string) (pattern string, matched bool) {
	if slices.Contains(shippedExceptions, lowerBase) {
		return "", false
	}
	for _, p := range shippedPatterns {
		// The shipped patterns are well formed, so the error is always nil.
		if ok, _ := path.Match(p, lowerBase); ok {
			return p, true
		}
	}
	return "", false
}

// Hits returns, in input order, every refused path of relPaths.
func (m Matcher) Hits(relPaths []string) []Hit {
	var hits []Hit
	for _, p := range relPaths {
		if pattern, ok := m.Match(p); ok {
			hits = append(hits, Hit{Path: p, Pattern: pattern})
		}
	}
	return hits
}
