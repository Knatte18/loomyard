// cli_test.go covers batten's driver flags over the seed, the bare-group git-free guard and the detached first pass.

package battencli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/spf13/cobra"
)

// TestArmSeed_DriverFlagMatrix pins the four-way matrix between --driver and --child-driver.
// A first "run" or "step" seeds the batten recipe with the go driver, whether or not LYM_STRAND_NAME is set;
// only "run" registers the calling process.
// An unknown --child-driver value on a seeded run is refused as an unknown driver, not as a disagreement.
// Batten's own driver flag accepts "go" and refuses both "llm" and an unknown value.
// --child-driver accepts both "go" and "llm", and also refuses an unknown value.
// The accepted value reaches the auto-seeded seed's "child_driver" param.
// Lifting both refusals for symmetry is the likeliest regression.
// Only the case asserting that the batten driver flag still refuses catches it.
func TestArmSeed_DriverFlagMatrix(t *testing.T) {
	tiergate.Require(t, 0)
	// No t.Parallel: each subtest sets the process environment through t.Setenv.
	tests := []struct {
		name string
		// verb is the arming verb, "" reading as "run".
		verb            string
		strandName      string
		driverFlag      string
		childDriverFlag string
		childUntyped    bool
		// seeded writes a batten seed before the arming.
		seeded     bool
		wantErr    bool
		wantSubstr string
	}{
		{name: "BothGo", driverFlag: shedrun.DriverGo, childDriverFlag: shedrun.DriverGo},
		{name: "ChildDriverLLMAccepted", driverFlag: shedrun.DriverGo, childDriverFlag: shedrun.DriverLLM},
		{name: "ChildDriverUntypedWritesNoParam", driverFlag: shedrun.DriverGo, childUntyped: true},
		{name: "UnsetFlagsUnderAStrandName", strandName: "ab:hub", childUntyped: true},
		{name: "UnsetFlagsOnStep", verb: "step", childUntyped: true},
		{name: "UnsetFlagsOnStepUnderAStrandName", verb: "step", strandName: "ab:hub", childUntyped: true},
		// Batten has no bootstrap verb, so the driver it seeds itself with is the process the operator typed.
		// There is no spawn seam to branch on a seed's driver, so the refusal names the missing bootstrap verb.
		{name: "OwnDriverLLMRefused", driverFlag: shedrun.DriverLLM, childDriverFlag: shedrun.DriverGo, wantErr: true, wantSubstr: "no bootstrap verb"},
		{name: "BothLLMRefusedByOwnDriver", driverFlag: shedrun.DriverLLM, childDriverFlag: shedrun.DriverLLM, wantErr: true, wantSubstr: "no bootstrap verb"},
		{name: "OwnDriverUnknownRefused", driverFlag: "rust", childDriverFlag: shedrun.DriverGo, wantErr: true},
		{name: "ChildDriverUnknownRefused", driverFlag: shedrun.DriverGo, childDriverFlag: "rust", wantErr: true},
		{name: "ChildDriverUnknownOnASeededRunRefused", childDriverFlag: "bogus", seeded: true, wantErr: true, wantSubstr: `unknown driver "bogus"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, tt.strandName)
			loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}
			c := &battenCLI{driverFlag: tt.driverFlag, childDriverFlag: tt.childDriverFlag, childDriverFlagSet: !tt.childUntyped}
			if tt.seeded {
				if err := shedrun.WriteSeed(loc, "some-slug", shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
					t.Fatalf("shedrun.WriteSeed = %v; want nil", err)
				}
			}
			verb := tt.verb
			if verb == "" {
				verb = "run"
			}

			err := c.armSeed(loc, "some-slug", verb)
			if (err != nil) != tt.wantErr {
				t.Fatalf("armSeed(driver=%q, childDriver=%q) error = %v; want error = %v", tt.driverFlag, tt.childDriverFlag, err, tt.wantErr)
			}
			if tt.wantErr {
				if !strings.Contains(err.Error(), tt.wantSubstr) {
					t.Errorf("armSeed(driver=%q, childDriver=%q) error = %q; want it to contain %q", tt.driverFlag, tt.childDriverFlag, err.Error(), tt.wantSubstr)
				}
				if strings.Contains(err.Error(), "roadmap") {
					t.Errorf("armSeed(driver=%q, childDriver=%q) error = %q; want it to no longer name a roadmap item", tt.driverFlag, tt.childDriverFlag, err.Error())
				}
				return
			}

			seed, found, readErr := shedrun.ReadSeed(loc, "some-slug")
			if readErr != nil || !found {
				t.Fatalf("ReadSeed after armSeed = (found=%v, err=%v); want (true, nil)", found, readErr)
			}
			if seed.Recipe != shedrun.RecipeBatten || seed.Driver != shedrun.DriverGo {
				t.Errorf("seed recipe, driver = %q, %q; want %q, %q", seed.Recipe, seed.Driver, shedrun.RecipeBatten, shedrun.DriverGo)
			}
			if _, present := seed.Params["slug"]; present {
				t.Errorf("seed.Params carries %q; the run-id is the slug and nothing reads a copy", "slug")
			}
			records := listRunRecords(t, loc, "some-slug")
			if verb == "run" && (len(records) != 1 || records[0].Role != runproc.RoleBatten || records[0].PID != os.Getpid()) {
				t.Errorf("run records = %+v; want one batten record of the test's pid", records)
			}
			if verb == "step" && len(records) != 0 {
				t.Errorf("step records = %+v; want none", records)
			}
			got, present := seed.Params["child_driver"]
			if tt.childUntyped {
				if present {
					t.Errorf("seed.Params[\"child_driver\"] = %q; want no param for an untyped flag", got)
				}
				return
			}
			if got != tt.childDriverFlag {
				t.Errorf("seed.Params[\"child_driver\"] = %q; want %q", got, tt.childDriverFlag)
			}
		})
	}
}

// TestCommand_GroupGuard_NoGitRepoNeeded asserts that a bare "lym batten" invocation succeeds outside a git repository.
// It proves the PersistentPreRunE guard for cmd.Name() == "batten" fires before any cwd resolution.
//
//testtiming:keep a bare group exiting 0 outside a git repository; coverage of its blocks by other tests does not show an assertion of this
func TestCommand_GroupGuard_NoGitRepoNeeded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	var out bytes.Buffer
	// An empty, non-nil slice: a nil one makes cobra read os.Args, which carries the test binary's own flags.
	exitCode := clihelp.ExecuteIn(Command(), dir, &out, []string{})

	if exitCode != 0 {
		t.Errorf("ExecuteIn(%q, no args) = %d; want 0", dir, exitCode)
	}
}

// TestStartFirstPass covers the detached first pass over a hand-populated receiver.
// It runs with fake pass, dobby-liveness, pair-start and parent-owner seams.
// A done slug, or a slug a pause covers, returns an envelope with ok false naming its way forward, and starts nothing.
// A startable slug starts one pass with the prime's anchor as its working directory.
// It brings its parent worktree up once, and its dobby with its orch when that dobby reads not live.
// It never brings the dobby up when that dobby reads live.
// A failed pair start still returns the started pass's envelope.
// It adds a warning naming `lym beam start` for the parent.
// A parent another machine owns starts no dobby.
// It warns naming `lym adopt` for the parent, or `lym adopt root` for the prime.
// A parent beam whose landing hold stands starts no dobby and warns naming `lym batten status`.
func TestStartFirstPass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		beam      = "some-beam"
		otherHost = "elsewhere"
	)
	paused := runfsm.Act(runfsm.Inputs{State: runfsm.Paused})
	tests := []struct {
		name   string
		status shedengine.State
		// pauseCovers makes the act rule read a covering pause; verdict, when set, replaces the rule's verdict whole.
		pauseCovers  bool
		verdict      *runfsm.Verdict
		driverSet    bool
		childSet     bool
		beamParent   bool
		dobbyLive    bool
		pairStartErr error
		parentOwner  string
		landingHeld  bool
		// anchor is the first pass's anchor option, which the seed armed for the pass records as its anchor param.
		anchor         string
		wantRefusal    []string
		wantPassArgs   []string
		wantPairStarts int
		wantWarning    []string
		wantParent     string
	}{
		{
			name:           "StartableSlugStartsItsPassAndTheDobbyOnce",
			wantPassArgs:   []string{"batten", "run", "some-slug"},
			wantPairStarts: 1,
			wantParent:     "hub-repo",
		},
		{
			name:         "LiveDobbyIsLeftAlone",
			dobbyLive:    true,
			wantPassArgs: []string{"batten", "run", "some-slug"},
			wantParent:   "hub-repo",
		},
		{
			name:           "TypedDriversAreCarriedThrough",
			driverSet:      true,
			childSet:       true,
			wantPassArgs:   []string{"batten", "run", "some-slug", "--driver", "go", "--child-driver", "go"},
			wantPairStarts: 1,
			wantParent:     "hub-repo",
		},
		{
			name:           "AnchorOptionIsRecordedAsTheSeedsAnchorParam",
			anchor:         "sub/dir",
			wantPassArgs:   []string{"batten", "run", "some-slug"},
			wantPairStarts: 1,
			wantParent:     "hub-repo",
		},
		{
			name:           "BlockedStatusResumesAsAPass",
			status:         shedengine.StateBlocked,
			wantPassArgs:   []string{"batten", "run", "some-slug"},
			wantPairStarts: 1,
			wantParent:     "hub-repo",
		},
		{
			name:           "BeamParentGetsItsOwnDobby",
			beamParent:     true,
			wantPassArgs:   []string{"batten", "run", "some-slug"},
			wantPairStarts: 1,
			wantParent:     beam,
		},
		{
			name:           "FailedPairStartWarnsAndKeepsThePass",
			pairStartErr:   errors.New("exec failed"),
			wantPassArgs:   []string{"batten", "run", "some-slug"},
			wantPairStarts: 1,
			wantWarning:    []string{"exec failed", "lym beam start root"},
			wantParent:     "hub-repo",
		},
		{
			name:         "PrimeOwnedElsewhereStartsNoDobby",
			parentOwner:  otherHost,
			wantPassArgs: []string{"batten", "run", "some-slug"},
			wantWarning:  []string{otherHost, "lym adopt root"},
			wantParent:   "hub-repo",
		},
		{
			name:         "BeamParentWhoseLandingHoldStandsStartsNoDobby",
			beamParent:   true,
			landingHeld:  true,
			wantPassArgs: []string{"batten", "run", "some-slug"},
			wantWarning:  []string{"lym batten status " + beam},
			wantParent:   beam,
		},
		{
			name:         "BeamOwnedElsewhereStartsNoDobby",
			beamParent:   true,
			parentOwner:  otherHost,
			wantPassArgs: []string{"batten", "run", "some-slug"},
			wantWarning:  []string{otherHost, "lym adopt " + beam},
			wantParent:   beam,
		},
		{
			name:        "DoneSlugIsRefusedBeforeAnythingStarts",
			status:      shedengine.StateDone,
			wantRefusal: []string{"has already completed", "lym batten cleanup --apply", "different slug"},
		},
		{
			name:        "CoveredSlugIsRefusedBeforeAnythingStarts",
			pauseCovers: true,
			wantRefusal: []string{"lym tender resume"},
		},
		{
			name:        "PausedRunWaitsBeforeAnythingStarts",
			verdict:     &paused,
			wantRefusal: []string{"the run is paused", "lym batten run some-slug"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			hub := c.location.HubPath
			if err := os.MkdirAll(filepath.Join(hub, "hub-repo", ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.beamParent {
				if err := os.MkdirAll(filepath.Join(hub, beam), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(fabriclayout.BoardDir(hub), 0o755); err != nil {
					t.Fatal(err)
				}
				board := `{"version":1,"entries":[` +
					`{"id":0,"slug":"` + beam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
					`{"id":1,"slug":"some-slug","title":"Member","kind":"task","labels":["bug"],"project":"` + beam + `"}]}`
				if err := os.WriteFile(filepath.Join(fabriclayout.BoardDir(hub), "board.json"), []byte(board), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			c.runVerdict = func() (runfsm.Verdict, error) {
				if tt.verdict != nil {
					return *tt.verdict, nil
				}
				return runfsm.Act(runfsm.Inputs{State: runfsm.Running, PauseCovers: tt.pauseCovers}), nil
			}
			if tt.status != "" {
				writeStatus(t, c, shedengine.Status{CurrentProducer: battenrecipe.NameWorktreeTeardown, State: tt.status})
			}
			c.driverFlag, c.childDriverFlag = "go", "go"
			c.driverFlagSet, c.childDriverFlagSet = tt.driverSet, tt.childSet
			if tt.anchor != "" {
				// Arming the run writes the seed before the pass starts.
				c.firstPassAnchor = tt.anchor
				if err := c.armSeed(c.location, c.slug, "run"); err != nil {
					t.Fatalf("armSeed(run) = %v; want nil", err)
				}
			}

			var passDir string
			var passArgs []string
			var pairStarts []string
			c.passSpawn = func(dir string, args []string) (int, error) {
				passDir, passArgs = dir, args
				return 4242, nil
			}
			c.parentOwner = func(string) (string, error) { return tt.parentOwner, nil }
			c.landingHeld = func(string) (bool, error) { return tt.landingHeld, nil }
			c.dobbyLive = func(dobbyengine.Geometry) (bool, error) { return tt.dobbyLive, nil }
			c.pairStart = func(parent string) error {
				pairStarts = append(pairStarts, parent)
				return tt.pairStartErr
			}

			cmd := &cobra.Command{Use: "run", RunE: func(cmd *cobra.Command, args []string) error { return c.startFirstPass(cmd) }}
			var out bytes.Buffer
			exitCode := clihelp.Execute(cmd, &out, []string{})
			var envelope map[string]any
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("envelope %q is not one JSON object: %v", out.String(), err)
			}

			if tt.wantRefusal != nil {
				if exitCode != 1 || envelope["ok"] != false {
					t.Fatalf("exit %d, envelope %v; want exit 1 and ok=false", exitCode, envelope)
				}
				for _, want := range tt.wantRefusal {
					if msg, _ := envelope["error"].(string); !strings.Contains(msg, want) {
						t.Errorf("error %q does not name its way forward %q", msg, want)
					}
				}
				if passArgs != nil || pairStarts != nil {
					t.Errorf("a refused slug started a pass %v and brought up %v; want nothing started", passArgs, pairStarts)
				}
				return
			}
			if exitCode != 0 || envelope["ok"] != true {
				t.Fatalf("exit %d, envelope %v; want exit 0 and ok=true", exitCode, envelope)
			}
			if !slices.Equal(passArgs, tt.wantPassArgs) || passDir != c.location.AnchorPath() {
				t.Errorf("pass started as %v in %q; want %v in %q", passArgs, passDir, tt.wantPassArgs, c.location.AnchorPath())
			}
			if envelope["pid"] != float64(4242) || envelope["parent_worktree"] != tt.wantParent {
				t.Errorf("envelope %v; want pid 4242 and parent_worktree %q", envelope, tt.wantParent)
			}
			if len(pairStarts) != tt.wantPairStarts {
				t.Errorf("pair starts = %v; want %d", pairStarts, tt.wantPairStarts)
			}
			for _, started := range pairStarts {
				if started != tt.wantParent {
					t.Errorf("pair start brought up %q; want the parent worktree %q", started, tt.wantParent)
				}
			}
			seed, seeded, err := shedrun.ReadSeed(c.location, c.slug)
			if err != nil {
				t.Fatalf("ReadSeed = %v; want nil", err)
			}
			if seeded && seed.Params[anchorParam] != tt.anchor {
				t.Errorf("seed anchor param = %q; want %q", seed.Params[anchorParam], tt.anchor)
			}
			warning, hasWarning := envelope["warning"].(string)
			if hasWarning != (tt.wantWarning != nil) {
				t.Errorf("envelope warning = %q (present %v); want present %v", warning, hasWarning, tt.wantWarning != nil)
			}
			for _, want := range tt.wantWarning {
				if !strings.Contains(warning, want) {
					t.Errorf("warning %q does not name %q", warning, want)
				}
			}
		})
	}
}
