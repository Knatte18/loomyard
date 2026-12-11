// subagents_test.go verifies that Prepare takes a missing effort from agents.yaml.
// It also verifies that Prepare sets the prompt-cache TTLs and the subagent fallback effort in the settings env.
// It also verifies that Prepare tells the session what its subagents get.

package claudeengine

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// templateAgentsConfig returns a shuttle config whose Agents holds the shipped agents.yaml template.
func templateAgentsConfig(t *testing.T) shuttleengine.Config {
	t.Helper()
	agents, err := agentconfig.Load(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("agentconfig.Load() error = %v", err)
	}
	return shuttleengine.Config{Agents: agents}
}

//testtiming:keep pins the --effort value that the agents config resolves per model alias and full model ID, on the launch and resume lines, which no covering test loads an agents config to assert
func TestPrepare_EffortFromAgentsConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		spec shuttleengine.Spec
		want string
	}{
		{"NoModel_Default", shuttleengine.Spec{ConfigRole: agentconfig.RoleDarn}, "--effort 'medium'"},
		{"ModelAlias", shuttleengine.Spec{ModelChoice: shuttleengine.ModelChoice{Model: "fable"}}, "--effort 'high'"},
		{"FullModelID", shuttleengine.Spec{ModelChoice: shuttleengine.ModelChoice{Model: "claude-fable-5-1"}}, "--effort 'high'"},
		{"SpecEffortWins", shuttleengine.Spec{ModelChoice: shuttleengine.ModelChoice{Model: "fable", Effort: "low"}}, "--effort 'low'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.spec.Prompt = "do the thing"
			tt.spec.PromptEngine = engineName
			launch, err := engineWith(t, templateConfig(t)).Prepare(t.TempDir(), tt.spec, templateAgentsConfig(t))
			if err != nil {
				t.Fatalf("Prepare() error = %v", err)
			}
			for name, line := range map[string]string{"Cmd": launch.Cmd, "ResumeCmd": launch.ResumeCmd} {
				if !strings.Contains(line, tt.want) {
					t.Errorf("Launch.%s = %q; want it to contain %q", name, line, tt.want)
				}
			}
		})
	}
}

func TestPrepare_TellsTheSessionWhatItsSubagentsGet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const gateRule = "every `lym gate test` and `lym gate card-verify` call runs in the main conversation"
	const noCDBrief = "Write this rule into the brief of each fresh subagent you spawn: Never `cd`: reach another directory through an absolute path, `git -C <dir>` or `env -C <dir>`."
	tests := []struct {
		name string
		// role is the strand's role, whose prompt-cache TTL the template sets: 5m unless the role is mapped.
		role   string
		skills []string
		// noAgentsEffort launches with an agents config that names no effort, in place of the shipped template.
		noAgentsEffort bool
		wantPassage    []string
		wantAbsent     []string
		// wantTTL is the prompt-cache TTL the settings env sets for the main conversation and for subagents.
		wantTTL string
	}{
		{
			name:        "WithSkills",
			skills:      []string{"scribe:prose", "scribe:golang-comments"},
			wantPassage: []string{"`high` on fable, `medium` on any other model", noCDBrief, "Your skills are scribe:prose, scribe:golang-comments.", gateRule},
			wantTTL:     "5m",
		},
		{
			name:        "WithoutSkills",
			wantPassage: []string{"`high` on fable, `medium` on any other model", noCDBrief, gateRule},
			wantAbsent:  []string{"Your skills are"},
			wantTTL:     "5m",
		},
		{
			name:        "OneHourRole_NoGateRule",
			role:        "webster",
			wantPassage: []string{"`high` on fable, `medium` on any other model", noCDBrief},
			wantAbsent:  []string{gateRule},
			wantTTL:     "1h",
		},
		{
			name:           "NoAgentsEffort_BriefStill",
			noAgentsEffort: true,
			wantPassage:    []string{noCDBrief, gateRule},
			wantAbsent:     []string{"Every subagent you spawn through the Agent tool"},
			wantTTL:        "5m",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			spec := shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName, Role: tt.role, ConfigRole: agentconfig.RoleDarn, Skills: tt.skills}
			agents := templateAgentsConfig(t)
			if tt.noAgentsEffort {
				agents = shuttleengine.Config{}
			}
			if _, err := engineWith(t, templateConfig(t)).Prepare(runDir, spec, agents); err != nil {
				t.Fatalf("Prepare() error = %v", err)
			}
			prompt, err := os.ReadFile(filepath.Join(runDir, appendPromptFileName))
			if err != nil {
				t.Fatalf("read the appended prompt: %v", err)
			}
			for _, want := range tt.wantPassage {
				if !strings.Contains(string(prompt), want) {
					t.Errorf("appended prompt = %q; want it to contain %q", prompt, want)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(string(prompt), absent) {
					t.Errorf("appended prompt = %q; want no %q", prompt, absent)
				}
			}
			settings, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
			if err != nil {
				t.Fatalf("read the settings: %v", err)
			}
			var doc struct {
				Env map[string]string `json:"env"`
			}
			if err := json.Unmarshal(settings, &doc); err != nil {
				t.Fatalf("parse the settings %s: %v", settings, err)
			}
			want := map[string]string{
				"CLAUDE_CODE_PROMPT_CACHE_TTL":          tt.wantTTL,
				"CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL": tt.wantTTL,
			}
			if !tt.noAgentsEffort {
				want["CLAUDE_CODE_SUBAGENT_EFFORT"] = "medium"
			}
			if !maps.Equal(doc.Env, want) {
				t.Errorf("settings env = %v; want %v", doc.Env, want)
			}
		})
	}
}

//testtiming:keep pins that settings.json carries no subagent effort env when no agents config is given, which its covering tests do not read back
func TestPrepare_NoAgentsConfigWritesNoSubagentRule(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	runDir := t.TempDir()
	spec := shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName, Skills: []string{"scribe:prose"}}
	launch, err := engineWith(t, templateConfig(t)).Prepare(runDir, spec, shuttleengine.Config{})
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if strings.Contains(launch.Cmd, "--effort") {
		t.Errorf("Launch.Cmd = %q; want no --effort", launch.Cmd)
	}
	settings, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if strings.Contains(string(settings), agentconfig.SubagentEffortEnv) {
		t.Errorf("settings = %s; want no %s", settings, agentconfig.SubagentEffortEnv)
	}
}
