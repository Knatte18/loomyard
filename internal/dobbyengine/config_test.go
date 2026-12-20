// config_test.go pins how beam.yaml loads.
// It covers the template defaults, a worktree or local layer's override, the refusal of a value out of range,
// and the retired keys a layer no reconcile has rewritten still holds.

package dobbyengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeBeamLayer writes document as beam.yaml under baseDir's _lym/config.
func writeBeamLayer(t *testing.T, baseDir, document string) {
	t.Helper()
	path := configengine.ConfigFile(baseDir, "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// readBeamValues returns the top-level values of beam.yaml under baseDir, empty when the file is absent or empty.
func readBeamValues(t *testing.T, baseDir string) map[string]any {
	t.Helper()
	values := map[string]any{}
	data, err := os.ReadFile(configengine.ConfigFile(baseDir, "beam"))
	if errors.Is(err, os.ErrNotExist) {
		return values
	}
	if err != nil {
		t.Fatalf("ReadFile(beam.yaml) = %v; want nil", err)
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatalf("yaml.Unmarshal(%q) = %v; want nil", data, err)
	}
	return values
}

// defaultsWith returns the template's resolved defaults with change applied.
func defaultsWith(change func(*Config)) Config {
	cfg := Config{
		MaxRuns: 3, HubMaxRuns: 8, BoardTidyEvery: 5, BoardTidyTimeoutMin: 30,
		TaskHeadroom: 500, AdoptFixTries: 3, DobbyMemoryMaxMiB: 16384,
		GateHoldFactor: 1.5, GateHoldMin: 90, HaltChaseMin: 10,
		IntakeIntervalMin: 60, TriageWaitH: 24,
		OrchWakeBatched: "lym-settle", ReportBatchMin: 60,
		Piecer: "haiku", PiecerTimeoutMin: 10,
		TriageAgent: "sonnet", TriageAgentTimeoutMin: 20,
		Answerer: "sonnet", AnswererTimeoutMin: 15,
	}
	change(&cfg)
	return cfg
}

func TestLoadConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// board is the document of the hub's default layer; empty writes the template.
		board string
		// worktree and local are the documents of the worktree and local layers, each written when set.
		worktree, local string
		want            Config
		wantErr         []string
	}{
		{name: "the template defaults batch lym settles alone, so a landing notice wakes the orch", want: defaultsWith(func(*Config) {})},
		{name: "a worktree layer's max_runs of 0 starts none", worktree: "max_runs: 0\n", want: defaultsWith(func(c *Config) { c.MaxRuns = 0 })},
		{name: "a worktree layer's pull_request of merge-in is refused naming the values the key takes", worktree: "pull_request: merge-in\n", wantErr: []string{`"beam.pull_request"`, "merge-in", "[review off trail]", "lym config beam --set pull_request="}},
		{name: "a local layer's pull_request of merge-in is refused naming the local layer's command", local: "pull_request: merge-in\n", wantErr: []string{`"beam.pull_request"`, "merge-in", "[review off trail]", "lym config beam --layer local --set pull_request="}},
		{name: "a worktree layer's land_notice of on loads", worktree: "land_notice: \"on\"\n", want: defaultsWith(func(*Config) {})},
		{name: "a local layer's land_notice of on loads", local: "land_notice: \"on\"\n", want: defaultsWith(func(*Config) {})},
		{name: "a refused per-task value the default layer alone holds is refused like any other layer's", board: "autonomy: unattended\nrun_watch: all\n", wantErr: []string{`"beam.autonomy"`, "unattended", "lym config beam --layer default --set autonomy=<value>` from the hub's prime worktree"}},
		{name: "a refused value the default layer holds is still refused once the worktree layer holds one", board: "autonomy: unattended\n", worktree: "autonomy: maybe\n", wantErr: []string{"autonomy", "maybe"}},
		{name: "a retired pull_request of required is refused naming the key and the way forward", worktree: "pull_request: required\n", wantErr: []string{"pull_request", "required", "lym config beam --set pull_request="}},
		{name: "a pull_request of review loads", worktree: "pull_request: review\n", want: defaultsWith(func(*Config) {})},
		{name: "a pull_request of trail loads", local: "pull_request: trail\n", want: defaultsWith(func(*Config) {})},
		{name: "a renamed pull_request of on is refused naming the key and the way forward", worktree: "pull_request: \"on\"\n", wantErr: []string{"pull_request", "on", "lym config beam --set pull_request="}},
		{name: "a renamed pull_request of merge is refused naming the key and the way forward", local: "pull_request: merge\n", wantErr: []string{"pull_request", "merge", "lym config beam --layer local --set pull_request="}},
		{name: "an unknown pull_request is refused naming the key and the way forward", worktree: "pull_request: maybe\n", wantErr: []string{"pull_request", "maybe", "lym config beam --set pull_request="}},
		{name: "a retired land_notice of all is refused naming the key and the way forward", worktree: "land_notice: all\n", wantErr: []string{"land_notice", "all", "lym config beam --set land_notice="}},
		{name: "a retired land_notice of per-task is refused naming the key and the way forward", local: "land_notice: per-task\n", wantErr: []string{"land_notice", "per-task", "lym config beam --layer local --set land_notice="}},
		{name: "a negative hub_max_runs is refused naming the key", worktree: "hub_max_runs: -1\n", wantErr: []string{"hub_max_runs", "lym config beam --set"}},
		{name: "a negative board_tidy_every is refused naming the key", worktree: "board_tidy_every: -1\n", wantErr: []string{"board_tidy_every", "lym config beam --set"}},
		{name: "a negative task_headroom is refused naming the key", worktree: "task_headroom: -1\n", wantErr: []string{"task_headroom", "lym config beam --set"}},
		{name: "a worktree layer's adopt_fix_tries resolves as set", worktree: "adopt_fix_tries: 1\n", want: defaultsWith(func(c *Config) { c.AdoptFixTries = 1 })},
		{name: "a negative adopt_fix_tries is refused naming the key", worktree: "adopt_fix_tries: -1\n", wantErr: []string{"adopt_fix_tries", "lym config beam --set"}},
		{name: "a worktree layer's retired test_map_upkeep loads and changes nothing", worktree: "test_map_upkeep: false\n", want: defaultsWith(func(*Config) {})},
		{name: "a local layer's retired test_map_every of 0 loads and changes nothing", local: "test_map_every: 0\n", want: defaultsWith(func(*Config) {})},
		{name: "a retired test_map_every other than 0 and a retired test_map_batch load and change nothing", worktree: "test_map_every: 3\ntest_map_batch: 0\n", want: defaultsWith(func(*Config) {})},
		{name: "a worktree layer's run_watch of rows loads", worktree: "run_watch: rows\n", want: defaultsWith(func(*Config) {})},
		{name: "a local layer's run_watch of off loads", local: "run_watch: \"off\"\n", want: defaultsWith(func(*Config) {})},
		{name: "an unknown run_watch is refused naming the key, the values and the way forward", worktree: "run_watch: all\n", wantErr: []string{"run_watch", "all", "[stops rows off]", "lym config beam --set run_watch="}},
		{name: "an unknown window_placement is refused naming the key, the value and the way forward", worktree: "window_placement: sideways\n", wantErr: []string{"window_placement", "sideways", "lym config beam --set window_placement="}},
		{name: "a local layer's gate_host of farm loads", local: "gate_host: farm\n", want: defaultsWith(func(*Config) {})},
		{name: "a worktree layer's gate_host of farm-first loads", worktree: "gate_host: farm-first\n", want: defaultsWith(func(*Config) {})},
		{name: "an unknown gate_host is refused naming the key, the values and the way forward", worktree: "gate_host: septim\n", wantErr: []string{`"beam.gate_host"`, "septim", "[auto local farm farm-first]", "lym config beam --set gate_host="}},
		{name: "a worktree layer's plan_ahead of false loads", worktree: "plan_ahead: false\n", want: defaultsWith(func(*Config) {})},
		{name: "a plan_ahead that is no boolean is refused naming the key, the values and the way forward", local: "plan_ahead: sometimes\n", wantErr: []string{`"beam.plan_ahead"`, "sometimes", "must be true or false", "lym config beam --layer local --set plan_ahead=<true|false>"}},
		{name: "a worktree layer's account of default loads", worktree: "account: default\n", want: defaultsWith(func(*Config) {})},
		{name: "a local layer's account of auto loads", local: "account: auto\n", want: defaultsWith(func(*Config) {})},
		{name: "a worktree layer's account as a YAML integer loads", worktree: "account: 3\n", want: defaultsWith(func(*Config) {})},
		{name: "a local layer's account as text of a number loads", local: "account: \"3\"\n", want: defaultsWith(func(*Config) {})},
		{name: "a worktree layer's account of a letter loads", worktree: "account: B\n", want: defaultsWith(func(*Config) {})},
		{name: "an account of a number above 26 is refused naming the letter list", worktree: "account: 27\n", wantErr: []string{`"beam.account"`, "claude.account_letters"}},
		{name: "an account as text of a number with a leading zero is refused naming the key", worktree: "account: \"03\"\n", wantErr: []string{`"beam.account"`, "a letter A to Z"}},
		{name: "an account of 0 is refused naming the key and the way forward", worktree: "account: 0\n", wantErr: []string{`"beam.account"`, "a letter A to Z", "lym config beam --set account=<value>"}},
		{name: "an account that is no letter or named value is refused naming the key and the way forward", local: "account: x\n", wantErr: []string{`"beam.account"`, "a letter A to Z", "lym config beam --layer local --set account=<value>"}},
		{name: "a gate_hold_factor of 0 resolves as set", worktree: "gate_hold_factor: 0\n", want: defaultsWith(func(c *Config) { c.GateHoldFactor = 0 })},
		{name: "a gate_hold_min of 30 resolves as set", worktree: "gate_hold_min: 30\n", want: defaultsWith(func(c *Config) { c.GateHoldMin = 30 })},
		{name: "a negative gate_hold_factor is refused naming the key", worktree: "gate_hold_factor: -0.5\n", wantErr: []string{"gate_hold_factor", "must be a finite number that is not negative", "lym config beam --set"}},
		{name: "a gate_hold_factor that is not a number is refused", worktree: "gate_hold_factor: .nan\n", wantErr: []string{"gate_hold_factor", "NaN", "must be a finite number"}},
		{name: "an infinite gate_hold_factor is refused", worktree: "gate_hold_factor: .inf\n", wantErr: []string{"gate_hold_factor", "+Inf", "must be a finite number"}},
		{name: "a gate_hold_min of 0 is refused naming the key", worktree: "gate_hold_min: 0\n", wantErr: []string{"gate_hold_min", "at least 1", "lym config beam --set"}},
		{name: "a halt_chase_min of 25 resolves as set", worktree: "halt_chase_min: 25\n", want: defaultsWith(func(c *Config) { c.HaltChaseMin = 25 })},
		{name: "a halt_chase_min of 0 is refused naming the key in full", worktree: "halt_chase_min: 0\n", wantErr: []string{`"beam.halt_chase_min"`, "at least 1", "lym config beam --set halt_chase_min=<value>"}},
		{name: "an intake_interval_min of 5 and a triage_wait_h of 1 resolve as set", worktree: "intake_interval_min: 5\ntriage_wait_h: 1\n", want: defaultsWith(func(c *Config) { c.IntakeIntervalMin, c.TriageWaitH = 5, 1 })},
		{name: "an intake_interval_min of 4 is refused naming the key in full", worktree: "intake_interval_min: 4\n", wantErr: []string{`"beam.intake_interval_min"`, "at least 5", "lym config beam --set intake_interval_min=<value>"}},
		{name: "a triage_cadence of sometimes is refused naming the key and the values", worktree: "triage_cadence: sometimes\n", wantErr: []string{`"beam.triage_cadence"`, "sometimes", "[immediate batch off]", "lym config beam --set triage_cadence="}},
		{name: "a triage_batch_min of 0 is refused naming the key", worktree: "triage_batch_min: 0\n", wantErr: []string{`"beam.triage_batch_min"`, "a whole number of at least 1", "lym config beam --set triage_batch_min="}},
		{name: "a triage_batch_count of -1 is refused naming the key", local: "triage_batch_count: -1\n", wantErr: []string{`"beam.triage_batch_count"`, "a whole number of at least 0", "lym config beam --layer local --set triage_batch_count="}},
		{name: "a triage_wait_h of 0 is refused naming the key in full", local: "triage_wait_h: 0\n", wantErr: []string{`"beam.triage_wait_h"`, "at least 1", "lym config beam --set triage_wait_h=<value>"}},
		{name: "an orch_wake_batched of run-notice and a report_batch_min of 5 resolve as set", worktree: "orch_wake_batched: run-notice\nreport_batch_min: 5\n", want: defaultsWith(func(c *Config) { c.OrchWakeBatched, c.ReportBatchMin = "run-notice", 5 })},
		{name: "an empty orch_wake_batched batches none", local: "orch_wake_batched: \"\"\n", want: defaultsWith(func(c *Config) { c.OrchWakeBatched = "" })},
		{name: "an orch_wake_batched naming hand-back is refused naming the batchable classes", worktree: "orch_wake_batched: landing,hand-back\n", wantErr: []string{`"beam.orch_wake_batched"`, "names hand-back", "run-notice, landing, lym-settle", "lym config beam --set orch_wake_batched=<classes>"}},
		{name: "an orch_wake_batched naming chase is refused naming the batchable classes", local: "orch_wake_batched: chase\n", wantErr: []string{`"beam.orch_wake_batched"`, "names chase", "run-notice, landing, lym-settle"}},
		{name: "a report_batch_min of 0 is refused naming the key in full", worktree: "report_batch_min: 0\n", wantErr: []string{`"beam.report_batch_min"`, "at least 1", "lym config beam --set report_batch_min=<value>"}},
		{name: "a triage_agent_timeout_min of 0 is refused naming the key in full", local: "triage_agent_timeout_min: 0\n", wantErr: []string{`"beam.triage_agent_timeout_min"`, "at least 1", "lym config beam --set triage_agent_timeout_min=<value>"}},
		{name: "an answerer and an answerer_timeout_min resolve as set", worktree: "answerer: opus\nanswerer_timeout_min: 5\n", want: defaultsWith(func(c *Config) { c.Answerer, c.AnswererTimeoutMin = "opus", 5 })},
		{name: "an answerer_timeout_min of 0 is refused naming the key in full", worktree: "answerer_timeout_min: 0\n", wantErr: []string{`"beam.answerer_timeout_min"`, "at least 1", "lym config beam --set answerer_timeout_min=<value>"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := t.TempDir(), t.TempDir()
			boardDocument := tt.board
			if boardDocument == "" {
				boardDocument = ConfigTemplate()
			}
			writeBeamLayer(t, board, boardDocument)
			// An anchor with no _lym beside a told board dir has its worktree and local layers skipped,
			// so a local-only case still writes an empty worktree layer to mark the anchor.
			if tt.worktree != "" || tt.local != "" {
				writeBeamLayer(t, anchor, tt.worktree)
			}
			if tt.local != "" {
				path := configengine.LocalFile(anchor, "beam")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(tt.local), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
				}
			}

			got, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("LoadConfig() = _, nil; want an error containing %q", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("LoadConfig() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

// TestAutonomyLevels_EveryCheckingPathTakesTheTwoLevels pins one value set for every checking path.
// The lookup, the load's check and the local values check take halts and full alike.
// Each refuses any other value the same way, and names the level to write in place of a boolean or an earlier name.
// The local values check is what a board run_settings goes through.
func TestAutonomyLevels_EveryCheckingPathTakesTheTwoLevels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		document string
		// want is the level the lookup answers.
		want AutonomyLevel
		// wantRefused says every path refuses the value, and the lookup then reads AutonomyHalts.
		wantRefused bool
		// wantRenamed is the level a refusal names to write in the value's place, "" for a refusal naming the levels.
		wantRenamed AutonomyLevel
	}{
		{name: "halts reads halts", document: "autonomy: halts\n", want: AutonomyHalts},
		{name: "full reads full", document: "autonomy: full\n", want: AutonomyFull},
		{name: "a quoted full reads full", document: "autonomy: \"full\"\n", want: AutonomyFull},
		{name: "the retired off is refused", document: "autonomy: off\n", want: AutonomyHalts, wantRefused: true, wantRenamed: AutonomyHalts},
		{name: "the boolean true is refused", document: "autonomy: true\n", want: AutonomyHalts, wantRefused: true, wantRenamed: AutonomyHalts},
		{name: "the boolean false is refused", document: "autonomy: false\n", want: AutonomyHalts, wantRefused: true, wantRenamed: AutonomyHalts},
		{name: "the text true is refused", document: "autonomy: \"true\"\n", want: AutonomyHalts, wantRefused: true, wantRenamed: AutonomyHalts},
		{name: "the renamed unattended is refused", document: "autonomy: unattended\n", want: AutonomyHalts, wantRefused: true, wantRenamed: AutonomyFull},
		{name: "an unknown text is refused", document: "autonomy: maybe\n", want: AutonomyHalts, wantRefused: true},
		{name: "a number is refused", document: "autonomy: 1\n", want: AutonomyHalts, wantRefused: true},
	}
	checkRefusal := func(t *testing.T, path string, err error, renamed AutonomyLevel) {
		t.Helper()
		if err == nil {
			t.Errorf("%s = nil; want a refusal", path)
			return
		}
		if !errors.Is(err, configengine.ErrInvalid) {
			t.Errorf("%s = %v; want it marked configengine.ErrInvalid", path, err)
		}
		wants := []string{"[halts full]", "lym config beam --set autonomy=<halts|full>"}
		if renamed != "" {
			wants = []string{"write " + string(renamed) + " in its place", "lym config beam --set autonomy=" + string(renamed)}
		}
		for _, want := range wants {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s = %q; want it to contain %q", path, err.Error(), want)
			}
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, ConfigTemplate())
			writeBeamLayer(t, anchor, tt.document)

			got, lookupErr := LookupAutonomy(anchorChain(anchor))
			if got != tt.want {
				t.Errorf("LookupAutonomy() = %q; want %q", got, tt.want)
			}
			_, loadErr := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
			localErr := CheckLocalValues([]byte(tt.document))
			if tt.wantRefused {
				checkRefusal(t, "LookupAutonomy()", lookupErr, tt.wantRenamed)
				checkRefusal(t, "LoadConfig()", loadErr, tt.wantRenamed)
				checkRefusal(t, "CheckLocalValues()", localErr, tt.wantRenamed)
				return
			}
			if lookupErr != nil || loadErr != nil || localErr != nil {
				t.Errorf("LookupAutonomy(), LoadConfig(), CheckLocalValues() = %v, %v, %v; want nil from each", lookupErr, loadErr, localErr)
			}
		})
	}
}
