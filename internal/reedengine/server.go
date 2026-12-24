// server.go derives the tmux identity: the server name, also the -L socket name, and the worktree's session name.
// It also carries the pre-flight check that refuses a told identity tmux cannot use verbatim.
package reedengine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// errWorktreeRootGone means the told Geometry.WorktreeRoot is provably gone, not merely unreadable:
// it does not exist, or it is not a directory.
// An empty or relative value does not match it, and neither does another stat failure, such as EACCES or EIO,
// so a momentary stat blip or a caller bug never counts as a gone root.
// Match it with errors.Is, never by substring:
// the refusal messages that wrap it are operator-facing prose, free to be reworded.
var errWorktreeRootGone = errors.New("told worktree root is gone")

// ServerName returns the deterministic tmux server name for the hub: "lym-<basename>-<hash>".
// The hash ensures distinct hubs get distinct names.
// The basename half is only for human readability;
// uniqueness rests entirely on the hash of the cleaned absolute hub path.
// The basename half holds no path separator and is capped in length.
func ServerName(hubPath string) string {
	abs := cleanAbsHubPath(hubPath)
	// filepath.Base returns a bare separator for a filesystem root,
	// which is the hub of a worktree one level under that root.
	// tmux cannot open a socket for a -L key holding a separator, yet still exits 0.
	base := truncateAtRuneBoundary(socketSafeBase(filepath.Base(abs)), maxSocketSafeBaseBytes)
	sum := sha256.Sum256([]byte(abs))
	shortHash := hex.EncodeToString(sum[:])[:8]
	return "lym-" + base + "-" + shortHash
}

// maxSocketSafeBaseBytes caps the human-readable half of a server name key, in bytes.
// Bytes is the unit the kernel's limit is expressed in, so the bound holds for a multi-byte hub name too.
//
// A tmux -L key names a socket file inside the per-user socket directory, by default "/tmp/tmux-<uid>/".
// That whole path must fit sockaddr_un.sun_path, which is 108 bytes.
// The key is this half plus 13 bytes of fixed framing.
// The cap leaves headroom for a socket directory considerably longer than the default (TMUX_TMPDIR).
const maxSocketSafeBaseBytes = 48

// truncateAtRuneBoundary returns s cut to at most maxBytes bytes, never splitting a UTF-8 rune.
func truncateAtRuneBoundary(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	return s[:cut]
}

// socketSafeBase returns base with every path separator replaced by '_'.
// Both separators are substituted on every platform, so a separator-free contract does not depend on GOOS.
func socketSafeBase(base string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(socketKeySeparators, r) {
			return '_'
		}
		return r
	}, base)
}

// SessionName returns the tmux session name for a worktree: its directory slug.
func SessionName(worktreeRoot string) string {
	return filepath.Base(worktreeRoot)
}

// sanitizedSessionNameChars is the union of the two literal-character classes tmux rewrites in a session name.
const sanitizedSessionNameChars = rewrittenSessionNameChars + doubledSessionNameChars

// SanitizeSessionName returns name with each character that tmux silently rewrites in a session name replaced by '_'.
// A caller that builds a session name from an uncontrolled directory basename can use this to pass the identity check.
//
// Substituting is correct only where the readable half carries no identity,
// such as beside a hash of the target path.
// Do not sanitize a bare worktree slug:
// rewriting '.' there would map sibling worktrees "svc.v2" and "svc_v2" onto one session,
// so each worktree's engine would adopt the other's panes.
func SanitizeSessionName(name string) string {
	var sanitized strings.Builder
	sanitized.Grow(len(name))
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		// An invalid UTF-8 byte must not be left to strings.Map,
		// which re-encodes it as U+FFFD: three printable, valid bytes that would pass the vis-encode check.
		// The name would then no longer hold the byte the caller had.
		if r == utf8.RuneError && size == 1 {
			sanitized.WriteByte('_')
			i++
			continue
		}
		if r < 0x20 || r == 0x7F || strings.ContainsRune(sanitizedSessionNameChars, r) {
			sanitized.WriteByte('_')
			i += size
			continue
		}
		// tmux's vis pass leaves valid multi-byte UTF-8 alone,
		// so a unicode directory name must survive sanitization as itself.
		sanitized.WriteString(name[i : i+size])
		i += size
	}
	return sanitized.String()
}

// rewrittenSessionNameChars are the characters tmux silently rewrites to '_' inside a session name.
// tmux does not reject them: new-session exits 0 and creates the session under the rewritten name,
// so "a.b" and "a:b" both become "a_b".
// The silence makes the ban necessary rather than cosmetic:
// an exact-match "=<name>" target never matches a name tmux rewrote.
const rewrittenSessionNameChars = ".:"

// doubledSessionNameChars are the characters tmux silently DOUBLES inside a session name.
// There is exactly one: the backslash.
// A worktree directory named "bs\slash" creates the session "bs\\slash" with exit 0.
// The exact target "=bs\slash" then misses it forever,
// so the session is stranded on the shared per-hub server, where no reed verb can address or tear it down.
// Of printable ASCII, tmux rewrites only '.', ':' and '\'.
//
// Keep '\' apart from the substituted class, because the two need different operator-facing text:
// one is replaced with '_' and this one is doubled.
// Keep it apart from the control-byte class too:
// the vis-encode check must keep passing '\', a printable, valid UTF-8 byte.
// Check this class only after the vis-encode check:
// its message prints the offending names unescaped,
// which is safe only once control characters, DEL and invalid UTF-8 are ruled out.
const doubledSessionNameChars = `\`

// socketKeySeparators are the path separators a tmux -L socket key must not contain:
// tmux would resolve such a key as a filesystem path.
const socketKeySeparators = `/\`

// firstVisEncodedSessionNameByte describes the first ASCII control character, DEL,
// or byte outside a valid UTF-8 sequence in name.
// It reports whether one exists.
// tmux rewrites each of these into an escape such as `\t` or `\177` and still creates the session,
// so an exact-match target with the raw name cannot reach it.
// Valid multi-byte UTF-8 stays unchanged, so a non-ASCII name is never refused.
func firstVisEncodedSessionNameByte(name string) (string, bool) {
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		if r == utf8.RuneError && size == 1 {
			return fmt.Sprintf("the invalid UTF-8 byte 0x%02X", name[i]), true
		}
		if r < 0x20 || r == 0x7F {
			return strconv.QuoteRune(r), true
		}
		i += size
	}
	return "", false
}

// validateToldTmuxIdentity reports an error when the told SocketKey or SessionName is one the
// configured multiplexer cannot spend verbatim, naming the hub or worktree directory it derives from
// so the operator can act on it.
// tmux answers a malformed identity with silence rather than an error.
//
// For the session name the answer is a refusal, never a sanitization.
// Rewriting '.' to '_' would map sibling worktrees "svc.v2" and "svc_v2" onto one session name.
// Each worktree's engine would then adopt the other's panes, which is strictly worse than refusing to start.
// A socket key may be sanitized instead: its hash carries the identity, so substitution cannot collide.
// The socket key check is therefore a contract backstop for a hand-populated Geometry.
func validateToldTmuxIdentity(geom Geometry) error {
	if geom.SocketKey == "" {
		return fmt.Errorf("told geometry has an empty tmux socket key (hub %q)", geom.HubPath)
	}
	if i := strings.IndexAny(geom.SocketKey, socketKeySeparators); i >= 0 {
		return fmt.Errorf(
			"tmux cannot open a socket for key %q: it contains the path separator %q, so tmux would resolve it as a path whose parent does not exist (the key derives from hub %q)",
			geom.SocketKey, string(geom.SocketKey[i]), geom.HubPath)
	}

	if geom.SessionName == "" {
		return fmt.Errorf("told geometry has an empty tmux session name (worktree %q)", geom.WorktreeRoot)
	}
	if i := strings.IndexAny(geom.SessionName, rewrittenSessionNameChars); i >= 0 {
		return fmt.Errorf(
			"tmux will not create session %q verbatim: it contains %q, which tmux silently rewrites to \"_\" — rename the worktree directory %q so its name carries no %q",
			geom.SessionName, string(geom.SessionName[i]), geom.WorktreeRoot, rewrittenSessionNameChars)
	}
	if desc, found := firstVisEncodedSessionNameByte(geom.SessionName); found {
		return fmt.Errorf(
			"tmux will not create session %q verbatim: it contains %s, which tmux silently rewrites into a multi-character escape — rename the worktree directory %q so its name carries no control characters or invalid UTF-8",
			geom.SessionName, desc, geom.WorktreeRoot)
	}
	// Unescaped %s, not %q, and last in the sequence — see doubledSessionNameChars.
	if strings.ContainsAny(geom.SessionName, doubledSessionNameChars) {
		return fmt.Errorf(
			`tmux will not create session "%s" verbatim: it contains a backslash, which tmux silently doubles to "\\" — rename the worktree directory "%s" so its name carries no backslash`,
			geom.SessionName, geom.WorktreeRoot)
	}
	return nil
}

// validateToldAnchorPath reports an error when the told AnchorPath is one this engine cannot spend.
//
// AnchorPath is the base the state directory joins onto and the -c every pane is spawned with.
// An empty or relative value does not fail; it succeeds against the wrong tree.
// The state files would resolve under the lym process's working directory instead of the worktree.
// tmux answers an empty -c by falling back to the invoking client's working directory.
// Every strand command would then run outside the anchor while reed reports success.
// This check is a backstop for a hand-populated Geometry.
func validateToldAnchorPath(geom Geometry) error {
	if geom.AnchorPath == "" {
		return fmt.Errorf("told geometry has an empty anchor path (worktree %q)", geom.WorktreeRoot)
	}
	if !filepath.IsAbs(geom.AnchorPath) {
		return fmt.Errorf(
			"told anchor path %q is relative: reed joins its state directory onto it and passes it as tmux's -c, so a relative value silently resolves against whatever working directory the caller happens to have (worktree %q)",
			geom.AnchorPath, geom.WorktreeRoot)
	}
	return nil
}

// validateToldWorktreeRootLive reports an error when the told WorktreeRoot is not a live directory.
// State must not be created under a path that is no longer a worktree.
//
// The error matches errWorktreeRootGone only for a root proven gone.
// An empty or relative root is a caller bug, not proof the world changed.
func validateToldWorktreeRootLive(geom Geometry) error {
	if geom.WorktreeRoot == "" {
		return fmt.Errorf("told geometry has an empty worktree root")
	}
	if !filepath.IsAbs(geom.WorktreeRoot) {
		return fmt.Errorf(
			"told worktree root %q is relative: a relative value silently stats against whatever working directory the process happens to have",
			geom.WorktreeRoot)
	}

	info, statErr := os.Stat(geom.WorktreeRoot)
	if statErr != nil {
		if errors.Is(statErr, fs.ErrNotExist) {
			return fmt.Errorf(
				"%w: told worktree root %q does not exist — reed never creates its worktree root, so either a hub worktree was removed or renamed, or (in standalone mode) --target-dir names a directory that does not exist",
				errWorktreeRootGone, geom.WorktreeRoot)
		}
		return fmt.Errorf("could not determine whether told worktree root %q exists: %w", geom.WorktreeRoot, statErr)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: told worktree root %q is a file, not a directory", errWorktreeRootGone, geom.WorktreeRoot)
	}
	return nil
}

// cleanAbsHubPath resolves hubPath to its cleaned absolute form for stable hashing.
func cleanAbsHubPath(hubPath string) string {
	abs, err := filepath.Abs(hubPath)
	if err != nil {
		// filepath.Abs only fails when the current working directory cannot be resolved.
		// The cleaned input keeps the function total: it neither panics nor returns an error.
		return filepath.Clean(hubPath)
	}
	return abs
}
