// seamchild_test.go covers NewSeedChild's verdict table.
// It keeps the two-source split visible: the recipe from the Board's own type, the driver from prime's own seed.
// It keeps the failed-commit and failed-push arms distinct;
// collapsing either pairing is the likeliest regression.

package battenshed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seedChildCalls records what each closure of a SeedChildDeps received.
// A test asserts the two-source split (recipe from the Board, driver from ChildDriver) against it.
// A single combined value would hide the split.
type seedChildCalls struct {
	driverRecipe string
	writeRecipe  string
	writeDriver  string
	writeCalled  bool
	commitCalled bool
	pushCalled   bool
	// events records the run-settings closures and WriteSeed in call order.
	events []string
}

// withNoRunSettings fills the run-settings closures of deps with no-ops that report no settings.
func withNoRunSettings(deps SeedChildDeps) SeedChildDeps {
	deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{}, nil }
	deps.PrepareRunSettings = func(RunSettings) (map[string][]byte, error) { return nil, nil }
	deps.LayLocalOverride = func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
		return nil, nil, false, nil
	}
	deps.WriteLocalOverride = func(context.Context, string, []byte) error { return nil }
	deps.RemoveLocalOverrides = func(context.Context, []string) ([]string, error) { return nil, nil }
	return deps
}

func newSeedChildDeps(boardType string, boardErr error, driver string, driverErr error, writeErr error, commitErr error, pushErr error) (*seedChildCalls, SeedChildDeps) {
	calls := &seedChildCalls{}
	deps := SeedChildDeps{
		ReadBoardType: func(ctx context.Context) (string, error) {
			return boardType, boardErr
		},
		ChildDriver: func(recipe string) (string, error) {
			calls.driverRecipe = recipe
			calls.events = append(calls.events, "driver")
			return driver, driverErr
		},
		WriteSeed: func(ctx context.Context, recipe, drv string) error {
			calls.writeCalled = true
			calls.writeRecipe = recipe
			calls.writeDriver = drv
			calls.events = append(calls.events, "seed")
			return writeErr
		},
		CommitSeed: func(ctx context.Context) error {
			calls.commitCalled = true
			return commitErr
		},
		PushSeed: func(ctx context.Context) error {
			calls.pushCalled = true
			return pushErr
		},
	}
	return calls, withNoRunSettings(deps)
}

// TestSeedChild_RecipeFromTheBoardTypeAndDriverFromChildDriver asserts the two-source split the row depends on.
// The seed's recipe comes from the Board's own type.
// It is read at Call time rather than captured at wiring time, and it defaults when the Board names none.
// Its driver comes from the injected ChildDriver, never from one collapsed source.
func TestSeedChild_RecipeFromTheBoardTypeAndDriverFromChildDriver(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// typeAtWiring is the Board's type when the row is built, typeAtCall its type when Call runs.
		typeAtWiring string
		typeAtCall   string
		wantRecipe   string
	}{
		{name: "TwoSourceSplit", typeAtWiring: "batten", typeAtCall: "batten", wantRecipe: "batten"},
		{name: "BoardTypeCorrectedAfterWiringIsHonoured", typeAtWiring: "tapestry", typeAtCall: "batten", wantRecipe: "batten"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			currentType := tt.typeAtWiring
			calls, deps := newSeedChildDeps("", nil, "claude", nil, nil, nil, nil)
			deps.ReadBoardType = func(ctx context.Context) (string, error) { return currentType, nil }

			producer := NewSeedChild("seedchild", "myslug", deps, t.TempDir())
			currentType = tt.typeAtCall

			shedfake.RequireOutcome(t, producer, shedengine.Done)
			if calls.writeRecipe != tt.wantRecipe {
				t.Errorf("WriteSeed recipe = %q; want %q", calls.writeRecipe, tt.wantRecipe)
			}
			if calls.driverRecipe != tt.wantRecipe {
				t.Errorf("ChildDriver recipe = %q; want %q", calls.driverRecipe, tt.wantRecipe)
			}
			if calls.writeDriver != "claude" {
				t.Errorf("WriteSeed driver = %q; want %q (the injected ChildDriver value)", calls.writeDriver, "claude")
			}
			if !calls.commitCalled {
				t.Error("CommitSeed was not called")
			}
			if !calls.pushCalled {
				t.Error("PushSeed was not called")
			}
		})
	}
}

func TestSeedChild_UnreadableBoardIsStuck(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	boardErr := errors.New("board decode failed")
	_, deps := newSeedChildDeps("", boardErr, "claude", nil, nil, nil, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	ptr := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	reason := readStuckFile(t, scratchDir, "seedchild", ptr)
	if !strings.Contains(reason, "Board") {
		t.Errorf("stuck-reason file = %q; want it to name the Board read failure", reason)
	}
}

func TestSeedChild_UnknownRecipeNameIsStuck(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	writeErr := fmt.Errorf("recipe %q: %w", "bogus", ErrUnknownRecipe)
	_, deps := newSeedChildDeps("bogus", nil, "claude", nil, writeErr, nil, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	ptr := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	reason := readStuckFile(t, scratchDir, "seedchild", ptr)
	if !strings.Contains(reason, "unknown recipe") {
		t.Errorf("stuck-reason file = %q; want it to name the unknown recipe", reason)
	}
}

// TestSeedChild_UnsupportedChildRecipeIsStuck pins the refusal a WriteSeed seam may raise.
// A registered recipe the task worktree cannot bootstrap lands Stuck, naming the Board type.
// No commit and no push is attempted.
func TestSeedChild_UnsupportedChildRecipeIsStuck(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	writeErr := fmt.Errorf("%w: only loom can", ErrUnsupportedChildRecipe)
	calls, deps := newSeedChildDeps("batten", nil, "go", nil, writeErr, nil, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	ptr := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	if calls.commitCalled || calls.pushCalled {
		t.Errorf("commitCalled=%v pushCalled=%v; want neither -- nothing was written to commit", calls.commitCalled, calls.pushCalled)
	}
	reason := readStuckFile(t, scratchDir, "seedchild", ptr)
	if !strings.Contains(reason, `Board task type "batten"`) {
		t.Errorf("stuck-reason file = %q; want it to name the Board task type", reason)
	}
}

// TestSeedChild_DisagreeingChildSeedIsStuck pins the refusal a WriteSeed seam may raise.
// A pre-existing child seed that disagrees with the one being written lands Stuck, not a hard error.
// No commit and no push is attempted.
func TestSeedChild_DisagreeingChildSeedIsStuck(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	writeErr := fmt.Errorf("%w: run \"self\" is already seeded with a different driver", ErrDisagreeingChildSeed)
	calls, deps := newSeedChildDeps("tapestry", nil, "go", nil, writeErr, nil, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	ptr := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	if calls.commitCalled || calls.pushCalled {
		t.Errorf("commitCalled=%v pushCalled=%v; want neither -- nothing was written to commit", calls.commitCalled, calls.pushCalled)
	}
	reason := readStuckFile(t, scratchDir, "seedchild", ptr)
	if !strings.Contains(reason, "disagrees with the one Seed-Child would write") {
		t.Errorf("stuck-reason file = %q; want it to name the disagreement", reason)
	}
	if strings.Contains(reason, "disagrees with recipe") {
		t.Errorf("stuck-reason file = %q; want no claim that the recipe disagrees -- a seed can disagree in its driver or params alone", reason)
	}
}

func TestSeedChild_WriteSeedFailureNotUnknownRecipeIsReturnedError(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	writeErr := errors.New("resolve seed path failed")
	_, deps := newSeedChildDeps("batten", nil, "claude", nil, writeErr, nil, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	outcome, _, err := producer.Call(context.Background())
	if err == nil {
		t.Fatal("Call() error = nil; want a returned error")
	}
	if !errors.Is(err, writeErr) {
		t.Errorf("Call() error = %v; want it to wrap %v", err, writeErr)
	}
	if outcome == shedengine.Stuck {
		t.Error("Call() outcome = Stuck; want a path-resolution failure to hard-error, not Stuck")
	}
}

func TestSeedChild_FailedCommitIsStuck(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	commitErr := errors.New("commit failed")
	calls, deps := newSeedChildDeps("batten", nil, "claude", nil, nil, commitErr, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	ptr := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	if calls.pushCalled {
		t.Error("PushSeed was called after a failed commit; want it skipped")
	}
	reason := readStuckFile(t, scratchDir, "seedchild", ptr)
	if !strings.Contains(reason, "commit") {
		t.Errorf("stuck-reason file = %q; want it to name the commit failure", reason)
	}
}

// TestSeedChild_FailedPushWarnsAndStillReturnsDone pins that a failed push does not halt the run.
// An offline machine must not block on the push.
// The failed-push arm is kept distinct from the failed-commit arm, rather than collapsed into it.
func TestSeedChild_FailedPushWarnsAndStillReturnsDone(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	pushErr := errors.New("push failed: offline")
	calls, deps := newSeedChildDeps("batten", nil, "claude", nil, nil, nil, pushErr)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	shedfake.RequireOutcome(t, producer, shedengine.Done)
	if !calls.commitCalled {
		t.Error("CommitSeed was not called")
	}
	if !calls.pushCalled {
		t.Error("PushSeed was not called")
	}
}

func TestSeedChild_ChildDriverFailureIsReturnedError(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	driverErr := errors.New("driver read failed")
	_, deps := newSeedChildDeps("batten", nil, "", driverErr, nil, nil, nil)

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	outcome, _, err := producer.Call(context.Background())
	if err == nil {
		t.Fatal("Call() error = nil; want a returned error")
	}
	if !errors.Is(err, driverErr) {
		t.Errorf("Call() error = %v; want it to wrap %v", err, driverErr)
	}
	if outcome == shedengine.Stuck {
		t.Error("Call() outcome = Stuck; want a driver-read failure to hard-error, not Stuck")
	}
}

// TestSeedChild_CancelledDuringASeamErrorReportsTheCancellation asserts the cancelled-context diagnosis.
// The two hard-error paths, the child-driver read and the seed write, report it, not the raw underlying error.
// This holds when ctx is cancelled by the time the failing seam call itself returns.
func TestSeedChild_CancelledDuringASeamErrorReportsTheCancellation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		deps func(cancel context.CancelFunc) SeedChildDeps
	}{
		{
			name: "ChildDriver",
			deps: func(cancel context.CancelFunc) SeedChildDeps {
				return withNoRunSettings(SeedChildDeps{
					ReadBoardType: func(ctx context.Context) (string, error) { return "batten", nil },
					ChildDriver: func(string) (string, error) {
						cancel()
						return "", errors.New("driver read failed")
					},
					WriteSeed:  func(ctx context.Context, recipe, driver string) error { return nil },
					CommitSeed: func(ctx context.Context) error { return nil },
					PushSeed:   func(ctx context.Context) error { return nil },
				})
			},
		},
		{
			name: "WriteSeed",
			deps: func(cancel context.CancelFunc) SeedChildDeps {
				return withNoRunSettings(SeedChildDeps{
					ReadBoardType: func(ctx context.Context) (string, error) { return "batten", nil },
					ChildDriver:   func(string) (string, error) { return "claude", nil },
					WriteSeed: func(ctx context.Context, recipe, driver string) error {
						cancel()
						return errors.New("resolve seed path failed")
					},
					CommitSeed: func(ctx context.Context) error { return nil },
					PushSeed:   func(ctx context.Context) error { return nil },
				})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			producer := NewSeedChild("seedchild", "myslug", tt.deps(cancel), t.TempDir())

			_, _, err := producer.Call(ctx)
			if err == nil {
				t.Fatal("Call() error = nil; want the cancelled-context diagnosis")
			}
			if !strings.Contains(err.Error(), "context cancelled during run") {
				t.Errorf("Call() error = %q; want it to carry the cancelled-context diagnosis, not the raw seam error", err.Error())
			}
		})
	}
}

func TestSeedChild_CancelledContext(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	_, deps := newSeedChildDeps("batten", nil, "claude", nil, nil, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
	outcome, _, err := producer.Call(ctx)
	if err == nil {
		t.Fatal("Call() error = nil; want a non-nil error for a cancelled context")
	}
	if outcome == shedengine.Stuck {
		t.Error("Call() outcome = Stuck; want a cancelled context to never surface as Stuck")
	}
}

// TestSeedChild_RunSettings pins how Seed-Child settles the task worktree's local config layer.
// The layer is settled from the board task's run settings, under these rules.
// The settings are prepared for the recipe the board type resolves.
// The named modules are written before the seed.
// A module an earlier Call wrote that the settings no longer name is removed then too.
// An invalid key, an unreadable board or another writer's file that does not validate is Stuck with no seed written.
// A write failure is a hard error.
// A Call run again after an interruption settles what the interrupted Call wrote.
// It keeps every file another writer made, that writer's keys included.
func TestSeedChild_RunSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	invalid := fmt.Errorf("%w: run_settings for module %q: key %q is execute-closed", ErrInvalidRunSettings, "darn", "verify")
	tests := []struct {
		name         string
		boardType    string
		wantRecipe   string
		settings     map[string]any
		readErr      error
		prepareErr   error
		layErr       error
		writeErr     error
		wantOutcome  shedengine.Outcome
		wantHardErr  bool
		wantEvents   []string
		wantStale    []string
		wantReasonIn []string
	}{
		{
			name:        "NamedModulesWrittenThenTheDriverIsReadBeforeTheSeedAndAFirstCallRemovesNoFile",
			boardType:   "darn",
			wantRecipe:  "darn",
			settings:    map[string]any{"loom": map[string]any{"a": 1}, "darn": map[string]any{"b": 2}},
			wantOutcome: shedengine.Done,
			wantEvents:  []string{"write darn", "write loom", "remove", "driver", "seed"},
			wantStale:   []string{},
		},
		{
			name:        "AbsentSettingsOnAFirstCallRemoveNoFile",
			boardType:   "tapestry",
			wantRecipe:  "tapestry",
			wantOutcome: shedengine.Done,
			wantEvents:  []string{"remove", "driver", "seed"},
			wantStale:   []string{},
		},
		{
			name:         "AnInvalidKeyIsStuckNamingModuleKeyAndWayForward",
			settings:     map[string]any{"darn": map[string]any{"verify": "x"}},
			prepareErr:   invalid,
			wantOutcome:  shedengine.Stuck,
			wantReasonIn: []string{"darn", "verify", "lym board upsert", "lym config profiles", "lym batten run myslug"},
		},
		{
			name:         "AMovedKeyIsStuckNamingBothFullNames",
			settings:     map[string]any{"loom": map[string]any{"code_max_bounces": 2}},
			prepareErr:   fmt.Errorf("%w: run_settings for module %q: key loom.code_max_bounces was moved to loom.code.max_bounces", ErrInvalidRunSettings, "loom"),
			wantOutcome:  shedengine.Stuck,
			wantReasonIn: []string{"key loom.code_max_bounces was moved to loom.code.max_bounces"},
		},
		{
			name:         "AnUnreadableBoardIsStuck",
			readErr:      errors.New("board decode failed"),
			wantOutcome:  shedengine.Stuck,
			wantReasonIn: []string{"run settings", "board decode failed"},
		},
		{
			name:         "AnotherWritersFileThatDoesNotValidateIsStuck",
			settings:     map[string]any{"loom": map[string]any{"a": 1}},
			layErr:       fmt.Errorf("%w: loom.local.yaml: key \"x\" is not in the loom template", ErrInvalidRunSettings),
			wantOutcome:  shedengine.Stuck,
			wantReasonIn: []string{"loom.local.yaml", "way forward:", "lym batten run myslug"},
		},
		{
			name:        "AWriteFailureIsAHardError",
			settings:    map[string]any{"loom": map[string]any{"a": 1}},
			writeErr:    errors.New("disk full"),
			wantHardErr: true,
			wantEvents:  []string{"write loom"},
		},
		{
			name:        "AnOtherPrepareFailureIsAHardError",
			settings:    map[string]any{"loom": map[string]any{"a": 1}},
			prepareErr:  errors.New("marshal failed"),
			wantHardErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			scratchDir := t.TempDir()
			calls, deps := newSeedChildDeps(tt.boardType, nil, "claude", nil, nil, nil, nil)
			var stale []string
			var preparedRecipe string
			deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{Settings: tt.settings}, tt.readErr }
			deps.PrepareRunSettings = func(settings RunSettings) (map[string][]byte, error) {
				preparedRecipe = settings.Recipe
				if tt.prepareErr != nil {
					return nil, tt.prepareErr
				}
				documents := map[string][]byte{}
				for module := range settings.Settings {
					documents[module] = []byte(module + ": doc\n")
				}
				return documents, nil
			}
			deps.LayLocalOverride = func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
				return nil, nil, false, tt.layErr
			}
			deps.WriteLocalOverride = func(_ context.Context, module string, document []byte) error {
				calls.events = append(calls.events, "write "+module)
				return tt.writeErr
			}
			deps.RemoveLocalOverrides = func(_ context.Context, modules []string) ([]string, error) {
				calls.events = append(calls.events, "remove")
				stale = modules
				return []string{"stale.local.yaml"}, nil
			}

			outcome, ptr, err := NewSeedChild("seedchild", "myslug", deps, scratchDir).Call(context.Background())
			if tt.wantHardErr {
				if err == nil {
					t.Fatal("Call() error = nil; want a returned error")
				}
			} else if err != nil || outcome != tt.wantOutcome {
				t.Fatalf("Call() = %v, %v; want outcome %v", outcome, err, tt.wantOutcome)
			}
			if !slices.Equal(calls.events, tt.wantEvents) {
				t.Errorf("events = %v; want %v", calls.events, tt.wantEvents)
			}
			if tt.wantStale != nil && !slices.Equal(stale, tt.wantStale) {
				t.Errorf("RemoveLocalOverrides modules = %v; want %v", stale, tt.wantStale)
			}
			if tt.wantRecipe != "" && preparedRecipe != tt.wantRecipe {
				t.Errorf("PrepareRunSettings recipe = %q; want %q", preparedRecipe, tt.wantRecipe)
			}
			if tt.wantOutcome == shedengine.Stuck {
				reason := readStuckFile(t, scratchDir, "seedchild", ptr)
				for _, want := range tt.wantReasonIn {
					if !strings.Contains(reason, want) {
						t.Errorf("stuck-reason file = %q; want it to contain %q", reason, want)
					}
				}
				if errors.Is(tt.prepareErr, ErrInvalidRunSettings) && strings.Count(reason, "way forward:") != 1 {
					t.Errorf("stuck-reason file = %q; want exactly one way forward", reason)
				}
				if calls.writeCalled {
					t.Error("WriteSeed was called; want no seed written")
				}
			}
		})
	}

	t.Run("ACallRunAgainAfterAnInterruptionRemovesWhatTheInterruptedCallWroteAndKeepsEveryOtherFile", func(t *testing.T) {
		t.Parallel()

		// The operator made a file of a module the settings name (beam) and one of a module they do not.
		layer := map[string][]byte{"operator": []byte("operator: x\n"), "beam": []byte("kept: y\n")}
		current := map[string]any{"loom": map[string]any{"a": 1}, "beam": map[string]any{"c": 3}}
		failRemoval := true
		_, deps := newSeedChildDeps("tapestry", nil, "claude", nil, nil, nil, nil)
		deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{Settings: current}, nil }
		deps.PrepareRunSettings = func(settings RunSettings) (map[string][]byte, error) {
			documents := map[string][]byte{}
			for module := range settings.Settings {
				documents[module] = []byte(module + ": doc\n")
			}
			return documents, nil
		}
		deps.LayLocalOverride = fakeLay(layer)
		deps.WriteLocalOverride = func(_ context.Context, module string, document []byte) error {
			layer[module] = document
			return nil
		}
		deps.RemoveLocalOverrides = func(_ context.Context, modules []string) ([]string, error) {
			if failRemoval {
				return nil, errors.New("interrupted")
			}
			for _, module := range modules {
				delete(layer, module)
			}
			return modules, nil
		}
		producer := NewSeedChild("seedchild", "myslug", deps, t.TempDir())

		if _, _, err := producer.Call(context.Background()); err == nil {
			t.Fatal("first Call() error = nil; want the interruption")
		}
		current = map[string]any{"darn": map[string]any{"b": 2}}
		failRemoval = false
		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if len(layer) != 3 || string(layer["darn"]) != "darn: doc\n" || string(layer["operator"]) != "operator: x\n" || string(layer["beam"]) != "kept: y\n" {
			t.Errorf("local layer = %q; want the current darn settings and both operator files, beam without the keys the interrupted call added, and no loom file", layer)
		}
	})

	t.Run("AFileTheFailedCallNeverWroteStaysAnotherWriters", func(t *testing.T) {
		t.Parallel()

		layer := map[string][]byte{}
		failWrite := true
		_, deps := newSeedChildDeps("tapestry", nil, "claude", nil, nil, nil, nil)
		deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{}, nil }
		deps.PrepareRunSettings = func(RunSettings) (map[string][]byte, error) {
			return map[string][]byte{"darn": []byte("darn: doc\n"), "loom": []byte("loom: doc\n")}, nil
		}
		deps.LayLocalOverride = fakeLay(layer)
		deps.WriteLocalOverride = func(_ context.Context, module string, document []byte) error {
			if failWrite {
				return errors.New("disk full")
			}
			layer[module] = document
			return nil
		}
		producer := NewSeedChild("seedchild", "myslug", deps, t.TempDir())

		if _, _, err := producer.Call(context.Background()); err == nil {
			t.Fatal("first Call() error = nil; want the write failure")
		}
		layer["loom"] = []byte("kept: z\n")
		failWrite = false
		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if string(layer["loom"]) != "loom: doc\nkept: z\n" {
			t.Errorf("loom local file = %q; want the other writer's key kept", layer["loom"])
		}
	})
}

// fakeLay returns a LayLocalOverride over layer.
// It takes each earlier addition out of the file's bytes and joins the document with the rest.
func fakeLay(layer map[string][]byte) func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
	return func(_ context.Context, module string, document []byte, added [][]byte) ([]byte, []byte, bool, error) {
		own, found := layer[module]
		for _, earlier := range added {
			own = bytes.Replace(own, earlier, nil, 1)
		}
		return slices.Concat(document, own), document, found, nil
	}
}

// TestSeedChild_MarksWatchedOnceTheSeedIsCommitted asserts the batten-watched marker is asked for after the commit.
// A failing marker never changes the verdict, and a failed commit never reaches the marker.
func TestSeedChild_MarksWatchedOnceTheSeedIsCommitted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		commitErr  error
		markErr    error
		wantOutput shedengine.Outcome
		wantOrder  []string
	}{
		{name: "AfterTheCommit", wantOutput: shedengine.Done, wantOrder: []string{"commit", "mark"}},
		{name: "AFailingMarkerStillReturnsDone", markErr: errors.New("task worktree gone"), wantOutput: shedengine.Done, wantOrder: []string{"commit", "mark"}},
		{name: "AFailedCommitNeverReachesIt", commitErr: errors.New("commit failed"), wantOutput: shedengine.Stuck, wantOrder: []string{"commit"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, deps := newSeedChildDeps("batten", nil, "claude", nil, nil, tt.commitErr, nil)
			var order []string
			commit := deps.CommitSeed
			deps.CommitSeed = func(ctx context.Context) error {
				order = append(order, "commit")
				return commit(ctx)
			}
			deps.MarkWatched = func(context.Context) (bool, error) {
				order = append(order, "mark")
				return false, tt.markErr
			}

			shedfake.RequireOutcome(t, NewSeedChild("seedchild", "myslug", deps, t.TempDir()), tt.wantOutput)
			if !slices.Equal(order, tt.wantOrder) {
				t.Errorf("call order = %v; want %v", order, tt.wantOrder)
			}
		})
	}
}
