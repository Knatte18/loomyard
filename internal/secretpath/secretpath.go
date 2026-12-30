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
	credentialsPattern, "secrets.json", "secrets.y*ml",
	".netrc", ".pypirc",
}

// credentialsPattern is the shipped pattern of credentials files.
// It matches only a name whose extension, read without a trailing "~", is one of credentialsExtensions.
const credentialsPattern = "credentials*"

// credentialsExtensions are the lower-case extensions of a credentials file that holds data, "" for a name with none.
// The list also holds the extensions of a copy or local variant of such a file.
// Any other extension, such as that of a source file, makes the file no credentials file.
var credentialsExtensions = []string{
	"", ".json", ".jsonc", ".json5", ".toml", ".yaml", ".yml", ".xml", ".csv", ".tsv", ".txt",
	".ini", ".cfg", ".conf", ".config", ".properties", ".env", ".key", ".db", ".sqlite",
	".bak", ".old", ".orig", ".backup", ".local",
}

// settingsPatterns match the lower-case base names of settings files that may hold a secret, such as a registry's token.
// Projects commit them with settings that are no secret.
var settingsPatterns = []string{".npmrc", ".yarnrc.yml", "nuget.config", "appsettings.*.json"}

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
// Beside the patterns of Match, those of settings files count, in any case.
// Such a file is fit to commit, but one left uncommitted may hold a registry's token or a password.
func (m Matcher) MatchUncommitted(relPath string) (pattern string, matched bool) {
	if p, ok := m.Match(relPath); ok {
		return p, true
	}
	base := strings.ToLower(path.Base(filepath.ToSlash(relPath)))
	for _, p := range settingsPatterns {
		// The settings patterns are well formed, so the error is always nil.
		if ok, _ := path.Match(p, base); ok {
			return p, true
		}
	}
	return "", false
}

// matchShipped returns the first shipped pattern that matches lowerBase, a base name in lower case, and whether any did.
func matchShipped(lowerBase string) (pattern string, matched bool) {
	if slices.Contains(shippedExceptions, lowerBase) {
		return "", false
	}
	for _, p := range shippedPatterns {
		if p == credentialsPattern && !slices.Contains(credentialsExtensions, path.Ext(strings.TrimSuffix(lowerBase, "~"))) {
			continue
		}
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
