// warpbinding.go holds the rules of the warp-URL binding a hub records:
// how a URL is compared, how a recorded binding meets a supplied URL, and where a hub's repository URL comes from.

package fabriccore

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// WarpBindingRefusalKind names why a recorded binding and a supplied URL cannot be used together.
type WarpBindingRefusalKind int

const (
	// WarpBindingUnbound is a weft with no recorded binding and no supplied URL.
	WarpBindingUnbound WarpBindingRefusalKind = iota + 1
	// WarpBindingMismatch is a supplied URL that names another repository than the recorded binding.
	WarpBindingMismatch
)

// WarpBindingRefusal is the refusal of a binding that cannot be used, with the kind a caller maps to its own error.
// Message never names the weft URL; a caller that knows it may word the unbound refusal itself.
type WarpBindingRefusal struct {
	Kind    WarpBindingRefusalKind
	Message string
}

// TrimmedWarpBinding returns the warp URL a binding file's content records and whether it records a usable one.
// Surrounding whitespace is dropped, and content that is empty after that records nothing.
func TrimmedWarpBinding(content string) (url string, found bool) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", false
	}
	return trimmed, true
}

// NormalizeWarpURL reduces raw to a canonical spelling for equality comparison.
// It trims surrounding whitespace and strips exactly one trailing "/", then exactly one trailing ".git".
// Only when the result begins with a "<scheme>://" prefix does it lowercase the scheme and the host segment.
// The host segment runs up to the first "/" after "://".
// A string with no "<scheme>://" prefix gets only the two trailing strips and no case change.
// That keeps a local filesystem path or an scp-form URL intact, so a Windows drive letter survives byte-for-byte.
// The slash strip runs before the .git strip, so "repo.git/" reduces to "repo".
func NormalizeWarpURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimSuffix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, ".git")

	schemeSep := strings.Index(trimmed, "://")
	if schemeSep < 0 {
		return trimmed
	}

	scheme := strings.ToLower(trimmed[:schemeSep])
	rest := trimmed[schemeSep+3:]
	hostEnd := strings.Index(rest, "/")
	if hostEnd < 0 {
		return scheme + "://" + strings.ToLower(rest)
	}
	host := strings.ToLower(rest[:hostEnd])
	path := rest[hostEnd:]
	return scheme + "://" + host + path
}

// WarpURLTransportIdentity reduces raw to a transport-agnostic identity string.
// It words a divergence between two URLs and never decides whether they are equal.
// It normalizes the spelling, then drops a leading "<scheme>://".
// It rewrites a leading scp-form "<user>@<host>:" into "<host>/" and lowercases the whole result.
// Two spellings of the same repository over different transports therefore collapse to one string.
func WarpURLTransportIdentity(raw string) string {
	normalized := NormalizeWarpURL(raw)

	if schemeSep := strings.Index(normalized, "://"); schemeSep >= 0 {
		normalized = normalized[schemeSep+3:]
	} else if at := strings.Index(normalized, "@"); at >= 0 {
		if colon := strings.Index(normalized[at+1:], ":"); colon >= 0 {
			host := normalized[at+1 : at+1+colon]
			path := normalized[at+1+colon+1:]
			normalized = host + "/" + path
		}
	}

	return strings.ToLower(normalized)
}

// ResolveEffectiveWarpURL applies the warp-binding conflict rule.
// recorded and found are the binding recorded at the weft, and supplied is the URL the caller gave, empty for none.
// It returns the URL that is effective and whether the caller must record it.
// A recorded binding and a supplied URL that differ after normalization are refused, and nothing is effective then.
// When they agree the supplied spelling is effective, so a hub name and a cloned URL come from one string;
// the record is left untouched.
func ResolveEffectiveWarpURL(recorded string, found bool, supplied string) (effective string, writeRecord bool, refusal *WarpBindingRefusal) {
	switch {
	case !found && supplied == "":
		return "", false, &WarpBindingRefusal{
			Kind:    WarpBindingUnbound,
			Message: "weft has no recorded warp binding; supply the warp URL explicitly: lym fabric clone <weft-url> <warp-url>",
		}
	case !found:
		return supplied, true, nil
	case supplied == "":
		return recorded, false, nil
	case NormalizeWarpURL(recorded) == NormalizeWarpURL(supplied):
		return supplied, false, nil
	}
	return "", false, &WarpBindingRefusal{
		Kind: WarpBindingMismatch,
		Message: fmt.Sprintf("recorded warp binding %s does not match %s; refusing to re-point. If the warp repo moved, edit %s in the hub's %s worktree and commit.",
			recorded, supplied, fabriclayout.WarpBindingFileName, fabriclayout.BoltDirName),
	}
}

// ChooseHubRepoURL returns the URL of the repository a hub works on.
// The recorded binding wins when one was found, since it is the hub's recorded pairing.
// Otherwise the origin URL of the hub's code worktree is used, and originErr is the failure to read it.
// With neither, the error names both sources and wraps originErr.
func ChooseHubRepoURL(recorded string, found bool, origin string, originErr error) (string, error) {
	if found {
		return recorded, nil
	}
	if originErr != nil {
		return "", fmt.Errorf("the hub records no %s warp binding and its warp worktree has no usable origin remote: %w", fabriclayout.WarpBindingFileName, originErr)
	}
	return origin, nil
}
