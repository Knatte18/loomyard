// tasksetting_test.go pins the lookup of the per-task beam settings.
// It pins which of a task's own files, its parents' files and the template decides,
// and that a task's run_settings decide beam.plan_ahead first.
// It also pins the refusal of a bad value.

package dobbyengine

import (
	"os"
	"path/filepath"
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

// lookupAsText runs the lookup of key and returns its answer as on or off text where the key is a switch.
// beam.pull_request's review reads as on, so one set of rows runs under every key.
func lookupAsText(key string, chain TaskSettingChain) (string, error) {
	if key == LandNoticeKey || key == AutonomyKey {
		lookup := LookupLandNotice
		if key == AutonomyKey {
			lookup = func(chain TaskSettingChain) (bool, error) {
				level, err := LookupAutonomy(chain)
				return level.On(), err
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
		return LookupWindowPlacement(chain)
	}
	got, err := LookupPullRequest(chain)
	if got == PullRequestReview {
		return LandNoticeOn, err
	}
	return got, err
}

// settingDocument returns a beam document setting key to value, or "" when value is empty.
// beam.autonomy's value is written unquoted, on as true and off as false, any other value as given.
// beam.pull_request's on is written as review.
func settingDocument(key, value string) string {
	if value == "" {
		return ""
	}
	if key == PullRequestKey && value == "on" {
		value = PullRequestReview
	}
	if key == AutonomyKey {
		switch value {
		case "on":
			value = "true"
		case "off":
			value = "false"
		}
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
		// task, parent and prime are the worktree files of the chain's anchors, nearest first.
		task, parent, prime string
		// taskLocal is the task's local file.
		taskLocal string
		want      string
		// wantSource is the anchor index LookupWithSource names as the place that set the value.
		wantSource int
	}{
		{name: "the task's local file wins over its worktree file and over the parent", task: "off", taskLocal: "on", parent: "off", want: "on", wantSource: 0},
		{name: "the task's local file turns a worktree on off", task: "on", taskLocal: "off", parent: "on", want: "off", wantSource: 0},
		{name: "a task that sets nothing takes the parent's value over the prime's", parent: "off", prime: "on", want: "off", wantSource: 1},
		{name: "a lower value overrides a parent's on", task: "off", parent: "on", want: "off", wantSource: 0},
		{name: "a lower value overrides a parent's off", task: "on", parent: "off", want: "on", wantSource: 0},
		{name: "the prime's own file applies when nothing nearer sets the key", prime: "off", want: "off", wantSource: 2},
		{name: "the prime's on reaches a task when nothing nearer sets the key", prime: "on", want: "on", wantSource: 2},
	}
	for _, key := range []string{PullRequestKey, LandNoticeKey, AutonomyKey} {
		for _, tt := range tests {
			t.Run(key+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				taskDir, parentDir, primeDir := t.TempDir(), t.TempDir(), t.TempDir()
				for dir, value := range map[string]string{taskDir: tt.task, parentDir: tt.parent, primeDir: tt.prime} {
					if value != "" {
						writeBeamLayer(t, dir, settingDocument(key, value))
					}
				}
				if tt.taskLocal != "" {
					writeBeamLocalLayer(t, taskDir, settingDocument(key, tt.taskLocal))
				}

				chain := TaskSettingChain{Anchors: []string{taskDir, parentDir, primeDir}}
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

				got, err := LookupRunWatch(TaskSettingChain{Anchors: []string{taskDir, parentDir, primeDir}})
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
			taskLocal, beam, prime string
			want                   string
		}{
			{name: "the task's local file wins over its parent beam's worktree file", taskLocal: "same", beam: "next", want: "same"},
			{name: "a task that sets nothing takes its beam's value over the prime's", beam: "same", prime: "next", want: "same"},
			{name: `nothing set anywhere takes the template's ""`, want: ""},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				taskDir, beamDir, primeDir := t.TempDir(), t.TempDir(), t.TempDir()
				for dir, value := range map[string]string{beamDir: row.beam, primeDir: row.prime} {
					if value != "" {
						writeBeamLayer(t, dir, settingDocument(WindowPlacementKey, value))
					}
				}
				if row.taskLocal != "" {
					// The task's anchor gets a _lym/, since a worktree with none stacks no local layer.
					writeBeamLayer(t, taskDir, "")
					writeBeamLocalLayer(t, taskDir, settingDocument(WindowPlacementKey, row.taskLocal))
				}

				got, err := LookupWindowPlacement(TaskSettingChain{Anchors: []string{taskDir, beamDir, primeDir}})
				if err != nil || got != row.want {
					t.Errorf("LookupWindowPlacement() = %q, %v; want %q", got, err, row.want)
				}
			})
		}
	})

	t.Run("plan_ahead reads the task's run_settings first, else the nearest value that sets it, else the template's on", func(t *testing.T) {
		t.Parallel()
		runSettings := func(value any) map[string]any {
			return map[string]any{beamsetting.Module: map[string]any{PlanAheadKey: value}}
		}
		rows := []struct {
			name        string
			runSettings map[string]any
			// parent is the document of the parent worktree's file, written when set.
			parent string
			want   bool
			// wantRefusal names substrings of the lookup's refusal in place of an answer.
			wantRefusal []string
		}{
			{name: "nothing set anywhere takes the template's on", want: true},
			{name: "a parent worktree's false turns it off", parent: "plan_ahead: false\n", want: false},
			{name: "the task's run_settings false turns it off", runSettings: runSettings(false), want: false},
			{name: "the task's run_settings true wins over a parent's false", runSettings: runSettings(true), parent: "plan_ahead: false\n", want: true},
			{name: "run_settings naming another beam key leave the chain to decide", runSettings: map[string]any{beamsetting.Module: map[string]any{RunWatchKey: RunWatchOff}}, parent: "plan_ahead: false\n", want: false},
			{name: "a run_settings value that is no boolean is refused naming the run_settings", runSettings: runSettings("yes"), wantRefusal: []string{"the task's run_settings", `"beam.plan_ahead"`, "yes", "must be true or false"}},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				parentDir := t.TempDir()
				if row.parent != "" {
					writeBeamLayer(t, parentDir, row.parent)
				}

				got, err := LookupPlanAhead(TaskSettingChain{Anchors: []string{parentDir}}, row.runSettings)
				if row.wantRefusal != nil {
					if err == nil {
						t.Fatalf("LookupPlanAhead() = %v, nil; want a refusal", got)
					}
					for _, want := range row.wantRefusal {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("LookupPlanAhead() error = %q; want it to contain %q", err.Error(), want)
						}
					}
					return
				}
				if err != nil || got != row.want {
					t.Errorf("LookupPlanAhead() = %v, %v; want %v", got, err, row.want)
				}
			})
		}
	})

	t.Run("pull_request merge-in and trail pass through as set", func(t *testing.T) {
		t.Parallel()
		for _, value := range []string{PullRequestMergeIn, PullRequestTrail} {
			anchor := t.TempDir()
			writeBeamLayer(t, anchor, settingDocument(PullRequestKey, value))
			got, err := LookupPullRequest(TaskSettingChain{Anchors: []string{anchor}})
			if err != nil || got != value {
				t.Errorf("LookupPullRequest with %q set = %q, %v; want %q", value, got, err, value)
			}
		}
	})

	t.Run("nothing set anywhere takes the template's values", func(t *testing.T) {
		t.Parallel()
		chain := TaskSettingChain{Anchors: []string{t.TempDir(), t.TempDir()}}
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

func TestLookupAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// task is the task LookupAccount is told; names are the worktree names of the chain's anchors, nearest first.
		task  string
		names []string
		// docs and locals are the worktree and local file documents of the anchors in the same order, written when set.
		docs, locals []string
		want         string
		// wantPlaceAnchor is the index of the anchor whose file set the value, or TemplateSource.
		wantPlaceAnchor int
		// wantPlaceLocal says the local file of that anchor set it, not its worktree file.
		wantPlaceLocal bool
	}{
		{
			name: "a task's own worktree and local files never set it, so the nearest beam above decides",
			task: "task", names: []string{"task", "beam", ""},
			docs: []string{"account: 5\n", "account: 2\n", "account: 4\n"}, locals: []string{"account: 6\n"},
			want: "2", wantPlaceAnchor: 1,
		},
		{
			name: "a beam that sets nothing leaves the prime's value to the task",
			task: "task", names: []string{"task", "beam", ""},
			docs: []string{"account: 5\n", "", "account: auto\n"},
			want: "auto", wantPlaceAnchor: 2,
		},
		{
			name: "a task with nothing set above it takes the template's default",
			task: "task", names: []string{"task", "beam", ""},
			docs: []string{"account: 5\n"},
			want: "default", wantPlaceAnchor: TemplateSource,
		},
		{
			name: "a beam's own local file wins over its worktree file",
			task: "", names: []string{"beam", ""},
			docs: []string{"account: 2\n", "account: 4\n"}, locals: []string{"account: \"3\"\n"},
			want: "3", wantPlaceAnchor: 0, wantPlaceLocal: true,
		},
		{
			name: "the prime reads its own worktree file, an integer answered as text",
			task: "", names: []string{""},
			docs: []string{"account: 3\n"},
			want: "3", wantPlaceAnchor: 0,
		},
		{
			name: "a beam that sets nothing takes the prime's value",
			task: "", names: []string{"beam", ""},
			docs: []string{"", "account: auto\n"},
			want: "auto", wantPlaceAnchor: 1,
		},
		{
			name: "a prime that sets nothing takes the template's default",
			task: "", names: []string{""},
			want: "default", wantPlaceAnchor: TemplateSource,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			chain := TaskSettingChain{Names: tt.names}
			for index := range tt.names {
				anchor := t.TempDir()
				chain.Anchors = append(chain.Anchors, anchor)
				document := ""
				if index < len(tt.docs) {
					document = tt.docs[index]
				}
				writeBeamLayer(t, anchor, document)
				if index < len(tt.locals) && tt.locals[index] != "" {
					writeBeamLocalLayer(t, anchor, tt.locals[index])
				}
			}
			wantPlace := "beam.yaml's template"
			if tt.wantPlaceAnchor != TemplateSource {
				anchor := chain.Anchors[tt.wantPlaceAnchor]
				wantPlace = configengine.ConfigFile(anchor, "beam")
				if tt.wantPlaceLocal {
					wantPlace = configengine.LocalFile(anchor, "beam")
				}
			}

			got, place, err := LookupAccount(chain, tt.task)
			if err != nil || got != tt.want || place != wantPlace {
				t.Errorf("LookupAccount(%q) = %q, %q, %v; want %q, %q, nil", tt.task, got, place, err, tt.want, wantPlace)
			}
		})
	}
}

func TestLookupTaskSettings_ExpandsAnEnvMarkerAsLoadConfigDoes(t *testing.T) {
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

			got, err := LookupPullRequest(TaskSettingChain{Anchors: []string{anchor}})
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
		{name: "autonomy on in a local file", key: AutonomyKey, value: "on", local: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			// Quoted, so autonomy's on is written as the text "on" the key refuses, not as the boolean settingDocument maps it to.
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

			_, err := lookupAsText(tt.key, TaskSettingChain{Anchors: []string{anchor}})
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
