// tasksetting_test.go pins the lookup of the per-task beam settings:
// when a place's files, a board entry's values or the template decide, and the refusal of a bad value.
// It pins that a beam not on this machine is passed over, and that such a beam stops the beam.account lookup.

package dobbyengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeBeamLocalLayer writes document as the local beam override under anchor's .lym.
func writeBeamLocalLayer(t *testing.T, anchor, document string) {
	t.Helper()
	path := configengine.LocalFile(anchor, "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// anchorChain returns a chain of worktree places, one per anchor in order, the last the prime's.
func anchorChain(anchors ...string) TaskSettingChain {
	var chain TaskSettingChain
	for _, anchor := range anchors {
		chain.Places = append(chain.Places, TaskSettingPlace{Anchor: anchor})
	}
	return chain
}

// lookupAsText runs the lookup of key and returns its answer as on or off text where the key is a switch.
// beam.pull_request's review reads as on.
func lookupAsText(key string, chain TaskSettingChain) (string, error) {
	if key == LandNoticeKey || key == AutonomyKey {
		lookup := LookupLandNotice
		if key == AutonomyKey {
			lookup = func(chain TaskSettingChain) (bool, error) {
				level, err := LookupAutonomy(chain)
				return level == AutonomyOn, err
			}
		}
		on, err := lookup(chain)
		if err != nil {
			return "", err
		}
		if on {
			return LandNoticeOn, nil
		}
		return LandNoticeOff, nil
	}
	if key == RunWatchKey {
		return LookupRunWatch(chain)
	}
	if key == WindowPlacementKey {
		got, _, err := LookupWithSource(chain, key)
		return got, err
	}
	if key == AccountKey {
		got, _, err := LookupAccount(chain)
		return got, err
	}
	got, err := LookupPullRequest(chain)
	if got == PullRequestReview {
		return LandNoticeOn, err
	}
	return got, err
}

// settingDocument returns a beam document setting key to value, or "" when value is empty.
// beam.autonomy's value is written unquoted.
// beam.pull_request's on is written as review.
func settingDocument(key, value string) string {
	if value == "" {
		return ""
	}
	if key == PullRequestKey && value == "on" {
		value = PullRequestReview
	}
	if key == AutonomyKey {
		return key + ": " + value + "\n"
	}
	return key + ": \"" + value + "\"\n"
}

func TestLookupTaskSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// Each row sets on or off at some places, empty meaning the place sets nothing, and runs under both keys.
	tests := []struct {
		name string
		// task, parent and prime are the files of the chain's places, nearest first:
		// the worktree files of the task and the parent, and the board dir's file, the prime's tracked config.
		task, parent, prime string
		// primeWorktree is a worktree file in the prime's anchor, which the lookup never reads.
		primeWorktree string
		// taskLocal is the task's local file.
		taskLocal string
		want      string
		// wantSource is the place index LookupWithSource names as the place that set the value.
		wantSource int
	}{
		{name: "the task's local file wins over its worktree file and over the parent", task: "off", taskLocal: "on", parent: "off", want: "on", wantSource: 0},
		{name: "the task's local file turns a worktree on off", task: "on", taskLocal: "off", parent: "on", want: "off", wantSource: 0},
		{name: "a task that sets nothing takes the parent's value over the prime's", parent: "off", prime: "on", want: "off", wantSource: 1},
		{name: "a lower value overrides a parent's on", task: "off", parent: "on", want: "off", wantSource: 0},
		{name: "a lower value overrides a parent's off", task: "on", parent: "off", want: "on", wantSource: 0},
		{name: "the prime's own file applies when nothing nearer sets the key", prime: "off", want: "off", wantSource: 2},
		{name: "the prime's on reaches a task when nothing nearer sets the key", prime: "on", want: "on", wantSource: 2},
		{name: "the board dir's file decides for the prime over a worktree file in its anchor", prime: "off", primeWorktree: "on", want: "off", wantSource: 2},
	}
	for _, key := range []string{PullRequestKey, LandNoticeKey, AutonomyKey} {
		for _, tt := range tests {
			t.Run(key+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				taskDir, parentDir, primeDir, boardDir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
				for dir, value := range map[string]string{taskDir: tt.task, parentDir: tt.parent, boardDir: tt.prime, primeDir: tt.primeWorktree} {
					if value != "" {
						writeBeamLayer(t, dir, settingDocument(key, value))
					}
				}
				if tt.taskLocal != "" {
					writeBeamLocalLayer(t, taskDir, settingDocument(key, tt.taskLocal))
				}

				chain := anchorChain(taskDir, parentDir, primeDir)
				chain.Places[2].Board = boardDir
				got, err := lookupAsText(key, chain)
				if err != nil || got != tt.want {
					t.Errorf("lookup of %s = %q, %v; want %q", key, got, err, tt.want)
				}
				if _, source, err := LookupWithSource(chain, key); err != nil || source != tt.wantSource {
					t.Errorf("LookupWithSource(%s) source = %d, %v; want %d", key, source, err, tt.wantSource)
				}
			})
		}
	}

	t.Run("run_watch takes the nearest value that sets it, else the template's", func(t *testing.T) {
		t.Parallel()
		rows := []struct {
			name                           string
			task, taskLocal, parent, prime string
			want                           string
		}{
			{name: "the task's local file wins over its worktree file", task: RunWatchOff, taskLocal: RunWatchRows, want: RunWatchRows},
			{name: "a task that sets nothing takes the parent's value over the prime's", parent: RunWatchOff, prime: RunWatchRows, want: RunWatchOff},
			{name: "nothing set anywhere takes the template's value", want: RunWatchStops},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				taskDir, parentDir, primeDir := t.TempDir(), t.TempDir(), t.TempDir()
				for dir, value := range map[string]string{taskDir: row.task, parentDir: row.parent, primeDir: row.prime} {
					if value != "" {
						writeBeamLayer(t, dir, settingDocument(RunWatchKey, value))
					}
				}
				if row.taskLocal != "" {
					writeBeamLocalLayer(t, taskDir, settingDocument(RunWatchKey, row.taskLocal))
				}

				got, err := LookupRunWatch(anchorChain(taskDir, parentDir, primeDir))
				if err != nil || got != row.want {
					t.Errorf("LookupRunWatch() = %q, %v; want %q", got, err, row.want)
				}
			})
		}
	})

	t.Run("window_placement takes the nearest value that sets it, else the template's", func(t *testing.T) {
		t.Parallel()
		rows := []struct {
			name                   string
			headLocal, beam, prime string
			want                   string
		}{
			{name: "a beam's head takes its local file over its parent's worktree file", headLocal: "same", beam: "next", want: "same"},
			{name: "a task that sets nothing takes its beam's value over the prime's", beam: "same", prime: "next", want: "same"},
			{name: `nothing set anywhere takes the template's ""`, want: ""},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				headDir, beamDir, primeDir := t.TempDir(), t.TempDir(), t.TempDir()
				for dir, value := range map[string]string{beamDir: row.beam, primeDir: row.prime} {
					if value != "" {
						writeBeamLayer(t, dir, settingDocument(WindowPlacementKey, value))
					}
				}
				if row.headLocal != "" {
					// The head's worktree file sets nothing, so its local file alone sets the key.
					writeBeamLayer(t, headDir, "")
					writeBeamLocalLayer(t, headDir, settingDocument(WindowPlacementKey, row.headLocal))
				}

				got, _, err := LookupWithSource(anchorChain(headDir, beamDir, primeDir), WindowPlacementKey)
				if err != nil || got != row.want {
					t.Errorf("LookupWithSource(window_placement) = %q, %v; want %q", got, err, row.want)
				}
			})
		}
	})

	t.Run("the triage keys read from a place, from an entry's run_settings and from the template, and refuse what they do not take", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, key string
			// document is the prime's beam.yaml, empty for a prime that sets nothing.
			document string
			// entry is the head entry's run_settings value, nil for an entry that sets nothing.
			entry   any
			want    string
			wantErr string
		}{
			{name: "CadenceFromAPlace", key: beamsetting.TriageCadenceKey, document: "triage_cadence: immediate\n", want: "immediate"},
			{name: "CadenceFromTheTemplate", key: beamsetting.TriageCadenceKey, want: "batch"},
			{name: "CadenceFromTheEntryOverAPlace", key: beamsetting.TriageCadenceKey, document: "triage_cadence: immediate\n", entry: "off", want: "off"},
			{name: "TypesFromAPlace", key: beamsetting.TriageTypesKey, document: "triage_types: \"bug,enhancement\"\n", want: "bug,enhancement"},
			{name: "TypesFromTheTemplate", key: beamsetting.TriageTypesKey, want: "bug"},
			{name: "QuietMinFromAPlace", key: beamsetting.TriageQuietMinKey, document: "triage_quiet_min: 2\n", want: "2"},
			{name: "QuietMinFromTheTemplate", key: beamsetting.TriageQuietMinKey, want: "5"},
			{name: "BatchMinFromAPlace", key: beamsetting.TriageBatchMinKey, document: "triage_batch_min: 30\n", want: "30"},
			{name: "BatchMinFromTheTemplate", key: beamsetting.TriageBatchMinKey, want: "240"},
			{name: "BatchCountFromAPlace", key: beamsetting.TriageBatchCountKey, document: "triage_batch_count: 0\n", want: "0"},
			{name: "BatchCountFromTheTemplate", key: beamsetting.TriageBatchCountKey, want: "10"},
			{name: "CadenceRefused", key: beamsetting.TriageCadenceKey, document: "triage_cadence: sometimes\n", wantErr: "[immediate batch off]"},
			{name: "TypesWithNoLabelRefused", key: beamsetting.TriageTypesKey, document: "triage_types: \" , \"\n", wantErr: "at least one type label"},
			{name: "QuietMinOfZeroRefused", key: beamsetting.TriageQuietMinKey, document: "triage_quiet_min: 0\n", wantErr: "at least 1"},
			{name: "BatchMinOfZeroRefused", key: beamsetting.TriageBatchMinKey, document: "triage_batch_min: 0\n", wantErr: "at least 1"},
			{name: "BatchMinAsTextRefused", key: beamsetting.TriageBatchMinKey, document: "triage_batch_min: \"30\"\n", wantErr: "a whole number"},
			{name: "BatchCountBelowZeroRefused", key: beamsetting.TriageBatchCountKey, document: "triage_batch_count: -1\n", wantErr: "at least 0"},
			{name: "BatchCountWithAFractionRefused", key: beamsetting.TriageBatchCountKey, entry: 2.5, wantErr: "a whole number"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				prime := t.TempDir()
				if tt.document != "" {
					writeBeamLayer(t, prime, tt.document)
				}
				head := TaskSettingPlace{Name: "t", Entry: true}
				if tt.entry != nil {
					head.RunSettings = beamRunSettings(tt.key, tt.entry)
				}
				chain := TaskSettingChain{Places: []TaskSettingPlace{head, {Anchor: prime}}}
				got, _, err := LookupWithSource(chain, tt.key)
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), keyName(tt.key)) {
						t.Errorf("LookupWithSource(%s) = %q, %v; want a refusal naming the key and %q", tt.key, got, err, tt.wantErr)
					}
					return
				}
				if err != nil || got != tt.want {
					t.Errorf("LookupWithSource(%s) = %q, %v; want %q", tt.key, got, err, tt.want)
				}
			})
		}
	})

	t.Run("pull_request trail passes through as set and a set merge-in is refused", func(t *testing.T) {
		t.Parallel()
		anchor := t.TempDir()
		writeBeamLayer(t, anchor, settingDocument(PullRequestKey, PullRequestTrail))
		if got, err := LookupPullRequest(anchorChain(anchor)); err != nil || got != PullRequestTrail {
			t.Errorf("LookupPullRequest with trail set = %q, %v; want trail", got, err)
		}
		refused := t.TempDir()
		writeBeamLayer(t, refused, settingDocument(PullRequestKey, PullRequestMergeIn))
		if got, err := LookupPullRequest(anchorChain(refused)); err == nil || !strings.Contains(err.Error(), "[review off trail]") {
			t.Errorf("LookupPullRequest with merge-in set = %q, %v; want a refusal naming [review off trail]", got, err)
		}
	})

	t.Run("a merge-in set in a board entry's run_settings is refused", func(t *testing.T) {
		t.Parallel()
		chain := TaskSettingChain{Places: []TaskSettingPlace{{Name: "t", Entry: true, RunSettings: beamRunSettings(PullRequestKey, PullRequestMergeIn)}, {}}}
		if got, err := LookupPullRequest(chain); err == nil || !strings.Contains(err.Error(), "[review off trail]") {
			t.Errorf("LookupPullRequest with merge-in in run_settings = %q, %v; want a refusal naming [review off trail]", got, err)
		}
	})

	t.Run("a merge task and a beam's own landing read their marks ahead of the places' settings", func(t *testing.T) {
		t.Parallel()
		setsOff := map[string]any{"beam": map[string]any{"pull_request": "off"}}
		tests := []struct {
			name  string
			chain TaskSettingChain
			want  string
		}{
			{"AMergeTaskInABeam", TaskSettingChain{Places: []TaskSettingPlace{{Name: "b-merge-in-2", Entry: true, MergeTask: true, RunSettings: setsOff}, {Name: "b"}, {}}}, PullRequestMergeIn},
			{"AMergeTaskInAGroupingProjectReadsItsSetting", TaskSettingChain{Places: []TaskSettingPlace{{Name: "g-merge-in", Entry: true, MergeTask: true, RunSettings: setsOff}, {Name: "g", Entry: true}, {}}}, PullRequestOff},
			{"AMergeTaskWithNoProjectReadsTheTemplate", TaskSettingChain{Places: []TaskSettingPlace{{Name: "x-merge-in", Entry: true, MergeTask: true}, {}}}, PullRequestReview},
			{"AnEntryNotMarkedAMergeTaskInABeamReadsItsSetting", TaskSettingChain{Places: []TaskSettingPlace{{Name: "b-task", Entry: true, RunSettings: setsOff}, {Name: "b"}, {}}}, PullRequestOff},
			{"ABeamMarkedForAnEndPullRequestLandsByReview", TaskSettingChain{Places: []TaskSettingPlace{{Name: "b", EndPullRequest: true}, {Name: "outer", Entry: true, RunSettings: setsOff}, {}}}, PullRequestReview},
			{"ATaskOfABeamMarkedForAnEndPullRequestReadsItsSetting", TaskSettingChain{Places: []TaskSettingPlace{{Name: "b-task", Entry: true, RunSettings: setsOff}, {Name: "b", EndPullRequest: true}, {}}}, PullRequestOff},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got, err := LookupPullRequest(tt.chain); err != nil || got != tt.want {
					t.Errorf("LookupPullRequest() = %q, %v; want %q", got, err, tt.want)
				}
			})
		}
	})

	t.Run("nothing set anywhere takes the template's values", func(t *testing.T) {
		t.Parallel()
		chain := anchorChain(t.TempDir(), t.TempDir())
		if got, err := LookupPullRequest(chain); err != nil || got != "review" {
			t.Errorf("LookupPullRequest() = %q, %v; want review", got, err)
		}
		if got, err := LookupLandNotice(chain); err != nil || got {
			t.Errorf("LookupLandNotice() = %v, %v; want false", got, err)
		}
		if got, err := LookupAutonomy(chain); err != nil || got != AutonomyOff {
			t.Errorf("LookupAutonomy() = %q, %v; want %q", got, err, AutonomyOff)
		}
		if got, source, err := LookupWithSource(chain, PullRequestKey); err != nil || got != "review" || source != TemplateSource {
			t.Errorf("LookupWithSource(pull_request) = %q, %d, %v; want review, %d", got, source, err, TemplateSource)
		}
	})
}

// placeSpec describes one place of a chain a test builds: its board entry's values and its worktree's files.
type placeSpec struct {
	// name is the place's slug, "" for the prime.
	name string
	// entry marks the place of a task, note or plain project.
	entry bool
	// runSettings and account are the entry's values.
	runSettings map[string]any
	account     string
	// worktree gives the place a worktree on this machine; file and local are its worktree and local beam documents.
	worktree    bool
	file, local string
	// absent marks a beam whose worktree is not on this machine.
	absent bool
	// board gives the place a Bolt directory of its own, holding file as its beam.yaml, as the prime's place has.
	board bool
	// currentCells marks the place's tracked beam.yaml as naming its autonomy cells by the current level names.
	currentCells bool
}

// markCellsCurrent marks the beam.yaml under dir as naming its autonomy cells by the current level names.
func markCellsCurrent(t *testing.T, dir string) {
	t.Helper()
	marker := configengine.ReinterpretedMarker(dir, AutonomyOffOnReinterpretationID)
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", marker, err)
	}
}

// buildChain builds the chain specs describe, writing each worktree place's files under a fresh anchor.
func buildChain(t *testing.T, specs []placeSpec) TaskSettingChain {
	t.Helper()
	var chain TaskSettingChain
	for _, spec := range specs {
		place := TaskSettingPlace{Name: spec.name, Entry: spec.entry, RunSettings: spec.runSettings, Account: spec.account, Absent: spec.absent}
		if spec.worktree {
			place.Anchor = t.TempDir()
			writeBeamLayer(t, place.Anchor, spec.file)
			if spec.local != "" {
				writeBeamLocalLayer(t, place.Anchor, spec.local)
			}
		}
		if spec.board {
			place.Board = t.TempDir()
			writeBeamLayer(t, place.Board, spec.file)
			if spec.currentCells {
				markCellsCurrent(t, place.Board)
			}
		}
		chain.Places = append(chain.Places, place)
	}
	return chain
}

// beamRunSettings returns run_settings setting the beam key to value.
func beamRunSettings(key string, value any) map[string]any {
	return map[string]any{beamsetting.Module: map[string]any{key: value}}
}

func TestLookupTaskSettings_BoardEntryPlaces(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		key   string
		specs []placeSpec
		want  string
		// wantSource is the place index that set the value, or TemplateSource.
		wantSource int
	}{
		{
			name: "a plain project's run_settings reach its member task",
			key:  AutonomyKey,
			specs: []placeSpec{
				{name: "task", entry: true},
				{name: "plain", entry: true, runSettings: beamRunSettings(AutonomyKey, "off")},
				{worktree: true, file: "autonomy: on\n"},
			},
			want: "off", wantSource: 1,
		},
		{
			name: "the task's own entry wins over its project",
			key:  AutonomyKey,
			specs: []placeSpec{
				{name: "task", entry: true, runSettings: beamRunSettings(AutonomyKey, "on")},
				{name: "plain", entry: true, runSettings: beamRunSettings(AutonomyKey, "off")},
				{worktree: true},
			},
			want: "on", wantSource: 0,
		},
		{
			name: "the task's worktree file wins over its entry",
			key:  AutonomyKey,
			specs: []placeSpec{
				{name: "task", entry: true, runSettings: beamRunSettings(AutonomyKey, "off"), worktree: true, file: "autonomy: on\n"},
				{worktree: true},
			},
			want: "on", wantSource: 0,
		},
		{
			name: "a task moved to another plain project reads the new project's value over the prime's",
			key:  AutonomyKey,
			specs: []placeSpec{
				{name: "moved", entry: true, worktree: true},
				{name: "new-plain", entry: true, runSettings: beamRunSettings(AutonomyKey, "on")},
				{worktree: true, file: "autonomy: off\n"},
			},
			want: "on", wantSource: 1,
		},
		{
			name: "plan_ahead on the task's entry is read with no worktree",
			key:  PlanAheadKey,
			specs: []placeSpec{
				{name: "task", entry: true, runSettings: beamRunSettings(PlanAheadKey, false)},
				{worktree: true, file: "plan_ahead: true\n"},
			},
			want: "false", wantSource: 0,
		},
		{
			name: "an entry naming another beam key leaves the chain to decide",
			key:  PlanAheadKey,
			specs: []placeSpec{
				{name: "task", entry: true, runSettings: beamRunSettings(RunWatchKey, RunWatchOff)},
				{worktree: true, file: "plan_ahead: false\n"},
			},
			want: "false", wantSource: 1,
		},
		{
			name: "a beam's own files decide, never values beside them",
			key:  AutonomyKey,
			specs: []placeSpec{
				{name: "task", entry: true},
				{name: "beam", worktree: true, file: "autonomy: off\n", runSettings: beamRunSettings(AutonomyKey, "on")},
				{worktree: true, file: "autonomy: on\n"},
			},
			want: "off", wantSource: 1,
		},
		{
			name: "a beam not on this machine is passed over",
			key:  AutonomyKey,
			specs: []placeSpec{
				{name: "task", entry: true},
				{name: "far-beam", absent: true},
				{worktree: true, file: "autonomy: off\n"},
			},
			want: "off", wantSource: 2,
		},
		{
			name: "a board entry's forked worktree file is passed over for the prime's window_placement",
			key:  WindowPlacementKey,
			specs: []placeSpec{
				{name: "task", entry: true, worktree: true, file: "window_placement: off\n"},
				{worktree: true, file: "window_placement: next\n"},
			},
			want: "next", wantSource: 1,
		},
		{
			name: "a board entry's run_settings window_placement wins over its forked worktree file",
			key:  WindowPlacementKey,
			specs: []placeSpec{
				{name: "task", entry: true, runSettings: beamRunSettings(WindowPlacementKey, "same"), worktree: true, file: "window_placement: off\n"},
				{worktree: true, file: "window_placement: next\n"},
			},
			want: "same", wantSource: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, source, err := LookupWithSource(buildChain(t, tt.specs), tt.key)
			if err != nil || got != tt.want || source != tt.wantSource {
				t.Errorf("LookupWithSource(%s) = %q, %d, %v; want %q, %d, nil", tt.key, got, source, err, tt.want, tt.wantSource)
			}
		})
	}

	t.Run("an entry's value the key does not take is refused naming the entry", func(t *testing.T) {
		t.Parallel()
		chain := buildChain(t, []placeSpec{{name: "task", entry: true, runSettings: beamRunSettings(PlanAheadKey, "yes")}, {worktree: true}})
		got, err := LookupPlanAhead(chain)
		if err == nil {
			t.Fatalf("LookupPlanAhead() = %v, nil; want a refusal", got)
		}
		for _, want := range []string{`the run_settings of the board entry "task"`, `"beam.plan_ahead"`, "yes", "must be true or false"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("LookupPlanAhead() error = %q; want it to contain %q", err.Error(), want)
			}
		}
	})
}

func TestGateHostOverrides_ListsThePlacesThatSetTheirOwn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	chain := buildChain(t, []placeSpec{
		{name: "beam", worktree: true, file: "gate_host: farm-first\n"},
		{name: "local-task", entry: true, runSettings: beamRunSettings(GateHostKey, "local")},
		{name: "plain-task", entry: true, worktree: true},
	})
	got, err := GateHostOverrides(chain.Places)
	want := []GateHostOverride{{Name: "beam", Value: "farm-first"}, {Name: "local-task", Value: "local"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("GateHostOverrides() = %v, %v; want %v, nil", got, err, want)
	}

	refused := buildChain(t, []placeSpec{{name: "task", entry: true, runSettings: beamRunSettings(GateHostKey, "moon")}})
	got, err = GateHostOverrides(refused.Places)
	if err == nil {
		t.Fatalf("GateHostOverrides() = %v, nil; want a refusal", got)
	}
	for _, part := range []string{`the run_settings of the board entry "task"`, "beam.gate_host", "moon"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("GateHostOverrides() error = %q; want it to contain %q", err.Error(), part)
		}
	}
}

func TestLookupAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The value comes from a file, a local file, an entry's account field, the head's pin or the template.
	const (
		fromFile = iota
		fromLocal
		fromEntry
		fromPin
		fromTemplate
	)
	tests := []struct {
		name  string
		specs []placeSpec
		pin   string
		// tasks looks up the account of the tasks at the head, which for a beam's or the prime's head is not its own.
		tasks bool
		want  string
		// wantSource is the place index that set the value, unused for fromTemplate.
		wantSource int
		wantFrom   int
	}{
		{
			name: "a beam's task_account decides the account of a task below it, over the beam's own account",
			specs: []placeSpec{
				{name: "task", entry: true},
				{name: "beam", worktree: true, file: "account: B\ntask_account: C\n"},
				{worktree: true, file: "account: D\n"},
			},
			want: "C", wantSource: 1, wantFrom: fromFile,
		},
		{
			name: "a nearer place setting only account decides over a farther place's task_account",
			specs: []placeSpec{
				{name: "task", entry: true},
				{name: "beam", worktree: true, file: "account: B\n"},
				{worktree: true, file: "task_account: C\n"},
			},
			want: "B", wantSource: 1, wantFrom: fromFile,
		},
		{
			name: "a task_account of \"\" leaves the tasks on the place's account",
			specs: []placeSpec{
				{name: "task", entry: true},
				{worktree: true, file: "account: B\ntask_account: \"\"\n"},
			},
			want: "B", wantSource: 1, wantFrom: fromFile,
		},
		{
			name: "a pin wins over the task's entry and every place's task_account",
			specs: []placeSpec{
				{name: "task", entry: true, account: "A"},
				{name: "beam", worktree: true, file: "task_account: C\n"},
				{worktree: true},
			},
			pin:  "D",
			want: "D", wantSource: 0, wantFrom: fromPin,
		},
		{
			name: "a beam's orch runs on its own account, whatever its task_account",
			specs: []placeSpec{
				{name: "beam", worktree: true, file: "account: B\ntask_account: C\n"},
				{worktree: true, file: "account: D\ntask_account: E\n"},
			},
			want: "B", wantSource: 0, wantFrom: fromFile,
		},
		{
			name: "a beam's orch that sets no account takes the account above, never its task_account",
			specs: []placeSpec{
				{name: "beam", worktree: true, file: "task_account: C\n"},
				{worktree: true, file: "account: D\ntask_account: E\n"},
			},
			want: "D", wantSource: 1, wantFrom: fromFile,
		},
		{
			name: "the tasks of a beam's head take its task_account",
			specs: []placeSpec{
				{name: "beam", worktree: true, file: "account: B\ntask_account: C\n"},
				{worktree: true},
			},
			tasks: true,
			want:  "C", wantSource: 0, wantFrom: fromFile,
		},
		{
			name: "a task's own worktree and local files never set it, and its entry's account does",
			specs: []placeSpec{
				{name: "task", entry: true, account: "3", worktree: true, file: "account: 5\n", local: "account: 6\n"},
				{name: "beam", worktree: true, file: "account: 2\n"},
				{worktree: true, file: "account: 4\n"},
			},
			want: "3", wantSource: 0, wantFrom: fromEntry,
		},
		{
			name: "a plain project's account reaches a task whose entry sets none",
			specs: []placeSpec{
				{name: "task", entry: true, worktree: true, file: "account: 5\n"},
				{name: "plain", entry: true, account: beamsetting.AccountAuto},
				{name: "beam", worktree: true, file: "account: 2\n"},
				{worktree: true},
			},
			want: beamsetting.AccountAuto, wantSource: 1, wantFrom: fromEntry,
		},
		{
			name: "with no entry setting it, the nearest beam above decides",
			specs: []placeSpec{
				{name: "task", entry: true, worktree: true, file: "account: 5\n"},
				{name: "beam", worktree: true, file: "account: 2\n"},
				{worktree: true, file: "account: 4\n"},
			},
			want: "2", wantSource: 1, wantFrom: fromFile,
		},
		{
			name: "a beam's own local file wins over its worktree file, text of a number answered as its decimal text",
			specs: []placeSpec{
				{name: "beam", worktree: true, file: "account: 2\n", local: "account: \"3\"\n"},
				{worktree: true, file: "account: 4\n"},
			},
			want: "3", wantSource: 0, wantFrom: fromLocal,
		},
		{
			name:  "the prime reads its own worktree file, an integer answered as its decimal text",
			specs: []placeSpec{{worktree: true, file: "account: 2\n"}},
			want:  "2", wantSource: 0, wantFrom: fromFile,
		},
		{
			name:  "a letter is answered as itself",
			specs: []placeSpec{{worktree: true, file: "account: B\n"}},
			want:  "B", wantSource: 0, wantFrom: fromFile,
		},
		{
			name:  "the legacy default is answered as auto",
			specs: []placeSpec{{worktree: true, file: "account: default\n"}},
			want:  beamsetting.AccountAuto, wantSource: 0, wantFrom: fromFile,
		},
		{
			name:  "a beam that sets nothing takes the prime's value",
			specs: []placeSpec{{name: "beam", worktree: true}, {worktree: true, file: "account: auto\n"}},
			want:  beamsetting.AccountAuto, wantSource: 1, wantFrom: fromFile,
		},
		{
			name:  "a prime that sets nothing takes the template's default",
			specs: []placeSpec{{worktree: true}},
			want:  beamsetting.AccountAuto, wantFrom: fromTemplate,
		},
		{
			name: "a beam not on this machine is never reached past an entry that sets the account",
			specs: []placeSpec{
				{name: "task", entry: true, account: "2"},
				{name: "far-beam", absent: true},
				{worktree: true},
			},
			want: "2", wantSource: 0, wantFrom: fromEntry,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			chain := buildChain(t, tt.specs)
			chain.Pin = tt.pin
			var wantPlace string
			switch tt.wantFrom {
			case fromFile:
				wantPlace = configengine.ConfigFile(chain.Places[tt.wantSource].Anchor, "beam")
			case fromLocal:
				wantPlace = configengine.LocalFile(chain.Places[tt.wantSource].Anchor, "beam")
			case fromEntry:
				wantPlace = fmt.Sprintf("the account of the board entry %q", chain.Places[tt.wantSource].Name)
			case fromPin:
				wantPlace = "the account pin of the task's worktree on this machine"
			case fromTemplate:
				wantPlace = "beam.yaml's template"
			}

			lookup, lookupName := LookupAccount, "LookupAccount"
			if tt.tasks {
				lookup, lookupName = LookupTaskAccount, "LookupTaskAccount"
			}
			got, place, err := lookup(chain)
			if err != nil || got != tt.want || place != wantPlace {
				t.Errorf("%s() = %q, %q, %v; want %q, %q, nil", lookupName, got, place, err, tt.want, wantPlace)
			}
			wantSource := tt.wantSource
			if tt.wantFrom == fromTemplate {
				wantSource = TemplateSource
			}
			key := AccountKey
			if tt.tasks {
				key = TaskAccountKey
			}
			if gotValue, gotSource, err := LookupWithSource(chain, key); err != nil || gotValue != tt.want || gotSource != wantSource {
				t.Errorf("LookupWithSource(%q) = %q, %d, %v; want %q, %d, nil", key, gotValue, gotSource, err, tt.want, wantSource)
			}
		})
	}

	stops := []struct {
		name string
		head placeSpec
		// want are texts the stop holds, and refused one it must not.
		want    []string
		refused string
	}{
		{
			name:    "a beam not on this machine stops a task's lookup naming the beam and its entry",
			head:    placeSpec{name: "task", entry: true},
			want:    []string{`"far-beam"`, `"task"`, "way forward:", "lym board upsert"},
			refused: "lym config beam",
		},
		{
			name:    "a beam not on this machine stops a beam's lookup naming its own beam.yaml",
			head:    placeSpec{name: "near-beam", worktree: true},
			want:    []string{`"far-beam"`, `"near-beam"`, "way forward:", "lym config beam --set account="},
			refused: "lym board upsert",
		},
	}
	for _, tt := range stops {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			chain := buildChain(t, []placeSpec{
				tt.head,
				{name: "far-beam", absent: true},
				{worktree: true, file: "account: 4\n"},
			})
			_, _, err := LookupAccount(chain)
			if beam, absent := IsAccountBeamAbsent(err); !absent || beam != "far-beam" {
				t.Fatalf("IsAccountBeamAbsent(LookupAccount() error %v) = %q, %v; want far-beam, true", err, beam, absent)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("LookupAccount() error = %q; want it to contain %q", err.Error(), want)
				}
			}
			if strings.Contains(err.Error(), tt.refused) {
				t.Errorf("LookupAccount() error = %q; want it not to name %q", err.Error(), tt.refused)
			}
		})
	}
}

func TestLookupTaskSettings_ExpandsAnEnvMarkerWithThePlacesEnvFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// env is the place's .env file.
		env string
		// want is the lookup's answer; wantRefusal names a substring of its refusal instead.
		want, wantRefusal string
	}{
		{name: "a marker the place's .env resolves reads as its value", env: "LYM_TEST_PULL_REQUEST_MODE=trail\n", want: PullRequestTrail},
		{name: "a marker that resolves to a value the key does not take is refused", env: "LYM_TEST_PULL_REQUEST_MODE=required\n", wantRefusal: "required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			writeBeamLayer(t, anchor, "pull_request: \"${env:LYM_TEST_PULL_REQUEST_MODE}\"\n")
			if err := os.WriteFile(filepath.Join(anchor, ".env"), []byte(tt.env), 0o644); err != nil {
				t.Fatalf("WriteFile(.env) = %v; want nil", err)
			}

			got, err := LookupPullRequest(anchorChain(anchor))
			if tt.wantRefusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) {
					t.Errorf("LookupPullRequest() = %q, %v; want a refusal containing %q", got, err, tt.wantRefusal)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("LookupPullRequest() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

//testtiming:keep pins the lookup refusal naming the setting file, the value and the way forward, which the lookup rows never read
func TestLookupTaskSettings_RefusesAValueTheKeyDoesNotTake(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		key   string
		value string
		// local writes the bad value into the local file instead of the worktree file.
		local bool
		// wantValues, when set, is the list of values the refusal must name.
		wantValues string
	}{
		{name: "run_watch all in a worktree file", key: RunWatchKey, value: "all", wantValues: "[stops rows off]"},
		{name: "window_placement left in a worktree file", key: WindowPlacementKey, value: "left", wantValues: "[ off same next]"},
		{name: "pull_request required in a worktree file", key: PullRequestKey, value: "required"},
		{name: "land_notice all in a worktree file", key: LandNoticeKey, value: "all"},
		{name: "land_notice per-task in a worktree file", key: LandNoticeKey, value: "per-task"},
		{name: "pull_request on, renamed to review, in a worktree file", key: PullRequestKey, value: "on"},
		{name: "pull_request merge, renamed to trail, in a local file", key: PullRequestKey, value: "merge", local: true},
		{name: "pull_request unknown in a local file", key: PullRequestKey, value: "maybe", local: true},
		{name: "autonomy yes in a worktree file", key: AutonomyKey, value: "yes"},
		{name: "account above 26 in a worktree file", key: AccountKey, value: "27", wantValues: "claude.account_letters"},
		{name: "autonomy unattended, renamed to on, in a local file", key: AutonomyKey, value: "unattended", local: true},
		{name: "autonomy true, renamed to off, in a worktree file", key: AutonomyKey, value: "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			document := tt.key + ": \"" + tt.value + "\"\n"
			wantPath := configengine.ConfigFile(anchor, "beam")
			wantCommand := "lym config beam --set "
			if tt.local {
				writeBeamLocalLayer(t, anchor, document)
				wantPath = configengine.LocalFile(anchor, "beam")
				wantCommand = "lym config beam --layer local --set "
			} else {
				writeBeamLayer(t, anchor, document)
			}

			_, err := lookupAsText(tt.key, anchorChain(anchor))
			if err == nil {
				t.Fatalf("lookup of %s = _, nil; want a refusal", tt.key)
			}
			for _, want := range []string{wantPath, tt.key, tt.value, tt.wantValues, wantCommand + tt.key + "="} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("lookup error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}
