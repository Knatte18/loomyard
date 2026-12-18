// reinterpret_test.go pins the rewrite of a hub's retired beam.pull_request and beam.land_notice values.
// It pins the rewrite of beam.pull_request's renamed on and merge, and of beam.autonomy's renamed unattended, too.
// It also pins the flags raised for a retired value in the worktrees' own files it is told.
// It pins the carry of the board entries' beam settings into the worktrees that need them.
// It pins the rename of unattended in the worktrees' local files, and of every renamed value in their own files.

package dobbyengine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReinterpretPerTaskSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const requiredFlag = "does not keep what required meant"
	tests := []struct {
		name     string
		existing string
		// primeWorktree and primeLocal are the prime's own files, written when set.
		primeWorktree, primeLocal string
		// wantValues are the top-level scalars the output must decode to.
		wantValues map[string]any
		// wantRewrote holds one substring per rewrote line, in order.
		wantRewrote []string
		// wantFlagged holds one substring list per flagged line, in order.
		// {worktree} and {local} stand for the paths of the prime's worktree and local files.
		wantFlagged [][]string
		// wantKept are texts the output must still hold, such as comments.
		wantKept []string
	}{
		{
			name:        "a required pull_request becomes review and is flagged for what review does not keep",
			existing:    "pull_request: required\n",
			wantValues:  map[string]any{"pull_request": "review"},
			wantRewrote: []string{"pull_request: required is retired; it now reads review"},
			wantFlagged: [][]string{{"pull_request: required", requiredFlag, "lym beam ready", "lym config beam --set pull_request=trail` in the prime's worktree", "GitHub branch rules"}},
		},
		{
			name:        "an all land_notice becomes on",
			existing:    "land_notice: all\n",
			wantValues:  map[string]any{"land_notice": "on"},
			wantRewrote: []string{"land_notice: all is retired; it now reads on"},
		},
		{
			name:        "a per-task land_notice becomes off",
			existing:    "land_notice: per-task\n",
			wantValues:  map[string]any{"land_notice": "off"},
			wantRewrote: []string{"land_notice: per-task is retired; it now reads off"},
		},
		{
			name:        "comments and other keys survive the rewrite of every retired value",
			existing:    "# the beam's settings\nmax_runs: 3  # at most three\npull_request: required  # how a task lands\nland_notice: all\nadopt_fix_tries: 2\n",
			wantValues:  map[string]any{"max_runs": 3, "pull_request": "review", "land_notice": "on", "adopt_fix_tries": 2},
			wantRewrote: []string{"pull_request: required is retired", "land_notice: all is retired"},
			wantFlagged: [][]string{{"pull_request: required", requiredFlag}},
			wantKept:    []string{"# the beam's settings", "# at most three", "# how a task lands"},
		},
		{
			name:       "current values are left alone beside a retired one",
			existing:   "pull_request: trail\nland_notice: per-task\n",
			wantValues: map[string]any{"pull_request": "trail", "land_notice": "off"},
			wantRewrote: []string{
				"land_notice: per-task is retired",
			},
		},
		{
			name:       "a file with only current values comes back unchanged",
			existing:   "# keep this\nmax_runs:   3\npull_request: \"off\"\nland_notice: on\n",
			wantValues: map[string]any{"max_runs": 3, "pull_request": "off", "land_notice": "on"},
		},
		{
			name:       "an empty file comes back unchanged",
			existing:   "",
			wantValues: map[string]any{},
		},
		{
			name:          "a retired value in the prime's worktree file is flagged with its file and the way forward",
			existing:      "max_runs: 3\n",
			primeWorktree: "pull_request: required\n",
			wantValues:    map[string]any{"max_runs": 3},
			wantFlagged: [][]string{
				{"{worktree}", "pull_request: required", "lym config beam --set pull_request=review", "in the prime", requiredFlag},
				{"a worktree file's beam.pull_request now decides that worktree's own landing", "{worktree}"},
			},
		},
		{
			name:        "a retired value in the prime's local file is flagged with its file and the way forward",
			existing:    "max_runs: 3\n",
			primeLocal:  "land_notice: per-task\n",
			wantValues:  map[string]any{"max_runs": 3},
			wantFlagged: [][]string{{"{local}", "land_notice: per-task", "lym config beam --layer local --set land_notice=off"}},
		},
		{
			name:          "current values in the prime's files flag only that a worktree's pull_request decides its own landing",
			existing:      "max_runs: 3\n",
			primeWorktree: "pull_request: trail\n",
			primeLocal:    "land_notice: \"on\"\n",
			wantValues:    map[string]any{"max_runs": 3},
			wantFlagged:   [][]string{{"a worktree file's beam.pull_request now decides that worktree's own landing", "{worktree}"}},
		},
		{
			name:        "a prime file that does not read is flagged and the hub file is still rewritten",
			existing:    "land_notice: all\n",
			primeLocal:  "no_such_key: 1\n",
			wantValues:  map[string]any{"land_notice": "on"},
			wantRewrote: []string{"land_notice: all is retired"},
			wantFlagged: [][]string{{"could not be read", "{local}"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var worktrees []configengine.HubWorktree
			worktreeFile, localFile := "", ""
			if tt.primeWorktree != "" || tt.primeLocal != "" {
				anchor := t.TempDir()
				worktrees = []configengine.HubWorktree{{Name: "prime", Anchor: anchor, Main: true}}
				worktreeFile = configengine.ConfigFile(anchor, "beam")
				localFile = configengine.LocalFile(anchor, "beam")
				writeBeamLayer(t, anchor, tt.primeWorktree)
				if tt.primeLocal != "" {
					writeBeamLocalLayer(t, anchor, tt.primeLocal)
				}
			}

			got, rewrote, flagged, err := ReinterpretPerTaskSettings([]byte(tt.existing), worktrees)
			if err != nil {
				t.Fatalf("ReinterpretPerTaskSettings() error = %v; want nil", err)
			}
			if len(rewrote) != len(tt.wantRewrote) {
				t.Fatalf("ReinterpretPerTaskSettings() rewrote = %q; want %d lines", rewrote, len(tt.wantRewrote))
			}
			for i, want := range tt.wantRewrote {
				if !strings.Contains(rewrote[i], want) {
					t.Errorf("rewrote[%d] = %q; want it to contain %q", i, rewrote[i], want)
				}
			}
			if len(tt.wantRewrote) == 0 && string(got) != tt.existing {
				t.Errorf("ReinterpretPerTaskSettings() = %q; want the input back byte for byte %q", got, tt.existing)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("ReinterpretPerTaskSettings() flagged = %q; want %d lines", flagged, len(tt.wantFlagged))
			}
			for i, wants := range tt.wantFlagged {
				for _, want := range wants {
					want = strings.NewReplacer("{worktree}", worktreeFile, "{local}", localFile).Replace(want)
					if !strings.Contains(flagged[i], want) {
						t.Errorf("flagged[%d] = %q; want it to contain %q", i, flagged[i], want)
					}
				}
			}

			var decoded map[string]any
			if err := yaml.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("output %q does not parse: %v", got, err)
			}
			if len(decoded) != len(tt.wantValues) {
				t.Errorf("output decodes to %v; want %v", decoded, tt.wantValues)
			}
			for key, want := range tt.wantValues {
				if decoded[key] != want {
					t.Errorf("output %s = %v; want %v\n%s", key, decoded[key], want, got)
				}
			}
			for _, kept := range tt.wantKept {
				if !strings.Contains(string(got), kept) {
					t.Errorf("output = %q; want it to keep %q", got, kept)
				}
			}
		})
	}
}

// TestReinterpretPerTaskSettings_ToldWorktrees pins that the flags land at the anchors the reinterpretation is told.
// A worktree whose anchor differs from the prime's is read there, and a directory it is not told of is never read.
//
//testtiming:keep pins that a directory no told worktree names is never read for a retired value
func TestReinterpretPerTaskSettings_ToldWorktrees(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := t.TempDir()
	primeAnchor := filepath.Join(hub, "prime")
	beamAnchor := filepath.Join(hub, "beam-a", "code")
	// The directory at the prime's own anchor offset, and a records sibling holding a .git entry, are not told.
	decoy := filepath.Join(hub, "beam-a")
	sibling := filepath.Join(hub, "beam-a-records")
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", sibling, err)
	}
	if err := os.WriteFile(filepath.Join(sibling, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(.git) = %v; want nil", err)
	}
	writeBeamLayer(t, primeAnchor, "max_runs: 1\n")
	writeBeamLayer(t, beamAnchor, "pull_request: required\n")
	writeBeamLayer(t, decoy, "land_notice: all\n")
	writeBeamLayer(t, sibling, "land_notice: per-task\n")
	worktrees := []configengine.HubWorktree{
		{Name: "prime", Anchor: primeAnchor, Main: true},
		{Name: "beam-a", Anchor: beamAnchor},
	}

	_, _, flagged, err := ReinterpretPerTaskSettings(nil, worktrees)
	if err != nil {
		t.Fatalf("ReinterpretPerTaskSettings() error = %v; want nil", err)
	}

	wantFlag := []string{configengine.ConfigFile(beamAnchor, "beam"), "pull_request: required", "lym config beam --set pull_request=review", "in the worktree beam-a"}
	if !containsLineWith(flagged, wantFlag...) {
		t.Errorf("flagged = %q; want a line containing every one of %q", flagged, wantFlag)
	}
	for _, untold := range []string{configengine.ConfigFile(decoy, "beam"), configengine.ConfigFile(sibling, "beam")} {
		if containsLineWith(flagged, untold) {
			t.Errorf("flagged = %q; want %s never read, since it was not told", flagged, untold)
		}
	}
}

func TestReinterpretPullRequestMergeIn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const existing = "max_runs: 3\npull_request: merge-in\n"
	tests := []struct {
		name string
		// worktreeFile and localFile are the own files of a worktree called beam-a, the local one written when set.
		worktreeFile, localFile string
		// wantFlagged holds the flagged lines, in order.
		// {worktree} and {local} stand for the paths of the worktree's own file and local file.
		wantFlagged []string
	}{
		{
			name:         "a merge-in in a worktree's own file is flagged with the values the key takes",
			worktreeFile: "pull_request: merge-in\n",
			wantFlagged: []string{
				"{worktree} sets beam.pull_request: merge-in, which no layer takes now, so beam.yaml stops loading there; " +
					"way forward: run `lym config beam --set pull_request=<review|off|trail>` in the worktree beam-a",
			},
		},
		{
			name:      "a merge-in in a worktree's local file is flagged with the local layer's command",
			localFile: "pull_request: merge-in\n",
			wantFlagged: []string{
				"{local} sets beam.pull_request: merge-in, which no layer takes now, so beam.yaml stops loading there; " +
					"way forward: run `lym config beam --layer local --set pull_request=<review|off|trail>` in the worktree beam-a",
			},
		},
		{name: "a kept value is not flagged", worktreeFile: "pull_request: trail\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			writeBeamLayer(t, anchor, tt.worktreeFile)
			if tt.localFile != "" {
				writeBeamLocalLayer(t, anchor, tt.localFile)
			}
			worktrees := []configengine.HubWorktree{{Name: "beam-a", Anchor: anchor}}

			got, rewrote, flagged, err := ReinterpretPullRequestMergeIn([]byte(existing), worktrees)
			if err != nil || string(got) != existing || len(rewrote) != 0 {
				t.Errorf("ReinterpretPullRequestMergeIn() = %q, rewrote %q, %v; want the hub file back unchanged with nothing rewritten", got, rewrote, err)
			}
			replacer := strings.NewReplacer("{worktree}", configengine.ConfigFile(anchor, "beam"), "{local}", configengine.LocalFile(anchor, "beam"))
			var wantFlagged []string
			for _, line := range tt.wantFlagged {
				wantFlagged = append(wantFlagged, replacer.Replace(line))
			}
			if !slices.Equal(flagged, wantFlagged) {
				t.Errorf("ReinterpretPullRequestMergeIn() flagged = %q; want %q", flagged, wantFlagged)
			}
		})
	}
}

func TestReinterpretPullRequestMergeIn_UnreadableFileIsFlagged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	anchor := t.TempDir()
	writeBeamLayer(t, anchor, "pull_request: [unclosed\n")

	_, _, flagged, err := ReinterpretPullRequestMergeIn([]byte("max_runs: 3\n"), []configengine.HubWorktree{{Name: "beam-a", Anchor: anchor}})

	const want = "the beam.yaml files of the worktree beam-a could not be read: "
	if err != nil || len(flagged) != 1 || !strings.HasPrefix(flagged[0], want) {
		t.Errorf("ReinterpretPullRequestMergeIn() flagged = %q, %v; want one line opening %q", flagged, err, want)
	}
}

// TestFlagTriageBatchCap pins that a file setting a short beam.triage_batch_min is flagged with the command raising it.
// No file is rewritten.
func TestFlagTriageBatchCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const meaning = "which now caps a note's total wait"
	tests := []struct {
		name     string
		existing string
		// worktreeFile and localFile are the own files of a worktree called beam-a, written when set.
		worktreeFile, localFile string
		// wantFlagged holds one substring list per flagged line, in order.
		// {worktree} and {local} stand for the paths of the worktree's own file and local file.
		wantFlagged [][]string
	}{
		{
			name:        "a value the hub file sets is flagged",
			existing:    "triage_batch_min: 15\n",
			wantFlagged: [][]string{{"sets beam.triage_batch_min: 15", meaning, "`lym config beam --set triage_batch_min=240` from the prime"}},
		},
		{name: "files that set none are not flagged", existing: "max_runs: 3\n", worktreeFile: "max_runs: 1\n"},
		{name: "values at the template's default or above are not flagged", existing: "triage_batch_min: 240\n", worktreeFile: "triage_batch_min: 600\n"},
		{
			name:         "a value in a worktree's own file is flagged with no hub file",
			worktreeFile: "triage_batch_min: 20\n",
			wantFlagged:  [][]string{{"{worktree} sets beam.triage_batch_min: 20", meaning, "`lym config beam --set triage_batch_min=240` in the worktree beam-a"}},
		},
		{
			name:        "a value in a worktree's local file is flagged with the local layer's command",
			localFile:   "triage_batch_min: 30\n",
			wantFlagged: [][]string{{"{local} sets beam.triage_batch_min: 30", "`lym config beam --layer local --set triage_batch_min=240`"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			writeBeamLayer(t, anchor, tt.worktreeFile)
			if tt.localFile != "" {
				writeBeamLocalLayer(t, anchor, tt.localFile)
			}
			worktrees := []configengine.HubWorktree{{Name: "beam-a", Anchor: anchor}}

			got, rewrote, flagged, err := FlagTriageBatchCap([]byte(tt.existing), worktrees)
			if err != nil || string(got) != tt.existing || len(rewrote) != 0 {
				t.Errorf("FlagTriageBatchCap() = %q, rewrote %q, %v; want the hub file back unchanged with nothing rewritten", got, rewrote, err)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("FlagTriageBatchCap() flagged = %q; want %d lines", flagged, len(tt.wantFlagged))
			}
			replacer := strings.NewReplacer("{worktree}", configengine.ConfigFile(anchor, "beam"), "{local}", configengine.LocalFile(anchor, "beam"))
			for i, wants := range tt.wantFlagged {
				for _, want := range wants {
					if want = replacer.Replace(want); !strings.Contains(flagged[i], want) {
						t.Errorf("flagged[%d] = %q; want it to contain %q", i, flagged[i], want)
					}
				}
			}
		})
	}
}

// TestFlagTriageBatchCapEntries pins which board entries holding a short beam.triage_batch_min are flagged:
// an open note and a plain project, whose values a note's triage reads.
// The command of each line keeps the entry's other run settings.
func TestFlagTriageBatchCapEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const board = `{"version":1,"entries":[` +
		`{"id":1,"slug":"short-note","title":"N","kind":"note","labels":["bug"],"run_settings":{"beam":{"triage_batch_min":30},"drift":{"scope":"full"}}},` +
		`{"id":2,"slug":"short-project","title":"P","kind":"project","run_settings":{"beam":{"triage_batch_min":20}}},` +
		`{"id":3,"slug":"long-note","title":"L","kind":"note","labels":["bug"],"run_settings":{"beam":{"triage_batch_min":240}}},` +
		`{"id":4,"slug":"done-note","title":"D","kind":"note","labels":["bug"],"status":"done","run_settings":{"beam":{"triage_batch_min":30}}},` +
		`{"id":5,"slug":"a-beam","title":"B","kind":"project","beam":true,"run_settings":{"beam":{"triage_batch_min":30}}},` +
		`{"id":6,"slug":"a-task","title":"T","kind":"task","labels":["bug"],"run_settings":{"beam":{"triage_batch_min":30}}}]}`
	tests := []struct {
		name  string
		board string
		// wantFlagged holds one substring list per flagged line, in order.
		wantFlagged [][]string
	}{
		{
			name:  "an open note and a plain project are flagged",
			board: board,
			wantFlagged: [][]string{
				{"the board entry short-note sets beam.triage_batch_min: 30", "which now caps a note's total wait",
					"`lym board upsert '{\"run_settings\":{\"beam\":{\"triage_batch_min\":240},\"drift\":{\"scope\":\"full\"}},\"slug\":\"short-note\"}'`"},
				{"the board entry short-project sets beam.triage_batch_min: 20"},
			},
		},
		{name: "a board that does not read is flagged", board: `{not json`, wantFlagged: [][]string{{"the board's entries could not be read"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardDir, _ := carryHub(t, nil, tt.board)

			flagged := FlagTriageBatchCapEntries(boardDir)

			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("FlagTriageBatchCapEntries() = %q; want %d lines", flagged, len(tt.wantFlagged))
			}
			for i, wants := range tt.wantFlagged {
				for _, want := range wants {
					if !strings.Contains(flagged[i], want) {
						t.Errorf("flagged[%d] = %q; want it to contain %q", i, flagged[i], want)
					}
				}
			}
		})
	}
}

// TestFlagTriageFilerWait pins that every place setting an immediate beam.triage_cadence is flagged:
// the hub file, a worktree's own files, an open note's run_settings and a run profile's block.
// A place setting batch is not, and nothing is rewritten.
func TestFlagTriageFilerWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	anchor := t.TempDir()
	writeBeamLayer(t, anchor, "triage_cadence: batch\n")
	writeBeamLocalLayer(t, anchor, "triage_cadence: immediate\n")
	worktrees := []configengine.HubWorktree{{Name: "beam-a", Anchor: anchor}}
	boardDir, _ := carryHub(t, nil, `{"version":1,"entries":[`+
		`{"id":1,"slug":"at-once","title":"N","kind":"note","labels":["bug"],"run_settings":{"beam":{"triage_cadence":"immediate"}}},`+
		`{"id":2,"slug":"batched","title":"B","kind":"note","labels":["bug"],"run_settings":{"beam":{"triage_cadence":"batch"}}}]}`)

	_, rewrote, files, err := FlagTriageFilerWait([]byte("triage_cadence: immediate\n"), worktrees)
	if err != nil || len(rewrote) != 0 {
		t.Fatalf("FlagTriageFilerWait() rewrote %q, %v; want nothing rewritten", rewrote, err)
	}
	_, _, profiles, err := FlagProfileTriageFilerWait([]byte("fast:\n  darn:\n    beam: {triage_cadence: immediate}\n  tapestry:\n    beam: {triage_cadence: batch}\n"), nil)
	if err != nil {
		t.Fatalf("FlagProfileTriageFilerWait() = %v; want nil", err)
	}

	flagged := slices.Concat(files, FlagTriageFilerWaitEntries(boardDir), profiles)
	wants := [][]string{
		{"sets beam.triage_cadence: immediate", "`lym config beam --set triage_batch_min=30` from the prime"},
		{configengine.LocalFile(anchor, "beam"), "`lym config beam --layer local --set triage_batch_min=30` in the worktree beam-a"},
		{"the board entry at-once", "`lym board upsert '{\"run_settings\":{\"beam\":{\"triage_batch_min\":30,\"triage_cadence\":\"immediate\"}},\"slug\":\"at-once\"}'`"},
		{"fast.darn sets beam.triage_cadence: immediate", "`lym config profiles --set fast.darn.beam.triage_batch_min=30`"},
	}
	if len(flagged) != len(wants) {
		t.Fatalf("flagged = %q; want %d lines", flagged, len(wants))
	}
	for i, line := range wants {
		for _, want := range line {
			if !strings.Contains(flagged[i], want) {
				t.Errorf("flagged[%d] = %q; want it to contain %q", i, flagged[i], want)
			}
		}
	}
}

// TestFlagProfileTriageBatchCap pins that a run profile's block holding a short beam.triage_batch_min is flagged.
// The line names the command raising it, and the file is not rewritten.
// The defaults entry, which maps a recipe to a profile name, is read without error.
func TestFlagProfileTriageBatchCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const existing = "fast:\n  darn:\n    beam: {triage_batch_min: 30}\n  tapestry:\n    beam: {triage_batch_min: 240}\ndefaults:\n  darn: fast\n"

	got, rewrote, flagged, err := FlagProfileTriageBatchCap([]byte(existing), nil)

	if err != nil || string(got) != existing || len(rewrote) != 0 {
		t.Errorf("FlagProfileTriageBatchCap() = %q, rewrote %q, %v; want the file back unchanged with nothing rewritten", got, rewrote, err)
	}
	wants := []string{"fast.darn sets beam.triage_batch_min: 30", "`lym config profiles --set fast.darn.beam.triage_batch_min=240`"}
	if len(flagged) != 1 || !containsLineWith(flagged, wants...) {
		t.Errorf("FlagProfileTriageBatchCap() flagged = %q; want one line containing every one of %q", flagged, wants)
	}
}

func TestReinterpretPullRequestModes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const onMeaning = "which keeps what on meant, except that the review now ends only on the operator's word " +
		"whatever beam.autonomy says, since no parent review ends it"
	tests := []struct {
		name     string
		existing string
		// worktreeFile and localFile are the own files of a worktree called beam-a, written when set.
		worktreeFile, localFile string
		// wantValues are the top-level scalars the output must decode to.
		wantValues map[string]any
		// wantRewrote holds the rewrote lines, in order.
		wantRewrote []string
		// wantFlagged holds the flagged lines, in order.
		// {worktree} and {local} stand for the paths of the worktree's own file and local file.
		wantFlagged []string
		// wantKept are texts the output must still hold, such as comments.
		wantKept []string
	}{
		{
			name:        "an on pull_request in the hub file becomes review",
			existing:    "pull_request: on\n",
			wantValues:  map[string]any{"pull_request": "review"},
			wantRewrote: []string{"beam.pull_request: on is retired; it now reads review, " + onMeaning},
		},
		{
			name:        "a merge pull_request in the hub file becomes trail",
			existing:    "pull_request: merge\n",
			wantValues:  map[string]any{"pull_request": "trail"},
			wantRewrote: []string{"beam.pull_request: merge is retired; it now reads trail, which keeps what it meant"},
		},
		{
			name:        "comments and other keys survive the rewrite",
			existing:    "# the beam's settings\nmax_runs: 3  # at most three\npull_request: merge  # how a task lands\nland_notice: \"on\"\n",
			wantValues:  map[string]any{"max_runs": 3, "pull_request": "trail", "land_notice": "on"},
			wantRewrote: []string{"beam.pull_request: merge is retired; it now reads trail, which keeps what it meant"},
			wantKept:    []string{"# the beam's settings", "# at most three", "# how a task lands"},
		},
		{
			name:       "a hub file with only current values comes back unchanged",
			existing:   "# keep this\nmax_runs:   3\npull_request: trail\nland_notice: on\n",
			wantValues: map[string]any{"max_runs": 3, "pull_request": "trail", "land_notice": "on"},
		},
		{
			name:       "a land_notice of on is not a renamed pull_request value",
			existing:   "land_notice: \"on\"\n",
			wantValues: map[string]any{"land_notice": "on"},
		},
		{
			name:       "an empty hub file comes back unchanged",
			existing:   "",
			wantValues: map[string]any{},
		},
		{
			name:         "a merge in a worktree's own file is flagged as rewritten by that worktree's walk",
			existing:     "max_runs: 3\n",
			worktreeFile: "pull_request: merge\n",
			wantValues:   map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{worktree} sets beam.pull_request: merge, which is retired; " +
					"the reconcile walk of the worktree beam-a rewrites it to trail and commits the file",
			},
		},
		{
			name:         "an on in a worktree's own file is flagged as rewritten to review by that worktree's walk",
			existing:     "max_runs: 3\n",
			worktreeFile: "pull_request: \"on\"\n",
			wantValues:   map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{worktree} sets beam.pull_request: on, which is retired; " +
					"the reconcile walk of the worktree beam-a rewrites it to review and commits the file",
			},
		},
		{
			name:       "a merge in a worktree's local file is flagged with that file",
			existing:   "max_runs: 3\n",
			localFile:  "pull_request: merge\n",
			wantValues: map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{local} sets beam.pull_request: merge, which is retired, so beam.yaml stops loading there; " +
					"way forward: run `lym config beam --layer local --set pull_request=trail` in the worktree beam-a, which keeps what it meant",
			},
		},
		{
			name:         "current values in a worktree's files raise no flag",
			existing:     "max_runs: 3\n",
			worktreeFile: "pull_request: trail\n",
			localFile:    "land_notice: \"on\"\n",
			wantValues:   map[string]any{"max_runs": 3},
		},
		{
			name:         "the hub file is rewritten and a worktree's file is flagged in the same pass",
			existing:     "pull_request: on\n",
			worktreeFile: "pull_request: merge\n",
			wantValues:   map[string]any{"pull_request": "review"},
			wantRewrote:  []string{"beam.pull_request: on is retired; it now reads review, " + onMeaning},
			wantFlagged: []string{
				"{worktree} sets beam.pull_request: merge, which is retired; " +
					"the reconcile walk of the worktree beam-a rewrites it to trail and commits the file",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var worktrees []configengine.HubWorktree
			worktreePath, localPath := "", ""
			if tt.worktreeFile != "" || tt.localFile != "" {
				anchor := t.TempDir()
				worktrees = []configengine.HubWorktree{{Name: "beam-a", Anchor: anchor}}
				worktreePath = configengine.ConfigFile(anchor, "beam")
				localPath = configengine.LocalFile(anchor, "beam")
				writeBeamLayer(t, anchor, tt.worktreeFile)
				if tt.localFile != "" {
					writeBeamLocalLayer(t, anchor, tt.localFile)
				}
			}

			got, rewrote, flagged, err := ReinterpretPullRequestModes([]byte(tt.existing), worktrees)
			if err != nil {
				t.Fatalf("ReinterpretPullRequestModes() error = %v; want nil", err)
			}
			if !slices.Equal(rewrote, tt.wantRewrote) {
				t.Errorf("ReinterpretPullRequestModes() rewrote = %q; want %q", rewrote, tt.wantRewrote)
			}
			if len(tt.wantRewrote) == 0 && string(got) != tt.existing {
				t.Errorf("ReinterpretPullRequestModes() = %q; want the input back byte for byte %q", got, tt.existing)
			}
			wantFlagged := make([]string, len(tt.wantFlagged))
			for i, line := range tt.wantFlagged {
				wantFlagged[i] = strings.NewReplacer("{worktree}", worktreePath, "{local}", localPath).Replace(line)
			}
			if !slices.Equal(flagged, wantFlagged) {
				t.Errorf("ReinterpretPullRequestModes() flagged = %q; want %q", flagged, wantFlagged)
			}

			var decoded map[string]any
			if err := yaml.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("output %q does not parse: %v", got, err)
			}
			if len(decoded) != len(tt.wantValues) {
				t.Errorf("output decodes to %v; want %v", decoded, tt.wantValues)
			}
			for key, want := range tt.wantValues {
				if decoded[key] != want {
					t.Errorf("output %s = %v; want %v\n%s", key, decoded[key], want, got)
				}
			}
			for _, kept := range tt.wantKept {
				if !strings.Contains(string(got), kept) {
					t.Errorf("output = %q; want it to keep %q", got, kept)
				}
			}
		})
	}
}

func TestReinterpretAutonomyFull(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// levels runs ReinterpretAutonomyLevels, which renames the booleans, in place of ReinterpretAutonomyFull.
		levels   bool
		existing string
		// worktreeFile and localFile are the own files of a worktree called beam-a, written when set.
		worktreeFile, localFile string
		// wantValues are the top-level scalars the output must decode to.
		wantValues map[string]any
		// wantRewrote holds the rewrote lines, in order.
		wantRewrote []string
		// wantFlagged holds the flagged lines, in order.
		// {worktree} and {local} stand for the paths of the worktree's own file and local file.
		wantFlagged []string
		// wantKept are texts the output must still hold, such as comments.
		wantKept []string
	}{
		{
			name:        "a boolean true in the hub file becomes halts and comments stay",
			levels:      true,
			existing:    "# the beam's settings\nautonomy: true  # operator settles\nmax_runs: 3\n",
			wantValues:  map[string]any{"autonomy": "halts", "max_runs": 3},
			wantRewrote: []string{"beam.autonomy: true is retired; it now reads halts, which keeps what it meant"},
			wantKept:    []string{"# the beam's settings", "# operator settles"},
		},
		{
			name:       "a boolean false in the hub file becomes halts with the widening meaning",
			levels:     true,
			existing:   "autonomy: false\n",
			wantValues: map[string]any{"autonomy": "halts"},
			wantRewrote: []string{"beam.autonomy: false is retired; it now reads halts, which hands the orch the start queue's moves, " +
				"the per-worktree and run_settings keys and the capacity keys the operator took at off; the orch still reports each queue move and capacity change"},
		},
		{
			name:       "the current levels and an unattended come back unchanged under the boolean rename",
			levels:     true,
			existing:   "autonomy: unattended\nmax_runs: 3\n",
			wantValues: map[string]any{"autonomy": "unattended", "max_runs": 3},
		},
		{
			name:         "a false in a worktree's own file is flagged as rewritten by that worktree's walk",
			levels:       true,
			existing:     "max_runs: 3\n",
			worktreeFile: "autonomy: false\n",
			wantValues:   map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{worktree} sets beam.autonomy: false, which is retired; " +
					"the reconcile walk of the worktree beam-a rewrites it to halts and commits the file",
			},
		},
		{
			name:       "a true in a worktree's local file is flagged with that file",
			levels:     true,
			existing:   "max_runs: 3\n",
			localFile:  "autonomy: true\n",
			wantValues: map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{local} sets beam.autonomy: true, which is retired, so beam.yaml stops loading there; " +
					"way forward: run `lym config beam --layer local --set autonomy=halts` in the worktree beam-a, which keeps what it meant",
			},
		},
		{
			name:        "an unattended autonomy in the hub file becomes full and comments stay",
			existing:    "# the beam's settings\nautonomy: unattended  # no operator\nmax_runs: 3\n",
			wantValues:  map[string]any{"autonomy": "full", "max_runs": 3},
			wantRewrote: []string{"beam.autonomy: unattended is retired; it now reads full, which keeps what it meant"},
			wantKept:    []string{"# the beam's settings", "# no operator"},
		},
		{
			name:       "a boolean autonomy comes back unchanged",
			existing:   "autonomy: true\npull_request: \"on\"\n",
			wantValues: map[string]any{"autonomy": true, "pull_request": "on"},
		},
		{
			name:         "an unattended in a worktree's own file is flagged as rewritten by that worktree's walk",
			existing:     "max_runs: 3\n",
			worktreeFile: "autonomy: unattended\n",
			wantValues:   map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{worktree} sets beam.autonomy: unattended, which is retired; " +
					"the reconcile walk of the worktree beam-a rewrites it to full and commits the file",
			},
		},
		{
			name:       "an unattended in a worktree's local file is flagged with that file",
			existing:   "max_runs: 3\n",
			localFile:  "autonomy: unattended\n",
			wantValues: map[string]any{"max_runs": 3},
			wantFlagged: []string{
				"{local} sets beam.autonomy: unattended, which is retired, so beam.yaml stops loading there; " +
					"way forward: run `lym config beam --layer local --set autonomy=full` in the worktree beam-a, which keeps what it meant",
			},
		},
		{
			name:         "current values and a renamed pull_request in a worktree's files raise no flag",
			existing:     "max_runs: 3\n",
			worktreeFile: "autonomy: full\npull_request: merge\n",
			localFile:    "autonomy: true\n",
			wantValues:   map[string]any{"max_runs": 3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var worktrees []configengine.HubWorktree
			worktreePath, localPath := "", ""
			if tt.worktreeFile != "" || tt.localFile != "" {
				anchor := t.TempDir()
				worktrees = []configengine.HubWorktree{{Name: "beam-a", Anchor: anchor}}
				worktreePath = configengine.ConfigFile(anchor, "beam")
				localPath = configengine.LocalFile(anchor, "beam")
				writeBeamLayer(t, anchor, tt.worktreeFile)
				if tt.localFile != "" {
					writeBeamLocalLayer(t, anchor, tt.localFile)
				}
			}

			reinterpret := ReinterpretAutonomyFull
			if tt.levels {
				reinterpret = ReinterpretAutonomyLevels
			}
			got, rewrote, flagged, err := reinterpret([]byte(tt.existing), worktrees)
			if err != nil {
				t.Fatalf("reinterpret() error = %v; want nil", err)
			}
			if !slices.Equal(rewrote, tt.wantRewrote) {
				t.Errorf("reinterpret() rewrote = %q; want %q", rewrote, tt.wantRewrote)
			}
			if len(tt.wantRewrote) == 0 && string(got) != tt.existing {
				t.Errorf("reinterpret() = %q; want the input back byte for byte %q", got, tt.existing)
			}
			wantFlagged := make([]string, len(tt.wantFlagged))
			for i, line := range tt.wantFlagged {
				wantFlagged[i] = strings.NewReplacer("{worktree}", worktreePath, "{local}", localPath).Replace(line)
			}
			if !slices.Equal(flagged, wantFlagged) {
				t.Errorf("reinterpret() flagged = %q; want %q", flagged, wantFlagged)
			}

			var decoded map[string]any
			if err := yaml.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("output %q does not parse: %v", got, err)
			}
			if len(decoded) != len(tt.wantValues) {
				t.Errorf("output decodes to %v; want %v", decoded, tt.wantValues)
			}
			for key, want := range tt.wantValues {
				if decoded[key] != want {
					t.Errorf("output %s = %v; want %v\n%s", key, decoded[key], want, got)
				}
			}
			for _, kept := range tt.wantKept {
				if !strings.Contains(string(got), kept) {
					t.Errorf("output = %q; want it to keep %q", got, kept)
				}
			}
		})
	}
}

func TestReinterpretProfileRenamedValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		reinterpret func([]byte, []configengine.HubWorktree) ([]byte, []string, []string, error)
		existing    string
		want        string
		// wantRewrote holds the opening of each rewrote line, in order.
		wantRewrote []string
	}{
		{
			name:        "a renamed pull_request of a block is replaced and comments stay",
			reinterpret: ReinterpretProfilePullRequestModes,
			existing:    "# profiles\nfast:\n  tapestry:\n    beam:\n      pull_request: merge  # lands at once\n      land_notice: \"on\"\n",
			want:        "# profiles\nfast:\n  tapestry:\n    beam:\n      pull_request: \"trail\" # lands at once\n      land_notice: \"on\"\n",
			wantRewrote: []string{"fast.tapestry beam.pull_request: merge is retired; it now reads trail"},
		},
		{
			name:        "a file with only current pull_request values comes back unchanged",
			reinterpret: ReinterpretProfilePullRequestModes,
			existing:    "fast:\n  darn:\n    beam: {pull_request: review, autonomy: unattended}\n",
			want:        "fast:\n  darn:\n    beam: {pull_request: review, autonomy: unattended}\n",
		},
		{
			name:        "an unattended autonomy of a block becomes full",
			reinterpret: ReinterpretProfileAutonomyFull,
			existing:    "fast:\n  darn:\n    beam:\n      autonomy: unattended\n",
			want:        "fast:\n  darn:\n    beam:\n      autonomy: \"full\"\n",
			wantRewrote: []string{"fast.darn beam.autonomy: unattended is retired; it now reads full, which keeps what it meant"},
		},
		{
			name:        "a file with only current autonomy values comes back unchanged",
			reinterpret: ReinterpretProfileAutonomyFull,
			existing:    "fast:\n  darn:\n    beam: {autonomy: true, pull_request: merge}\n",
			want:        "fast:\n  darn:\n    beam: {autonomy: true, pull_request: merge}\n",
		},
		{
			name:        "a boolean true and false of two blocks become halts",
			reinterpret: ReinterpretProfileAutonomyLevels,
			existing:    "fast:\n  darn:\n    beam:\n      autonomy: true\n  tapestry:\n    beam:\n      autonomy: false\n",
			want:        "fast:\n  darn:\n    beam:\n      autonomy: \"halts\"\n  tapestry:\n    beam:\n      autonomy: \"halts\"\n",
			wantRewrote: []string{"fast.darn beam.autonomy: true is retired; it now reads halts", "fast.tapestry beam.autonomy: false is retired; it now reads halts"},
		},
		{
			name:        "a retired off autonomy of a block becomes halts",
			reinterpret: ReinterpretProfileAutonomyTwoLevels,
			existing:    "fast:\n  darn:\n    beam:\n      autonomy: off\n",
			want:        "fast:\n  darn:\n    beam:\n      autonomy: \"halts\"\n",
			wantRewrote: []string{"fast.darn beam.autonomy: off is retired; it now reads halts"},
		},
		{
			name:        "a file with only current levels comes back unchanged under the boolean rename",
			reinterpret: ReinterpretProfileAutonomyLevels,
			existing:    "fast:\n  darn:\n    beam: {autonomy: full, pull_request: merge}\n",
			want:        "fast:\n  darn:\n    beam: {autonomy: full, pull_request: merge}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := tt.reinterpret([]byte(tt.existing), nil)
			if err != nil || len(flagged) != 0 {
				t.Fatalf("reinterpret() flagged = %q, %v; want neither", flagged, err)
			}
			if string(got) != tt.want {
				t.Errorf("reinterpret() = %q; want %q", got, tt.want)
			}
			if !slices.EqualFunc(rewrote, tt.wantRewrote, strings.HasPrefix) {
				t.Errorf("rewrote = %q; want lines opening %q", rewrote, tt.wantRewrote)
			}
		})
	}
}

// carryHub lays out a hub under a temp dir: a prime and one worktree for each name, each anchored one level down.
// It writes boardJSON as the board's board.json, and returns the board dir and the hub's worktrees, the prime first.
func carryHub(t *testing.T, names []string, boardJSON string) (boardDir string, worktrees []configengine.HubWorktree) {
	t.Helper()
	hub := t.TempDir()
	boardDir = filepath.Join(hub, "board")
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", boardDir, err)
	}
	for _, name := range append([]string{"prime"}, names...) {
		anchor := filepath.Join(hub, name, "code")
		if err := os.MkdirAll(filepath.Join(anchor, "_lym"), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", anchor, err)
		}
		worktrees = append(worktrees, configengine.HubWorktree{Name: name, Anchor: anchor, Main: name == "prime"})
	}
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(boardJSON), 0o644); err != nil {
		t.Fatalf("WriteFile(board.json) = %v; want nil", err)
	}
	return boardDir, worktrees
}

// anchorOf returns the anchor of the worktree called name among worktrees.
func anchorOf(t *testing.T, worktrees []configengine.HubWorktree, name string) string {
	t.Helper()
	for _, worktree := range worktrees {
		if worktree.Name == name {
			return worktree.Anchor
		}
	}
	t.Fatalf("no worktree called %q among %v", name, worktrees)
	return ""
}

// TestCarryBeamTaskSettings pins what the carry writes into the local layer of each worktree named after an entry.
// It never writes over a key that worktree already sets.
// A board save made before the carry drops a task's retired keys.
// The folded run settings and a project's kept keys carry the same.
func TestCarryBeamTaskSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const board = `{"version":1,"entries":[` +
		`{"id":0,"slug":"task-merge-parent","title":"M","kind":"task","pull_request":"merge-in","notify_on_land":true},` +
		`{"id":1,"slug":"task-already-set","title":"S","kind":"task","pull_request":"merge"},` +
		`{"id":2,"slug":"task-off","title":"O","kind":"task","pull_request":"off"},` +
		`{"id":3,"slug":"proj","title":"P","kind":"project","notify_on_land":true},` +
		`{"id":4,"slug":"gone","title":"G","kind":"task","pull_request":"merge"},` +
		`{"id":5,"slug":"task-seeded","title":"D","kind":"task","run_settings":{"beam":{"land_notice":"on"}}},` +
		`{"id":6,"slug":"task-run-off","title":"R","kind":"task","run_settings":{"beam":{"pull_request":"off"}}},` +
		`{"id":7,"slug":"task-run-merge","title":"T","kind":"task","run_settings":{"beam":{"pull_request":"merge"}}},` +
		`{"id":8,"slug":"task-legacy-on","title":"L","kind":"task","pull_request":"on"}]}`
	tests := []struct {
		name string
		// save loads and saves the board before the carry, as an unrelated board write does.
		save bool
		// wantOffFlag is whether the retired off of task-off is flagged, which only the unsaved file still holds.
		wantOffFlag bool
	}{
		{name: "the retired keys on disk carry and a retired off is flagged", wantOffFlag: true},
		{name: "the folded run settings and a project's kept keys carry after an unrelated board save", save: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardDir, worktrees := carryHub(t, []string{"task-merge-parent", "task-already-set", "task-off", "proj", "task-seeded", "task-run-off", "task-run-merge", "task-legacy-on"}, board)
			writeBeamLocalLayer(t, anchorOf(t, worktrees, "task-already-set"), "pull_request: \"review\"\n")
			if tt.save {
				store := boardengine.NewStore(boardDir)
				if err := store.Load(); err != nil {
					t.Fatalf("Load() error = %v; want nil", err)
				}
				if err := store.Save(); err != nil {
					t.Fatalf("Save() error = %v; want nil", err)
				}
			}

			carried, flagged, err := CarryBeamTaskSettings(boardDir, worktrees)
			if err != nil {
				t.Fatalf("CarryBeamTaskSettings() error = %v; want nil", err)
			}

			wantCarried := [][]string{
				{"task-merge-parent", "land_notice: on"},
				{"proj", "land_notice: on"},
				{"task-seeded", "land_notice: on"},
				{"task-run-off", "pull_request: off"},
				{"task-run-merge", "pull_request: trail"},
				{"task-legacy-on", "pull_request: review"},
			}
			if len(carried) != len(wantCarried) {
				t.Errorf("carried = %q, flagged = %q; want %d carried lines", carried, flagged, len(wantCarried))
			}
			for _, wants := range wantCarried {
				if !containsLineWith(carried, wants...) {
					t.Errorf("carried = %q; want a line containing every one of %q", carried, wants)
				}
			}
			wantOff := []string{"task-off", "beam.pull_request off", "lym config beam --set pull_request=off"}
			if got := containsLineWith(flagged, wantOff...); got != tt.wantOffFlag {
				t.Errorf("flagged = %q; want a line containing every one of %q: %v", flagged, wantOff, tt.wantOffFlag)
			}

			wantValues := []struct {
				name, worktree, key, want string
				set                       bool
			}{
				{"a merge-in carries nothing, since no layer takes it", "task-merge-parent", PullRequestKey, "", false},
				{"the notice carried to the same task", "task-merge-parent", LandNoticeKey, "on", true},
				{"the notice carried to the project's worktree", "proj", LandNoticeKey, "on", true},
				{"the notice of the seeded task's run settings carried", "task-seeded", LandNoticeKey, "on", true},
				{"an off in the run settings is a current value and carries", "task-run-off", PullRequestKey, "off", true},
				{"a renamed merge in the run settings carries as trail", "task-run-merge", PullRequestKey, "trail", true},
				{"a renamed on in the retired entry key carries as review", "task-legacy-on", PullRequestKey, "review", true},
				{"a key the worktree already sets is kept", "task-already-set", PullRequestKey, "review", true},
				{"an off carries nothing", "task-off", PullRequestKey, "", false},
			}
			for _, want := range wantValues {
				value, _, set, err := ownTaskSetting(configengine.Dirs{Anchor: anchorOf(t, worktrees, want.worktree)}, want.key)
				if err != nil || set != want.set || (set && value != want.want) {
					t.Errorf("%s: own %s = %v, set %v, %v; want %q, set %v", want.name, want.key, value, set, err, want.want, want.set)
				}
			}
		})
	}
}

// TestCarryBeamTaskSettings_UnreadableBoard pins that a board that cannot be read is an error, so the caller tries again.
func TestCarryBeamTaskSettings_UnreadableBoard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boardDir, worktrees := carryHub(t, []string{"task-a"}, `{not json`)

	carried, _, err := CarryBeamTaskSettings(boardDir, worktrees)

	if err == nil {
		t.Errorf("CarryBeamTaskSettings() error = nil, carried = %q; want an error naming the board", carried)
	}
}

// TestCarryAutonomyFull pins which unattended values the carry rewrites in place and which it only flags.
// It then pins that the levels carry rewrites the boolean true and the retired off a local file still holds.
// That carry flags nothing.
func TestCarryAutonomyFull(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	_, worktrees := carryHub(t, []string{"local-holder", "file-holder", "current", "off-holder"}, `{}`)
	prime := anchorOf(t, worktrees, "prime")
	localHolder := anchorOf(t, worktrees, "local-holder")
	fileHolder := anchorOf(t, worktrees, "file-holder")
	current := anchorOf(t, worktrees, "current")
	offHolder := anchorOf(t, worktrees, "off-holder")
	writeBeamLocalLayer(t, prime, "autonomy: unattended\n")
	writeBeamLocalLayer(t, localHolder, "autonomy: unattended\n")
	writeBeamLayer(t, fileHolder, "autonomy: unattended\n")
	writeBeamLocalLayer(t, current, "autonomy: true\n")
	writeBeamLocalLayer(t, offHolder, "autonomy: off\n")

	carried, flagged := CarryAutonomyFull(worktrees)

	wantCarried := []string{configengine.LocalFile(localHolder, "beam") + " beam.autonomy: unattended is retired; it now reads full, which keeps what it meant"}
	if !slices.Equal(carried, wantCarried) {
		t.Errorf("CarryAutonomyFull() carried = %q; want %q", carried, wantCarried)
	}
	wantFlagged := []string{
		configengine.LocalFile(prime, "beam") + " sets beam.autonomy: unattended, which is retired, so beam.yaml stops loading there; " +
			"way forward: run `lym config beam --layer local --set autonomy=full` in the prime, which keeps what it meant",
		configengine.ConfigFile(fileHolder, "beam") + " sets beam.autonomy: unattended, which is retired; " +
			"the reconcile walk of the worktree file-holder rewrites it to full and commits the file",
	}
	if !slices.Equal(flagged, wantFlagged) {
		t.Errorf("CarryAutonomyFull() flagged = %q; want %q", flagged, wantFlagged)
	}
	for _, want := range []struct {
		anchor string
		value  any
	}{{prime, "unattended"}, {localHolder, "full"}, {fileHolder, "unattended"}, {current, true}, {offHolder, "off"}} {
		value, _, _, err := ownTaskSetting(configengine.Dirs{Anchor: want.anchor}, AutonomyKey)
		if err != nil || value != want.value {
			t.Errorf("own autonomy of %s = %v, %v; want %v", want.anchor, value, err, want.value)
		}
	}

	carriedLevels, flaggedLevels := CarryAutonomyLevels(worktrees)

	wantCarriedLevels := []string{
		configengine.LocalFile(current, "beam") + " beam.autonomy: true is retired; it now reads halts, which keeps what it meant",
		configengine.LocalFile(offHolder, "beam") + " beam.autonomy: off is retired; it now reads halts, which hands the orch the start queue's moves",
	}
	if !slices.EqualFunc(carriedLevels, wantCarriedLevels, strings.HasPrefix) {
		t.Errorf("CarryAutonomyLevels() carried = %q; want lines opening %q", carriedLevels, wantCarriedLevels)
	}
	if len(flaggedLevels) != 0 {
		t.Errorf("CarryAutonomyLevels() flagged = %q; want none", flaggedLevels)
	}
	for _, anchor := range []string{current, offHolder} {
		if value, _, _, err := ownTaskSetting(configengine.Dirs{Anchor: anchor}, AutonomyKey); err != nil || value != "halts" {
			t.Errorf("own autonomy of %s = %v, %v; want halts", anchor, value, err)
		}
	}
}

func TestRenameWorktreeValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// worktree is the worktree file's document; empty writes no file.
		worktree string
		// letters is the hub's account letter list; nil sets none.
		letters     AccountLetterList
		holdNumbers bool
		// want is the worktree file's values after the rename.
		want map[string]any
		// wantRenamed are the key, old value, new value and opening of the meaning clause of each line, in order.
		wantRenamed [][4]string
		// wantFolded are the lines of the autonomy_cells entries the fold moves or drops, after the renamed lines.
		// Each is what follows beam.autonomy_cells. in its line.
		wantFolded []string
		wantHeld   bool
	}{
		{
			name:     "a legacy account number becomes its letter and default becomes auto",
			worktree: "account: 3\ntask_account: default\n",
			want:     map[string]any{AccountKey: "C", TaskAccountKey: "auto"},
			wantRenamed: [][4]string{
				{AccountKey, "3", "C", "which keeps what it meant"},
				{TaskAccountKey, "default", "auto", "which keeps what it meant"},
			},
		},
		{
			name:        "a legacy account number written as text is renamed under a list holding its letter",
			worktree:    "account: \"26\"\n",
			letters:     AccountLetterList{"A", "Z"},
			want:        map[string]any{AccountKey: "Z"},
			wantRenamed: [][4]string{{AccountKey, "26", "Z", "which keeps what it meant"}},
		},
		{
			name:        "a legacy account number whose letter the list lacks is held while default is renamed",
			worktree:    "account: 3\ntask_account: default\n",
			letters:     AccountLetterList{"A"},
			want:        map[string]any{AccountKey: 3, TaskAccountKey: "auto"},
			wantRenamed: [][4]string{{TaskAccountKey, "default", "auto", "which keeps what it meant"}},
			wantHeld:    true,
		},
		{
			name:        "a caller holding numbers keeps one its list holds while default is renamed",
			worktree:    "account: 3\ntask_account: default\n",
			letters:     AccountLetterList{"C"},
			holdNumbers: true,
			want:        map[string]any{AccountKey: 3, TaskAccountKey: "auto"},
			wantRenamed: [][4]string{{TaskAccountKey, "default", "auto", "which keeps what it meant"}},
			wantHeld:    true,
		},
		{
			name:     "an account number above 26 and a letter are left as they are",
			worktree: "account: 27\ntask_account: B\n",
			want:     map[string]any{AccountKey: 27, TaskAccountKey: "B"},
		},
		{
			name:     "each renamed value is rewritten and every other key kept",
			worktree: "autonomy: unattended\npull_request: \"on\"\nmax_runs: 3\n",
			want:     map[string]any{AutonomyKey: "full", PullRequestKey: PullRequestReview, MaxRunsKey: 3},
			wantRenamed: [][4]string{
				{PullRequestKey, "on", PullRequestReview, "which keeps what on meant"},
				{AutonomyKey, "unattended", "full", "which keeps what it meant"},
			},
		},
		{
			name:        "a renamed merge becomes trail",
			worktree:    "pull_request: merge\n",
			want:        map[string]any{PullRequestKey: PullRequestTrail},
			wantRenamed: [][4]string{{PullRequestKey, "merge", PullRequestTrail, "which keeps what it meant"}},
		},
		{
			name:        "a boolean true becomes halts",
			worktree:    "autonomy: true\n",
			want:        map[string]any{AutonomyKey: "halts"},
			wantRenamed: [][4]string{{AutonomyKey, "true", "halts", "which keeps what it meant"}},
		},
		{
			name:        "a boolean false becomes halts with the widening meaning",
			worktree:    "autonomy: false\nmax_runs: 3\n",
			want:        map[string]any{AutonomyKey: "halts", MaxRunsKey: 3},
			wantRenamed: [][4]string{{AutonomyKey, "false", "halts", "which hands the orch the start queue's moves"}},
		},
		{
			name:        "a retired off becomes halts with the widening meaning",
			worktree:    "autonomy: off\n",
			want:        map[string]any{AutonomyKey: "halts"},
			wantRenamed: [][4]string{{AutonomyKey, "off", "halts", "which hands the orch the start queue's moves"}},
		},
		{
			name:       "a task-from-note cell at full folds into note-to-task",
			worktree:   "autonomy_cells:\n  task-from-note@full: operator\n",
			want:       map[string]any{"autonomy_cells": map[string]any{"note-to-task@full": "operator"}},
			wantFolded: []string{"task-from-note@full: operator moves to note-to-task@full"},
		},
		{
			name:     "a file with no renamed value is left as it is",
			worktree: "autonomy: full\npull_request: maybe\n",
			want:     map[string]any{AutonomyKey: "full", PullRequestKey: "maybe"},
		},
		{
			name: "an absent file stays absent",
			want: map[string]any{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, "max_runs: 5\n")
			if tt.worktree != "" {
				writeBeamLayer(t, anchor, tt.worktree)
			}

			lines, held, err := RenameWorktreeValues(board, anchor, tt.letters, tt.holdNumbers)
			if err != nil {
				t.Fatalf("RenameWorktreeValues() error = %v; want nil", err)
			}
			if held != tt.wantHeld {
				t.Errorf("RenameWorktreeValues() held = %v; want %v", held, tt.wantHeld)
			}

			path := configengine.ConfigFile(anchor, "beam")
			var want []string
			for _, renamed := range tt.wantRenamed {
				want = append(want, path+" beam."+renamed[0]+": "+renamed[1]+" is retired; it now reads "+renamed[2]+", "+renamed[3])
			}
			for _, folded := range tt.wantFolded {
				want = append(want, path+" beam.autonomy_cells."+folded)
			}
			if len(lines) != len(want) {
				t.Fatalf("RenameWorktreeValues() = %q; want %d lines opening %q", lines, len(want), want)
			}
			for i := range want {
				if !strings.HasPrefix(lines[i], want[i]) {
					t.Errorf("RenameWorktreeValues() line %d = %q; want it to open %q", i, lines[i], want[i])
				}
			}
			if got := readBeamValues(t, anchor); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("worktree beam.yaml = %v; want %v", got, tt.want)
			}
			if got := readBeamValues(t, board); !reflect.DeepEqual(got, map[string]any{MaxRunsKey: 5}) {
				t.Errorf("hub default beam.yaml = %v; want it unchanged", got)
			}
		})
	}
}

func TestRenameRunSettingsValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// autonomy is the beam.autonomy value the run settings hold, and want the value they hold after the rename.
		autonomy, want any
		// wantLine opens the one line the rename reports, empty for none.
		wantLine string
	}{
		{
			name: "a retired off becomes halts with the widening meaning", autonomy: "off", want: "halts",
			wantLine: "beam.autonomy: off is retired; it now reads halts, which hands the orch the start queue's moves",
		},
		{
			name: "a boolean true becomes halts", autonomy: true, want: "halts",
			wantLine: "beam.autonomy: true is retired; it now reads halts, which keeps what it meant",
		},
		{name: "a current level comes back as it was with no line", autonomy: "full", want: "full"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			settings := map[string]any{"beam": map[string]any{AutonomyKey: tt.autonomy, PullRequestKey: PullRequestReview}}

			got, lines := RenameRunSettingsValues(settings)

			beam, _ := got["beam"].(map[string]any)
			if beam[AutonomyKey] != tt.want || beam[PullRequestKey] != PullRequestReview {
				t.Errorf("RenameRunSettingsValues() beam settings = %v; want autonomy %v and pull_request review kept", beam, tt.want)
			}
			wantLines := []string{}
			if tt.wantLine != "" {
				wantLines = []string{tt.wantLine}
			}
			if len(lines) != len(wantLines) || (len(lines) == 1 && !strings.HasPrefix(lines[0], wantLines[0])) {
				t.Errorf("RenameRunSettingsValues() lines = %q; want %d opening %q", lines, len(wantLines), wantLines)
			}
		})
	}
}

// containsLineWith reports whether one line holds every one of wants.
func containsLineWith(lines []string, wants ...string) bool {
	for _, line := range lines {
		matches := true
		for _, want := range wants {
			matches = matches && strings.Contains(line, want)
		}
		if matches {
			return true
		}
	}
	return false
}
