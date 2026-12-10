// smoke_cachettl_test.go holds the live proof that a session runs at its role's prompt-cache lifetime.
// A settings layer below the launch's own that sets a shorter one does not change it.

package shuttlecli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSmokeRoleCacheLifetimeBeatsLowerSettingsLayers proves that every request of a webster run asks for one hour.
// That is the lifetime the shipped template gives the role.
// The worktree's project settings meanwhile set both prompt-cache lifetime variables to five minutes in their env block.
// Claude Code ranks the project settings above the user settings,
// so a launch whose lifetime beats them also beats a user settings file that sets five minutes.
// The lifetime each request asked for is read from the session's transcript.
// A probe variable in the same env block shows the project settings were in effect.
// The session echoes it into its output file.
// Without it, the test would also pass when Claude Code skipped that file.
func TestSmokeRoleCacheLifetimeBeatsLowerSettingsLayers(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	projectSettings := filepath.Join(hub.prime, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(projectSettings), 0o755); err != nil {
		t.Fatalf("create the project settings directory: %v", err)
	}
	const probeValue = "project-layer-read"
	shortLifetime := `{"env":{"CLAUDE_CODE_PROMPT_CACHE_TTL":"5m","CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL":"5m",` +
		`"CACHETTL_PROJECT_PROBE":"` + probeValue + `"}}`
	if err := os.WriteFile(projectSettings, []byte(shortLifetime), 0o644); err != nil {
		t.Fatalf("write the project settings: %v", err)
	}
	output := filepath.Join(hub.prime, "cache-ttl.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Role:         "webster",
		Prompt: fmt.Sprintf(
			"Run `printenv CACHETTL_PROJECT_PROBE` and write its output alone to %s, then end your turn.", output),
		OutputFiles: []string{output},
		ModelChoice: shuttleengine.ModelChoice{Model: smokeClaudeModel},
	})
	w.finishDone()
	probe, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read the output file: %v", err)
	}
	if got := strings.TrimSpace(string(probe)); got != probeValue {
		t.Fatalf("probe the session read from the project settings = %q; want %q", got, probeValue)
	}
	ends := w.turnEnds()
	if len(ends) == 0 {
		t.Fatal("the events snapshot holds no turn end; want one naming the session's transcript")
	}
	var payload struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if err := json.Unmarshal(ends[len(ends)-1].Raw, &payload); err != nil || payload.TranscriptPath == "" {
		t.Fatalf("turn end payload %s names no transcript_path (err %v)", ends[len(ends)-1].Raw, err)
	}
	transcript, err := os.ReadFile(payload.TranscriptPath)
	if err != nil {
		t.Fatalf("read the transcript: %v", err)
	}
	asked := map[string]int{}
	for line := range strings.SplitSeq(string(transcript), "\n") {
		var entry struct {
			PromptCacheRequested string `json:"promptCacheRequested"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.PromptCacheRequested != "" {
			asked[entry.PromptCacheRequested]++
		}
	}
	if len(asked) != 1 || asked["1h"] == 0 {
		t.Errorf("requests by the lifetime they asked for = %v; want every request to ask for 1h", asked)
	}
}
