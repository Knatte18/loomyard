// usage.go reads a finished Codex session's token usage from its rollout file.

package codexengine

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.UsageReader = (*Codex)(nil)

// SessionUsage reads the tokens of the newest session of sessionIDs, the last one, from its rollout file.
// The rollout is the rollout-*-<session id>.jsonl file under the sessions directory of the lym Codex home.
// An older session's rollout is not read:
// a rollout holds one running total, which does not show what it shares with another rollout's.
// A usage that cannot be read is unknown, never an error.
// workdir is unused: Codex keys its rollouts by date and session id, not by the pane cwd.
func (c *Codex) SessionUsage(sessionIDs []string, _ string) shuttleengine.SessionUsage {
	if len(sessionIDs) == 0 {
		return shuttleengine.SessionUsage{}
	}
	sessionID := sessionIDs[len(sessionIDs)-1]
	codex, err := LoadConfig(c.dirs)
	if err != nil {
		return shuttleengine.SessionUsage{}
	}
	homes, err := resolveHomes(codex)
	if err != nil {
		return shuttleengine.SessionUsage{}
	}
	paths, err := filepath.Glob(filepath.Join(homes.lym, sessionsDirName, "*", "*", "*", "rollout-*-"+sessionID+".jsonl"))
	if err != nil || len(paths) == 0 {
		return shuttleengine.SessionUsage{}
	}
	usage, _ := rolloutTotalUsage(paths[0])
	return usage
}

// rolloutTotalUsage reads the last token_count total of the rollout at path as a session usage.
// It reports whether such a total was found.
// Input is the total's input tokens less its cached ones;
// Output already holds the reasoning tokens, so they are never added again.
// A total without cache-write tokens reads cache-write zero, not unknown.
// Without such a total the usage is the unknown reading, which still holds the version.
// The version is the one the rollout's session metadata names.
func rolloutTotalUsage(path string) (shuttleengine.SessionUsage, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return shuttleengine.SessionUsage{}, false
	}
	var usage shuttleengine.SessionUsage
	usage.Version, usage.VersionSince = rolloutVersion(data)
	events := parseRolloutEvents(data)
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].kind != eventTokenCount || !events[i].hasTotal {
			continue
		}
		total := events[i].total
		usage.Known, usage.SplitKnown = true, true
		usage.Input = total.Input - total.CachedIn
		usage.CacheRead = total.CachedIn
		usage.CacheWrite = total.CacheWrite
		usage.Output = total.Output
		usage.Fresh = usage.Input + usage.CacheWrite + usage.Output
		return usage, true
	}
	return usage, false
}
