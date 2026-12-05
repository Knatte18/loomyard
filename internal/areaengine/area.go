// area.go names a hub's area: its hub key, its area file and the scopes made for it.

package areaengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// Parts of an area file's name: the prefix, the hub key, then the extension.
const (
	areaFilePrefix    = "area-"
	areaFileExtension = ".yaml"
)

// Parts of an area scope's name: the prefix, the hub key, an optional kind and pid, then the suffix.
const (
	scopePrefix = "lym-area-"
	scopeSuffix = ".scope"
)

// ScopeKind is the kind of a scope the supervisor makes for its area, named in the scope's name.
type ScopeKind string

// The kinds of scope a supervisor makes for its area.
const (
	// KindPane is the scope of one tmux pane's process tree.
	KindPane ScopeKind = "pane"
	// KindRun is the scope of one run's capped processes.
	KindRun ScopeKind = "run"
	// KindAttach is the scope of one operator's attach client.
	KindAttach ScopeKind = "attach"
)

// scopeKinds is every ScopeKind a scope name may carry.
var scopeKinds = []ScopeKind{KindPane, KindRun, KindAttach}

// HubKey answers the key a hub's area is named by, the tmux server name of the hub at canonicalHubPath.
// The caller passes the hub's canonical path, so every process names one hub with one key.
func HubKey(canonicalHubPath string) string {
	return reedengine.ServerName(canonicalHubPath)
}

// AreaFilePath answers the path of the area file of the hub keyed hubKey.
// The file sits in lymConfigDir, the user's lym config directory.
func AreaFilePath(lymConfigDir, hubKey string) string {
	return filepath.Join(lymConfigDir, areaFilePrefix+hubKey+areaFileExtension)
}

// AreaFile answers the path of the area file of the hub keyed hubKey, under the user's lym config directory.
// It fails when that directory does not resolve, naming the environment variables that decide it.
func AreaFile(hubKey string) (string, error) {
	lymConfigDir, err := UserConfigDir()
	if err != nil {
		return "", err
	}
	return AreaFilePath(lymConfigDir, hubKey), nil
}

// UserConfigDir answers the user's lym config directory, which holds every area file.
// It fails when that directory does not resolve, naming the environment variables that decide it.
func UserConfigDir() (string, error) {
	lymConfigDir, ok, err := standalonestate.AbsoluteUserConfigDir()
	if err != nil {
		return "", fmt.Errorf("area: the user's lym config directory does not resolve: %w", err)
	}
	if !ok {
		return "", errors.New("area: the user's lym config directory does not resolve; way forward: set HOME or XDG_CONFIG_HOME, or LOCALAPPDATA on Windows")
	}
	return lymConfigDir, nil
}

// SupervisorScope answers the name of the scope the supervisor of the hub keyed hubKey runs in.
func SupervisorScope(hubKey string) string {
	return scopePrefix + hubKey + scopeSuffix
}

// AttachScopeName answers the name of the scope of the attach client pid in the area of the hub keyed hubKey.
func AttachScopeName(hubKey string, pid int) string {
	return madeScopeName(hubKey, KindAttach, pid)
}

// IsScopeOf reports whether name is the whole name of a scope of the area of the hub keyed hubKey.
func IsScopeOf(name, hubKey string) bool {
	if name == SupervisorScope(hubKey) {
		return true
	}
	_, found := kindOfScope(name, hubKey)
	return found
}

// madeScopeName answers the name of the scope of the given kind.
// The supervisor of the hub keyed hubKey makes that scope for pid.
func madeScopeName(hubKey string, kind ScopeKind, pid int) string {
	return fmt.Sprintf("%s%s-%s-%d%s", scopePrefix, hubKey, kind, pid, scopeSuffix)
}

// kindOfScope answers the kind of the scope named name, made for the area of the hub keyed hubKey.
// It answers false for any other name, the supervisor's own scope included.
func kindOfScope(name, hubKey string) (ScopeKind, bool) {
	rest, found := strings.CutPrefix(name, scopePrefix+hubKey+"-")
	if !found {
		return "", false
	}
	rest, found = strings.CutSuffix(rest, scopeSuffix)
	if !found {
		return "", false
	}
	kind, pid, found := strings.Cut(rest, "-")
	if !found || !isDecimal(pid) || !slices.Contains(scopeKinds, ScopeKind(kind)) {
		return "", false
	}
	return ScopeKind(kind), true
}

// ParseScope answers the hub key of the area scope name belongs to, and false for a name of no area scope.
// A name that reads both as a supervisor's scope and as a kind's scope of a shorter key reads as the kind's.
// The scopes the supervisor makes hold every process of its area but the supervisor itself.
func ParseScope(name string) (string, bool) {
	rest, found := strings.CutPrefix(name, scopePrefix)
	if !found {
		return "", false
	}
	rest, found = strings.CutSuffix(rest, scopeSuffix)
	if !found || rest == "" {
		return "", false
	}
	for _, kind := range scopeKinds {
		marker := "-" + string(kind) + "-"
		at := strings.LastIndex(rest, marker)
		if at > 0 && isDecimal(rest[at+len(marker):]) {
			return rest[:at], true
		}
	}
	return rest, true
}

// isDecimal reports whether text is one or more decimal digits.
func isDecimal(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
