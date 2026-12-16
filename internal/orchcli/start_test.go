// start_test.go drives the bring-up's beamUp over a fake strandOps, session starter and watcher spawn, asserting the recorded calls and the saved state without a spawn.

package orchcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeStarter records the specs it is asked to start.
// It answers a fixed guid, warning, holder pid and carry-over count, and the resumed session id or else sessionID.
type fakeStarter struct {
	specs     []shuttleengine.Spec
	guid      string
	sessionID string
	warning   string
	err       error
	// resumeErr, when set, is returned only for a spec whose ResumeSessionID is set, so a resume fails and the fresh launch after it succeeds.
	resumeErr error
	// resumeErrs, when set, answers each resume in turn in place of resumeErr, a nil entry starting the resume.
	resumeErrs []error
	// holderPID is the provider process every started session reports holding it.
	holderPID int
	// holderErr is why every started session reports its holder unreadable.
	holderErr error
	// carried is the count of operator instructions every started session reports carrying over.
	carried int
	// runDir is the run directory every started session reports.
	runDir string
	// calls, when set, receives "start" as each session starts.
	calls *[]string
}

func (f *fakeStarter) StartSession(spec shuttleengine.Spec) (startedSession, error) {
	if f.calls != nil {
		*f.calls = append(*f.calls, "start")
	}
	f.specs = append(f.specs, spec)
	if spec.ResumeSessionID != "" {
		err := f.resumeErr
		if len(f.resumeErrs) > 0 {
			err = popError(&f.resumeErrs)
		}
		if err != nil {
			return startedSession{}, err
		}
	}
	sessionID := f.sessionID
	if spec.ResumeSessionID != "" {
		sessionID = spec.ResumeSessionID
	}
	return startedSession{GUID: f.guid, SessionID: sessionID, Warning: f.warning, HolderPID: f.holderPID, HolderErr: f.holderErr, Carried: f.carried, RunDir: f.runDir}, f.err
}

// scriptedCreel is a recording fake of creel whose withdraws and releases answer the errors and withdrawn messages a test scripts, one per call in call order.
// Every call is recorded as "<method>:<receiver>" in the fake's own list and in order, the harness's order of start's calls.
type scriptedCreel struct {
	*fakeCreel
	order        *[]string
	withdrawErrs []error
	releaseErrs  []error
	withdrawn    [][]orchengine.CreelWithdrawn
	// onCall, when set, runs before each withdraw and release is answered.
	onCall func()
}

func (s *scriptedCreel) Withdraw(receiver string) ([]orchengine.CreelWithdrawn, error) {
	*s.order = append(*s.order, "withdraw:"+receiver)
	if s.onCall != nil {
		s.onCall()
	}
	if _, err := s.fakeCreel.Withdraw(receiver); err != nil {
		return nil, err
	}
	if err := popError(&s.withdrawErrs); err != nil {
		return nil, err
	}
	if len(s.withdrawn) == 0 {
		return nil, nil
	}
	withdrawn := s.withdrawn[0]
	s.withdrawn = s.withdrawn[1:]
	return withdrawn, nil
}

func (s *scriptedCreel) Release(receiver string) error {
	*s.order = append(*s.order, "release:"+receiver)
	if s.onCall != nil {
		s.onCall()
	}
	if err := s.fakeCreel.Release(receiver); err != nil {
		return err
	}
	return popError(&s.releaseErrs)
}

// popError removes and returns the first scripted error, nil when none is left.
func popError(errs *[]error) error {
	if len(*errs) == 0 {
		return nil
	}
	err := (*errs)[0]
	*errs = (*errs)[1:]
	return err
}

// startHarness bundles a receiver with its fakes.
type startHarness struct {
	cli *orchCLI
	// prepareOff brings the beam up without Prepare.
	prepareOff bool
	strands    *fakeStrands
	starter    *fakeStarter
	creel      *scriptedCreel
	spawns     int
	// sleeps counts the waits start asked for;
	// onSleep, when set, runs on each.
	sleeps  int
	onSleep func()
	// calls is the order of start's adds, replaces, removes, session starts and creel withdraws and releases.
	calls []string
	// exe and build are what the receiver's executable and currentBuild answer; a test changes them before it runs start.
	exe   string
	build statuspane.BuildIdentity
	// reconciles counts the reconcile calls and callsAtReconcile is how many of calls had run when the last one came;
	// report and reconcileErr are what the fake reconcile answers.
	reconciles       int
	callsAtReconcile int
	report           fabriclayout.OriginReport
	reconcileErr     error
	// claims, when set, wires the prime claim to answer each call with the next entry, the last one repeating; claimCalls counts the calls.
	claims     []claimAnswer
	claimCalls int
	// noPrimeClaim brings the beam up with BeamUpOptions.NoPrimeClaim.
	noPrimeClaim bool
	// pauseOwned, when set, wires the end of owned runs to fail with pauseOwnedErr.
	// It records each slug in ownerPaused with its dobby flag in ownerEndDobby.
	// It counts the calls callsAtOwnerPause saw of the strand operations.
	// beams names the slugs the isBeam seam reads as beams, and beamErr fails that read.
	pauseOwned        bool
	pauseOwnedErr     error
	ownerPaused       []string
	ownerEndDobby     map[string]bool
	callsAtOwnerPause int
	beams             map[string]bool
	beamErr           error
}

// claimAnswer is one scripted answer of the fake prime claim.
type claimAnswer struct {
	claimed, lostTo string
	err             error
}

func newStartHarness(t *testing.T, strands ...reedengine.StrandStatus) *startHarness {
	t.Helper()
	fake := &fakeStrands{strands: strands}
	c := newTestCLI(t, fake)
	c.paths.StartLockPath = filepath.Join(c.paths.Dir, "start.lock")
	c.paths.HandoffsDir = filepath.Join(c.paths.Dir, "handoffs")
	c.paths.RolePath = filepath.Join(c.paths.Dir, "role.md")
	c.paths.NoteTemplatePath = filepath.Join(c.paths.Dir, "note-template.md")
	c.cfg.Model, c.cfg.Effort = "opus", "high"
	c.stencilsDir = stencilkit.Seed(t)
	c.location = locationkit.Location(t.TempDir(), "main", "")
	c.runsWindowTitle = func() string { return harnessRunsWindowTitle }
	boardDir := fabriclayout.BoardDir(c.location.HubPath)
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boardDir, fabriclayout.ShortnameFileName), []byte("tst"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &startHarness{
		cli: c, strands: fake, starter: &fakeStarter{guid: "new-guid", sessionID: "minted-id"},
		exe:   "/fixed/lym",
		build: statuspane.BuildIdentity{Path: "/fixed/lym", Size: 1, ModTime: 2},
	}
	fake.calls, h.starter.calls = &h.calls, &h.calls
	h.creel = &scriptedCreel{fakeCreel: &fakeCreel{}, order: &h.calls}
	c.newCreel = func() (orchengine.Creel, error) { return h.creel, nil }
	c.executable = func() (string, error) { return h.exe, nil }
	c.currentBuild = func() (statuspane.BuildIdentity, error) { return h.build, nil }
	c.starter = h.starter
	c.reedUp = func() error { return nil }
	c.reconcile = func() (fabriclayout.OriginReport, error) {
		h.reconciles++
		h.callsAtReconcile = len(h.calls)
		return h.report, h.reconcileErr
	}
	c.spawnWatcher = func() error { h.spawns++; return nil }
	c.sleep = func(time.Duration) {
		h.sleeps++
		if h.onSleep != nil {
			h.onSleep()
		}
	}
	return h
}

// harnessRunsWindowTitle is the title the harness's runsWindowTitle answers, distinct from every title the production func computes so a spec carrying it proves the func's answer reached the spec.
const harnessRunsWindowTitle = "harness-runs-window"

// run brings the beam up with Prepare, unless the test set prepareOff, and decodes the report as the envelope a verb would print.
func (h *startHarness) run(t *testing.T) (int, map[string]any) {
	t.Helper()
	return h.runWith(t, BeamUpOptions{Prepare: !h.prepareOff, NoPrimeClaim: h.noPrimeClaim})
}

// runWith brings the beam up with opts and decodes the report into a map under the report's keys.
// A refusal or failure answers exit 1 with ok false and the error text under "error", and a success exit 0 with ok true.
func (h *startHarness) runWith(t *testing.T, opts BeamUpOptions) (int, map[string]any) {
	t.Helper()
	if len(h.claims) > 0 {
		h.cli.claimPrime = func() (string, string, error) {
			answer := h.claims[min(h.claimCalls, len(h.claims)-1)]
			h.claimCalls++
			return answer.claimed, answer.lostTo, answer.err
		}
	}
	if h.pauseOwned {
		h.cli.isBeam = func(slug string) (bool, error) { return h.beams[slug], h.beamErr }
		h.cli.endOwned = func(_ *lymcwd.Location, slug string, endDobby bool) error {
			h.callsAtOwnerPause = len(h.calls)
			if h.pauseOwnedErr != nil {
				return h.pauseOwnedErr
			}
			h.ownerPaused = append(h.ownerPaused, slug)
			if h.ownerEndDobby == nil {
				h.ownerEndDobby = map[string]bool{}
			}
			h.ownerEndDobby[slug] = endDobby
			return nil
		}
	}
	report, err := h.cli.beamUp(opts)
	data, marshalErr := json.Marshal(report)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	var env map[string]any
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("report %q is not one JSON object: %v", data, err)
	}
	if err != nil {
		env["ok"], env["error"] = false, err.Error()
		return 1, env
	}
	env["ok"] = true
	return 0, env
}

// warningText joins the warnings of a decoded report into one text.
func warningText(env map[string]any) string {
	list, _ := env["warnings"].([]any)
	texts := make([]string, len(list))
	for i, warning := range list {
		texts[i] = fmt.Sprint(warning)
	}
	return strings.Join(texts, "; ")
}

func (h *startHarness) state(t *testing.T) orchengine.State {
	t.Helper()
	st, err := orchengine.LoadState(h.cli.paths)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// The creel calls start makes on the hub's fixed orch strand name, as the harness records them.
const (
	withdrawOrch = "withdraw:tst:orch"
	releaseOrch  = "release:tst:orch"
)

func TestStart_EnsuresTheRunsStrandBeforeTheOrch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	otherBuild := statuspane.BuildIdentity{Path: "/older/lym", Size: 9, ModTime: 9}
	wantDisplay := render.Display{Anchor: render.AnchorOverview, Order: RunsStrandOrder, Title: harnessRunsWindowTitle}
	tests := []struct {
		name    string
		strands []reedengine.StrandStatus
		// sidecarGUID and sidecarBuild, when the guid is set, are the sidecar written before start runs.
		sidecarGUID  string
		sidecarBuild *statuspane.BuildIdentity
		addErr       error
		wantCalls    []string
		// wantSidecarGUID is the guid the sidecar holds after start, empty for none.
		wantSidecarGUID string
		// wantWarning, when set, is a warning the report carries.
		wantWarning string
	}{
		{
			name:            "no runs strand adds one before the orch starts",
			wantCalls:       []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "added-runs",
		},
		{
			name:            "a live runs strand of this build is kept",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs", Live: true}},
			sidecarGUID:     "r1",
			wantCalls:       []string{withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "r1",
		},
		{
			name:            "a live runs strand of another build is replaced",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs", Live: true}},
			sidecarGUID:     "r1",
			sidecarBuild:    &otherBuild,
			wantCalls:       []string{"replace", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "replaced-runs",
		},
		{
			name:            "a dead runs strand is replaced",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs"}},
			sidecarGUID:     "r1",
			wantCalls:       []string{"replace", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "replaced-runs",
		},
		{
			name:            "a loom status strand gets the runs strand added beside it, untouched",
			strands:         []reedengine.StrandStatus{{GUID: "s1", Name: "loom-status", Live: true}},
			wantCalls:       []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "added-runs",
		},
		{
			name:            "a stale runs strand is replaced when a loom status strand precedes it",
			strands:         []reedengine.StrandStatus{{GUID: "s1", Name: "loom-status", Live: true}, {GUID: "r1", Name: "runs"}},
			sidecarGUID:     "r1",
			wantCalls:       []string{"replace", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "replaced-runs",
		},
		{
			name:            "a stale runs strand is replaced when a loom status strand follows it",
			strands:         []reedengine.StrandStatus{{GUID: "r1", Name: "runs"}, {GUID: "s1", Name: "loom-status", Live: true}},
			sidecarGUID:     "r1",
			wantCalls:       []string{"replace", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantSidecarGUID: "replaced-runs",
		},
		{
			name:        "a failing add leaves start a success with the orch launched and the failure on the report",
			addErr:      errors.New("reed refused"),
			wantCalls:   []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantWarning: "could not add the runs strand, so the beam overview is missing (reed refused); way forward: fix the cause it names, then run `lym beam start`",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			h.cli.cfg.PermissionMode = "bypass"
			h.strands.addErr = tt.addErr
			sidecarPath := filepath.Join(h.cli.paths.Dir, runsSidecarFile)
			if tt.sidecarGUID != "" {
				build := h.build
				if tt.sidecarBuild != nil {
					build = *tt.sidecarBuild
				}
				if err := statuspane.WriteSidecar(sidecarPath, tt.sidecarGUID, build); err != nil {
					t.Fatal(err)
				}
			}

			code, env := h.run(t)
			if code != 0 || env["ok"] != true {
				t.Fatalf("start = exit %d, %v; want a success", code, env)
			}
			if warnings, _ := env["warnings"].([]any); tt.wantWarning != "" && !slices.Contains(warnings, any(tt.wantWarning)) {
				t.Errorf("report warnings = %v; want one %q", warnings, tt.wantWarning)
			}

			if !slices.Equal(h.calls, tt.wantCalls) {
				t.Errorf("calls = %v; want %v", h.calls, tt.wantCalls)
			}
			if !slices.Contains(tt.wantCalls, "replace") && (len(h.strands.replaced) != 0 || len(h.strands.removed) != 0) {
				t.Errorf("replaced = %v, removed = %v; want no strand replaced or removed", h.strands.replaced, h.strands.removed)
			}
			var specs []reedengine.AddSpec
			for _, added := range h.strands.added {
				specs = append(specs, added.spec)
			}
			for _, replaced := range h.strands.replaced {
				specs = append(specs, replaced.spec)
				if replaced.replaced != "r1" {
					t.Errorf("replaced guid = %q; want r1", replaced.replaced)
				}
			}
			for _, spec := range specs {
				if spec.NameOverride != "runs" || spec.Segment != "" || spec.Display != wantDisplay {
					t.Errorf("runs strand spec = %+v; want the runs name, no segment and the overview display titled after the beam", spec)
				}
				sh := shell.ForGOOS()
				if want := sh.Invoke(h.exe) + " " + sh.Quote("batten") + " " + sh.Quote("overview"); spec.Cmd != want {
					t.Errorf("runs strand command = %q; want %q", spec.Cmd, want)
				}
			}

			sidecar := statuspane.ReadSidecar(sidecarPath)
			switch {
			case tt.wantSidecarGUID == "" && sidecar != nil:
				t.Errorf("sidecar = %+v; want none", sidecar)
			case tt.wantSidecarGUID != "" && (sidecar == nil || sidecar.GUID != tt.wantSidecarGUID || sidecar.Build != h.build):
				t.Errorf("sidecar = %+v; want guid %q with the current build", sidecar, tt.wantSidecarGUID)
			}
		})
	}
}

func TestRunsWindowTitleOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		worktree string
		beam     bool
		want     string
	}{
		{"PrimeReadsPrime", "main", false, "beam: prime"},
		{"BeamReadsItsSlug", "workspaces", true, "beam: workspaces"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runsWindowTitleOf(tt.worktree, tt.beam); got != tt.want {
				t.Errorf("runsWindowTitleOf(%q, %v) = %q; want %q", tt.worktree, tt.beam, got, tt.want)
			}
		})
	}
}

func TestStart_NoStrandLaunchesAndSpawnsWatcher(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newStartHarness(t)
	h.cli.cfg.PermissionMode = "bypass"
	code, env := h.run(t)

	if code != 0 {
		t.Fatalf("exit = %d; env = %v", code, env)
	}
	if len(h.starter.specs) != 1 || h.spawns != 1 {
		t.Fatalf("starts = %d, spawns = %d; want 1 and 1", len(h.starter.specs), h.spawns)
	}
	spec := h.starter.specs[0]
	if !strings.Contains(spec.Prompt, h.cli.paths.RolePath) {
		t.Errorf("prompt = %q; want the start pointer at the role file", spec.Prompt)
	}
	role, err := os.ReadFile(h.cli.paths.RolePath)
	if err != nil {
		t.Fatalf("role file not rendered before launch: %v", err)
	}
	if len(role) == 0 || !strings.Contains(string(role), "Decision for <slug>:") {
		t.Errorf("role file = %q; want it rendered with its markers filled", role)
	}
	if st := h.state(t); st.Strand != "new-guid" || st.Phase != orchengine.PhaseIdle {
		t.Errorf("state = %+v; want strand new-guid in idle", st)
	}
	if env["action"] != actionRelaunched || env["strand"] != "new-guid" || env["prompt_source"] != orchengine.SourceFresh {
		t.Errorf("envelope = %v", env)
	}

	if spec.PermissionMode != "bypass" {
		t.Errorf("PermissionMode = %q; want bypass", spec.PermissionMode)
	}
	if !spec.ForkSubagents {
		t.Errorf("ForkSubagents = false; want true")
	}
	if spec.ModelChoice.Engine != "claude" || spec.PromptEngine != "claude" {
		t.Errorf("engine/PromptEngine = %q/%q; want claude/claude, whatever shuttle's default engine is", spec.ModelChoice.Engine, spec.PromptEngine)
	}
	if !spec.Interactive || spec.NameOverride != "orch" || spec.Role != "orch" || !spec.Display.Focus || !spec.OutsideTenter {
		t.Errorf("spec = %+v; want interactive, focused, named orch and kept outside tenter", spec)
	}
	if spec.Display.Anchor != render.AnchorOwnWindow {
		t.Errorf("Display.Anchor = %q; want %q, so the orch gets a window of its own", spec.Display.Anchor, render.AnchorOwnWindow)
	}
	if spec.Segment != segmentcolor.Coordinator {
		t.Errorf("Segment = %q; want %q", spec.Segment, segmentcolor.Coordinator)
	}
	if spec.ConfigRole != agentconfig.RoleOrch || len(spec.Skills) != 0 {
		t.Errorf("ConfigRole/Skills = %q/%v; want %q and no skills on the spec", spec.ConfigRole, spec.Skills, agentconfig.RoleOrch)
	}
	if spec.SkillLoadTimeout != h.cli.cfg.HandoffTimeout() {
		t.Errorf("SkillLoadTimeout = %v; want the handoff timeout %v", spec.SkillLoadTimeout, h.cli.cfg.HandoffTimeout())
	}
	if want := "cd '" + h.cli.location.AnchorPath() + "'; lym orch resume-context"; spec.ContextAfterCompaction != want {
		t.Errorf("ContextAfterCompaction = %q; want %q", spec.ContextAfterCompaction, want)
	}
	if spec.TurnHookCommand != "lym slack hook" {
		t.Errorf("TurnHookCommand = %q; want %q", spec.TurnHookCommand, "lym slack hook")
	}
	if spec.Model != "opus" || spec.Effort != "high" {
		t.Errorf("model/effort = %q/%q; want opus/high", spec.Model, spec.Effort)
	}
	if len(spec.OutputFiles) != 1 || filepath.Dir(spec.OutputFiles[0]) != h.cli.paths.Dir || !strings.HasSuffix(spec.OutputFiles[0], ".never") {
		t.Errorf("output files = %v; want one session-*.never sentinel under %s", spec.OutputFiles, h.cli.paths.Dir)
	}

	// An existing strand is not listed in these rows unless strands says so, and the fixed name addresses creel either way.
	boom := errors.New("creel: cannot reach the daemon")
	corpse := []reedengine.StrandStatus{{GUID: "corpse", Name: "tst:orch"}}
	rounds := []struct {
		name         string
		strands      []reedengine.StrandStatus
		recorded     string
		withdrawErrs []error
		releaseErrs  []error
		wantCalls    []string
		// wantFailureIn is the text the recorded fresh_launch_failure holds, empty for none.
		wantFailureIn string
	}{
		{
			name:      "a relaunch withdraws and releases before removing the old strand and starting, then again after saving",
			strands:   corpse,
			wantCalls: []string{"add", withdrawOrch, releaseOrch, "remove", "start", withdrawOrch, releaseOrch},
		},
		{
			name:      "a resume after stop with no strand listed sends no first release, starts and records no failure",
			recorded:  recordedTestSessionID,
			wantCalls: []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
		},
		{
			name:          "a first release that fails records the failure and start succeeds",
			strands:       corpse,
			releaseErrs:   []error{boom},
			wantCalls:     []string{"add", withdrawOrch, releaseOrch, "remove", "start", withdrawOrch, releaseOrch},
			wantFailureIn: "release before the fresh launch: " + boom.Error(),
		},
		{
			name:          "a second withdraw that fails records the failure and start succeeds",
			strands:       corpse,
			withdrawErrs:  []error{nil, boom},
			wantCalls:     []string{"add", withdrawOrch, releaseOrch, "remove", "start", withdrawOrch, releaseOrch},
			wantFailureIn: "withdraw after the fresh launch: " + boom.Error(),
		},
		{
			name:          "a second release that fails records the failure and start succeeds",
			releaseErrs:   []error{boom},
			wantCalls:     []string{"add", withdrawOrch, "start", withdrawOrch, releaseOrch},
			wantFailureIn: "release after the fresh launch: " + boom.Error(),
		},
	}
	for _, tt := range rounds {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			h.creel.withdrawErrs, h.creel.releaseErrs = tt.withdrawErrs, tt.releaseErrs
			if tt.recorded != "" {
				saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1", SessionID: tt.recorded})
			}

			if code, env := h.run(t); code != 0 || env["ok"] != true {
				t.Fatalf("start = exit %d, %v; want a success", code, env)
			}
			if !slices.Equal(h.calls, tt.wantCalls) {
				t.Errorf("calls = %v; want %v", h.calls, tt.wantCalls)
			}
			failure := h.state(t).FreshLaunchFailure
			if tt.wantFailureIn == "" && failure != "" || !strings.Contains(failure, tt.wantFailureIn) {
				t.Errorf("fresh_launch_failure = %q; want one holding %q", failure, tt.wantFailureIn)
			}
		})
	}

	t.Run("a withdrawn resume line clears the noticed mark of the entry owning the old recorded GUID only", func(t *testing.T) {
		t.Parallel()

		h := newStartHarness(t, corpse...)
		// PauseGeometry tells the prime from a task worktree by its .git entry.
		if err := os.MkdirAll(filepath.Join(h.cli.location.WorktreePath(), ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		geometry, err := hubgeom.PauseGeometry(h.cli.location)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		entryOf := func(guid string, pausedAt time.Time) pauserecord.Entry {
			return pauserecord.Entry{
				Scope: pauserecord.ScopeHub, PausedAt: pausedAt, ResumedAt: now,
				Sessions: []pauserecord.Session{{GUID: guid, Orch: true, ResumeNoticed: true}},
			}
		}
		if _, err := pauserecord.Update(geometry.RecordPath, now, func(r *pauserecord.Record) error {
			r.Resumed = append(r.Resumed, entryOf("old-guid", now.Add(-2*time.Minute)), entryOf("other-guid", now.Add(-time.Minute)))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old-guid"})
		h.creel.withdrawn = [][]orchengine.CreelWithdrawn{{{ID: 5, Subject: pauserecord.ResumeLine}}}

		if code, env := h.run(t); code != 0 {
			t.Fatalf("start = exit %d, %v; want a success", code, env)
		}
		record, err := pauserecord.Read(geometry.RecordPath)
		if err != nil {
			t.Fatal(err)
		}
		noticed := map[string]bool{}
		for _, entry := range record.Resumed {
			noticed[entry.Sessions[0].GUID] = entry.Sessions[0].ResumeNoticed
		}
		if noticed["old-guid"] || !noticed["other-guid"] {
			t.Errorf("noticed marks = %v; want the old GUID's cleared and the other kept", noticed)
		}
	})
}

func TestStart_LiveStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		// watcher holds watch.lock;
		// stopping records the watcher stopping;
		// releases frees the lock on the first sleep.
		watcher, stopping, releases bool
		wantAction                  string
		wantSpawns                  int
		wantSleeps                  int
		wantStopping                bool
		// seed, when set, is the state saved before start runs, replacing the one stopping seeds.
		seed *orchengine.State
		// wantSessionID is the session id the saved state holds after start.
		wantSessionID string
		// wantCreelCalls are the creel calls start made, none for a strand the state already names.
		wantCreelCalls []string
		// wantStrandAtCalls is the strand the persisted state names at each of those calls, which shows the rounds run around the reset.
		wantStrandAtCalls []string
		// withdrawErr fails the first withdraw: start then binds nothing and reports creel's error.
		withdrawErr error
	}{
		{
			name: "with a watcher does nothing", watcher: true, wantAction: actionAlreadyRunning,
			wantCreelCalls:    []string{"withdraw:orch", "release:orch", "withdraw:orch", "release:orch"},
			wantStrandAtCalls: []string{"", "", "g1", "g1"},
		},
		{
			name: "without a watcher spawns the watcher only", wantAction: actionSpawnedWatcher, wantSpawns: 1,
			wantCreelCalls:    []string{"withdraw:orch", "release:orch", "withdraw:orch", "release:orch"},
			wantStrandAtCalls: []string{"", "", "g1", "g1"},
		},
		{name: "a stopping watcher that exits is replaced", watcher: true, stopping: true, releases: true, wantAction: actionSpawnedWatcher, wantSpawns: 1, wantSleeps: 1, wantSessionID: "g1-id"},
		{name: "a stopping watcher that never exits is reported live", watcher: true, stopping: true, wantAction: actionAlreadyRunning, wantSleeps: 3, wantStopping: true, wantSessionID: "g1-id"},
		{
			name:              "a live strand other than the recorded one clears the session id, with a round of creel calls on each side of the reset",
			seed:              &orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old", SessionID: "old-id"},
			wantAction:        actionSpawnedWatcher,
			wantSpawns:        1,
			wantCreelCalls:    []string{"withdraw:orch", "release:orch", "withdraw:orch", "release:orch"},
			wantStrandAtCalls: []string{"old", "old", "g1", "g1"},
		},
		{
			name:        "a live strand other than the recorded one binds nothing when the first withdraw fails",
			seed:        &orchengine.State{Phase: orchengine.PhaseIdle, Strand: "old", SessionID: "old-id"},
			withdrawErr: errors.New("creel: the daemon did not start"),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true})
			var marked []string
			h.cli.markRemoteControl = func(guid string) error {
				marked = append(marked, guid)
				return nil
			}
			seed := c.seed
			if c.stopping {
				seed = &orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1", SessionID: "g1-id", WatcherStopping: true}
			}
			if seed != nil {
				if err := orchengine.SaveState(h.cli.paths, *seed); err != nil {
					t.Fatal(err)
				}
			}
			if c.watcher {
				if err := os.MkdirAll(h.cli.paths.Dir, 0o755); err != nil {
					t.Fatal(err)
				}
				l, err := lock.AcquireWriteLock(h.cli.paths.WatchLockPath)
				if err != nil {
					t.Fatal(err)
				}
				released := false
				release := func() {
					if !released {
						released = true
						l.Release()
					}
				}
				defer release()
				if c.releases {
					h.onSleep = release
				}
			}

			var strandAtCalls []string
			h.creel.onCall = func() { strandAtCalls = append(strandAtCalls, h.state(t).Strand) }
			if c.withdrawErr != nil {
				h.creel.withdrawErrs = []error{c.withdrawErr}
				before := h.state(t)

				code, env := h.run(t)
				if msg, _ := env["error"].(string); code == 0 || !strings.Contains(msg, c.withdrawErr.Error()) {
					t.Fatalf("exit = %d; env = %v; want creel's error", code, env)
				}
				if st := h.state(t); !reflect.DeepEqual(st, before) || h.spawns != 0 {
					t.Errorf("state = %+v, spawns = %d; want the state %+v unchanged and no watcher", st, h.spawns, before)
				}
				return
			}

			code, env := h.run(t)
			if code != 0 || env["action"] != c.wantAction {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if !slices.Equal(h.creel.fakeCreel.calls, c.wantCreelCalls) || !slices.Equal(strandAtCalls, c.wantStrandAtCalls) {
				t.Errorf("creel calls = %v on strands %v; want %v on strands %v", h.creel.fakeCreel.calls, strandAtCalls, c.wantCreelCalls, c.wantStrandAtCalls)
			}
			if len(h.starter.specs) != 0 || h.spawns != c.wantSpawns {
				t.Errorf("starts = %d, spawns = %d; want 0 and %d", len(h.starter.specs), h.spawns, c.wantSpawns)
			}
			if h.sleeps != c.wantSleeps {
				t.Errorf("sleeps = %d; want %d", h.sleeps, c.wantSleeps)
			}
			if c.wantStopping {
				if env["watcher_stopping"] != true || env["hint"] != stoppingWatcherHint {
					t.Errorf("envelope = %v; want watcher_stopping true and the hint", env)
				}
			} else if _, has := env["watcher_stopping"]; has {
				t.Errorf("envelope = %v; want no watcher_stopping", env)
			}
			if !c.watcher || c.releases {
				if st := h.state(t); st.Strand != "g1" || st.SessionID != c.wantSessionID {
					t.Errorf("state strand = %q, session id = %q; want the adopted g1 and %q", st.Strand, st.SessionID, c.wantSessionID)
				}
			}
			if len(marked) != 0 {
				t.Errorf("marked strands = %v; want none for a strand already running", marked)
			}
		})
	}
}

// TestStart_NeverAttaches is not parallel: it sets the process-global TMUX with t.Setenv.
func TestStart_NeverAttaches(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")

	h := newStartHarness(t)
	code, env := h.run(t)
	if code != 0 || env["ok"] != true || env["action"] != actionRelaunched || env["strand"] != "new-guid" {
		t.Errorf("start with TMUX set: exit = %d; env = %v; want exit 0 and the success report", code, env)
	}
}

func TestStart_DeadStrandRemovedBeforeStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		strand reedengine.StrandStatus
		// recordedSession is the session id saved in the state; empty saves none.
		recordedSession string
		// wantResume is the session id the launch resumes.
		wantResume string
	}{
		{name: "ADeadStrand", strand: reedengine.StrandStatus{GUID: "corpse", Name: "orch", Live: false}},
		{
			// A shell-only orch past the grace reads present, in its own window, and not live.
			name:            "AShellOnlyStrandIsRelaunchedFromTheRecordedSession",
			strand:          reedengine.StrandStatus{GUID: "corpse", Name: "orch", Live: false, Present: true, OwnWindow: true},
			recordedSession: "sess-9", wantResume: "sess-9",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strand)
			if tt.recordedSession != "" {
				if err := orchengine.SaveState(h.cli.paths, orchengine.State{Strand: "corpse", Phase: orchengine.PhaseIdle, SessionID: tt.recordedSession}); err != nil {
					t.Fatal(err)
				}
			}
			removedBeforeStart := false
			var launched shuttleengine.Spec
			h.cli.starter = starterFunc(func(spec shuttleengine.Spec) (startedSession, error) {
				removedBeforeStart = len(h.strands.removed) == 1 && h.strands.removed[0] == "corpse"
				launched = spec
				return startedSession{GUID: "new-guid", SessionID: "minted-id"}, nil
			})

			if code, env := h.run(t); code != 0 {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if !removedBeforeStart {
				t.Error("the corpse strand was not removed before StartSession")
			}
			if len(h.strands.removed) != 1 || launched.ResumeSessionID != tt.wantResume {
				t.Errorf("removed = %v, resumed session = %q; want one removal and %q", h.strands.removed, launched.ResumeSessionID, tt.wantResume)
			}
		})
	}
}

func TestRelaunchOrch_RestartsOverTheLiveLimitedStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		fresh bool
		// note is the note the relaunch joins to a fresh launch's prompt.
		note string
		// wantSession is the session id the launch resumed and the saved state records afterwards.
		wantResume, wantSaved string
	}{
		{name: "ResumesTheRecordedSession", wantResume: recordedTestSessionID, wantSaved: recordedTestSessionID},
		{name: "FreshLaunchesWithNoSessionId", fresh: true, wantSaved: "minted-id"},
		{name: "FreshLaunchCarriesTheNote", fresh: true, note: "the exit note", wantSaved: "minted-id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "limited", Name: "orch", Live: true})
			h.starter.holderPID = 777
			var registered []int
			h.cli.registerOrch = func(pid int) error {
				registered = append(registered, pid)
				return nil
			}
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "limited", SessionID: recordedTestSessionID, UsageLimitAt: time.Now(), ExitRelaunch: true})

			guid, err := h.cli.relaunchOrch(h.state(t), tt.fresh, launchNote{text: tt.note})
			if err != nil || guid != "new-guid" {
				t.Fatalf("relaunchOrch = %q, %v; want new-guid and no error", guid, err)
			}
			if !slices.Equal(h.strands.removed, []string{"limited"}) || slices.Index(h.calls, "remove") > slices.Index(h.calls, "start") {
				t.Errorf("removed = %v, calls = %v; want the old strand removed before the start", h.strands.removed, h.calls)
			}
			if st := h.state(t); st.Strand != "new-guid" || st.SessionID != tt.wantSaved || !st.UsageLimitAt.IsZero() || st.ExitRelaunch {
				t.Errorf("state = %+v; want strand new-guid, session %q, no usage limit and no exit-relaunch mark", st, tt.wantSaved)
			}
			if len(h.starter.specs) != 1 || h.starter.specs[0].ResumeSessionID != tt.wantResume {
				t.Fatalf("started specs = %+v; want one launch resuming %q", h.starter.specs, tt.wantResume)
			}
			if tt.note != "" && !strings.HasSuffix(h.starter.specs[0].Prompt, "\n\n"+tt.note) {
				t.Errorf("launch prompt = %q; want it to end with the note %q", h.starter.specs[0].Prompt, tt.note)
			}
			if !slices.Equal(registered, []int{777}) {
				t.Errorf("registered orch processes = %v; want the new process 777", registered)
			}
			if h.spawns != 0 {
				t.Errorf("watcher spawns = %d; want none", h.spawns)
			}
		})
	}
}

func TestExitRelaunch_RestartsCarryTheExitNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	relaunchAfterExit := func(c *orchCLI, st orchengine.State) (orchengine.State, error) {
		return c.relaunchAfterExit(st, "payments")
	}
	freshRestart := func(slugErr error) func(c *orchCLI, st orchengine.State) (orchengine.State, error) {
		return func(c *orchCLI, st orchengine.State) (orchengine.State, error) {
			return c.restartWatchedOrch(st, true, func() (string, error) { return "payments", slugErr })
		}
	}
	tests := []struct {
		name string
		// marked is the seeded state's exit-relaunch mark.
		marked bool
		// relaunch is the restart the watcher runs over the seeded state.
		relaunch func(c *orchCLI, st orchengine.State) (orchengine.State, error)
		// resumeErr is what the resume fails with; nil starts it.
		resumeErr error
		// wantResumes is the session id each launch resumed, in launch order, empty for a fresh launch.
		wantResumes []string
		// wantSaved is the session id the saved state records afterwards.
		wantSaved string
		// wantMark is the saved state's exit-relaunch mark, and wantNote whether the last prompt carries the note.
		wantMark, wantNote bool
	}{
		{
			name: "ResumesTheRecordedSession", relaunch: relaunchAfterExit,
			wantResumes: []string{recordedTestSessionID}, wantSaved: recordedTestSessionID, wantMark: true, wantNote: true,
		},
		{
			name: "LaunchesFreshWhenThisMachineHoldsNoTranscript", relaunch: relaunchAfterExit,
			resumeErr: shuttleengine.ErrNoTranscript, wantResumes: []string{recordedTestSessionID, ""}, wantSaved: "minted-id",
			wantMark: true, wantNote: true,
		},
		{
			name: "AFreshRestartOfTheRelaunchedSessionCarriesTheNoteToo", marked: true, relaunch: freshRestart(nil),
			wantResumes: []string{""}, wantSaved: "minted-id", wantMark: true, wantNote: true,
		},
		{
			name: "AFreshRestartOfAnotherSessionCarriesNoNote", relaunch: freshRestart(nil),
			wantResumes: []string{""}, wantSaved: "minted-id",
		},
		{
			name: "AFreshRestartGoesOnWithoutANoteItCannotMake", marked: true, relaunch: freshRestart(errors.New("no worktree list")),
			wantResumes: []string{""}, wantSaved: "minted-id", wantMark: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, reedengine.StrandStatus{GUID: "exited", Name: "orch", Present: true, OwnWindow: true})
			h.starter.resumeErr = tt.resumeErr
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "exited", SessionID: recordedTestSessionID, ExitRelaunch: tt.marked})

			next, err := tt.relaunch(h.cli, h.state(t))
			if err != nil || next.Strand != "new-guid" || next.SessionID != tt.wantSaved || next.ExitRelaunch != tt.wantMark {
				t.Fatalf("relaunch = %+v, %v; want strand new-guid, session %q, exit-relaunch mark %v and no error", next, err, tt.wantSaved, tt.wantMark)
			}
			var resumes []string
			for _, spec := range h.starter.specs {
				resumes = append(resumes, spec.ResumeSessionID)
			}
			if !slices.Equal(resumes, tt.wantResumes) {
				t.Fatalf("resumed sessions = %q; want %q", resumes, tt.wantResumes)
			}
			if prompt := h.starter.specs[len(h.starter.specs)-1].Prompt; strings.Contains(prompt, "`lym beam stop payments`") != tt.wantNote {
				t.Errorf("launch prompt = %q; want the exit note naming `lym beam stop payments`: %v", prompt, tt.wantNote)
			}
		})
	}
}

// starterFunc adapts a function to sessionStarter.
type starterFunc func(shuttleengine.Spec) (startedSession, error)

func (f starterFunc) StartSession(spec shuttleengine.Spec) (startedSession, error) { return f(spec) }

func TestStart_FreshLaunchResetsAbandonedPhase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newStartHarness(t)
	if err := orchengine.SaveState(h.cli.paths, orchengine.State{Phase: orchengine.PhaseClearing, Strand: "old", PhaseEventsOffset: 9}); err != nil {
		t.Fatal(err)
	}

	if code, env := h.run(t); code != 0 {
		t.Fatalf("exit = %d; env = %v", code, env)
	}
	st := h.state(t)
	if st.Phase != orchengine.PhaseIdle || st.Strand != "new-guid" || st.PhaseEventsOffset != 0 ||
		!strings.Contains(st.LastAbortReason, string(orchengine.PhaseClearing)) {
		t.Errorf("state = %+v; want idle, new-guid, zero offset and the abandoned clearing recorded", st)
	}
	if len(h.starter.specs) != 1 {
		t.Errorf("starts = %d; want the launch prompt alone", len(h.starter.specs))
	}
}

const recordedTestSessionID = "11111111-2222-3333-4444-555555555555"

func TestPrimePaths_JoinsPrimeRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := t.TempDir()
	got := PrimePaths(locationkit.Location(hub, "main", "sub/dir"))
	if want := filepath.Join(hub, "main"); got.PrimeRoot != want {
		t.Errorf("PrimePaths().PrimeRoot = %q; want %q", got.PrimeRoot, want)
	}
}

func TestStart_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name    string
		strands []reedengine.StrandStatus
		wantIn  []string
		// seed, when set, writes the state file before start runs.
		seed func(t *testing.T, h *startHarness)
		// wantNothingStarted asserts the refusal came before the dobby, the runs strand and the orch.
		wantNothingStarted bool
	}{
		{
			name: "two orch strands",
			strands: []reedengine.StrandStatus{
				{GUID: "g1", Name: "orch", Live: true},
				{GUID: "g2", Name: "orch", Live: false},
			},
			wantIn: []string{"g1", "g2"},
		},
		{
			name: "a first withdraw refused reports creel's error with the way forward",
			seed: func(t *testing.T, h *startHarness) {
				h.creel.withdrawErrs = []error{errors.New("creel: the worktree's reed state is unreadable")}
			},
			wantIn: []string{"creel: the worktree's reed state is unreadable", "way forward", "lym beam start"},
		},
		{
			name: "a first withdraw that cannot reach creel reports its error with the way forward",
			seed: func(t *testing.T, h *startHarness) {
				h.creel.withdrawErrs = []error{errors.New("creel: the daemon did not start; log: listen failed")}
			},
			wantIn: []string{"creel: the daemon did not start; log: listen failed", "way forward", "lym beam start"},
		},
		{
			name: "a first withdraw refused for a program claim from a non-orch pane names the orch's pane and a terminal outside every strand pane",
			seed: func(t *testing.T, h *startHarness) {
				h.creel.withdrawErrs = []error{errors.New("creel: a program claim comes from a pane that is not the orch's")}
			},
			wantIn: []string{"a program claim comes from a pane that is not the orch's", "the orch's pane", "a terminal outside every strand pane"},
		},
		{
			name: "a beam another machine owns names the owner and the takeover",
			seed: func(t *testing.T, h *startHarness) {
				h.cli.readBeamFacts = func() (beamFacts, error) {
					return beamFacts{slug: "b", here: "desktop", owner: "laptop", elsewhere: true}, nil
				}
			},
			wantIn:             []string{`"laptop"`, "lym adopt b"},
			wantNothingStarted: true,
		},
		{
			name: "the prime another machine owns names the root takeover",
			seed: func(t *testing.T, h *startHarness) {
				h.cli.readBeamFacts = func() (beamFacts, error) {
					return beamFacts{here: "desktop", owner: "laptop", elsewhere: true}, nil
				}
			},
			wantIn:             []string{`"laptop"`, "lym adopt root"},
			wantNothingStarted: true,
		},
		{
			name: "a standing anchor change names its way forward",
			seed: func(t *testing.T, h *startHarness) {
				h.cli.readBeamFacts = func() (beamFacts, error) {
					return beamFacts{slug: "b", here: "desktop", moveWayForward: "run `lym fabric anchor b --set sub` to finish it"}, nil
				}
			},
			wantIn:             []string{"anchor change", "run `lym fabric anchor b --set sub` to finish it"},
			wantNothingStarted: true,
		},
		{
			name: "a beam held by its landing names the landing",
			seed: func(t *testing.T, h *startHarness) {
				h.cli.readBeamFacts = func() (beamFacts, error) {
					return beamFacts{slug: "b", here: "desktop", held: true, status: boardengine.RunStatus("running", "Land")}, nil
				}
			},
			wantIn:             []string{"landing", "lym batten status b"},
			wantNothingStarted: true,
		},
		{
			name: "a hub with no shortname record fails before any round",
			seed: func(t *testing.T, h *startHarness) {
				if err := os.Remove(filepath.Join(fabriclayout.BoardDir(h.cli.location.HubPath), fabriclayout.ShortnameFileName)); err != nil {
					t.Fatal(err)
				}
			},
			wantIn: []string{"shortname record", "lym fabric shortname"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, c.strands...)
			h.cli.startDobby = func() (dobbyengine.StartEntry, error) {
				h.calls = append(h.calls, "dobby")
				return dobbyengine.StartEntry{}, nil
			}
			if c.seed != nil {
				c.seed(t, h)
			}
			before := readStateFile(t, h)

			code, env := h.run(t)
			msg, _ := env["error"].(string)
			if code == 0 {
				t.Fatalf("exit = 0; env = %v; want a refusal", env)
			}
			for _, want := range c.wantIn {
				if !strings.Contains(msg, want) {
					t.Errorf("refusal %q missing %q", msg, want)
				}
			}
			if len(h.starter.specs) != 0 || h.spawns != 0 {
				t.Errorf("starts = %d, spawns = %d; want none", len(h.starter.specs), h.spawns)
			}
			if len(h.strands.removed) != 0 {
				t.Errorf("removed strands = %v; want none", h.strands.removed)
			}
			if c.wantNothingStarted && len(h.calls) != 0 {
				t.Errorf("calls = %v; want no dobby, window or orch started before the refusal", h.calls)
			}
			if after := readStateFile(t, h); !bytes.Equal(before, after) {
				t.Errorf("state file = %q; want it unchanged from %q", after, before)
			}
		})
	}
}

func TestStart_OwnLandingStartsTheOrchAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newStartHarness(t)
	h.cli.cfg.PermissionMode = "bypass"
	h.cli.readBeamFacts = func() (beamFacts, error) {
		return beamFacts{slug: "b", here: "desktop", held: true, ownLanding: true, status: boardengine.RunStatus("running", "Finalize")}, nil
	}
	h.cli.startDobby = func() (dobbyengine.StartEntry, error) {
		h.calls = append(h.calls, "dobby")
		return dobbyengine.StartEntry{}, nil
	}

	code, env := h.run(t)

	if code != 0 || env["ok"] != true {
		t.Fatalf("start = exit %d, %v; want a success for a beam held by its own landing", code, env)
	}
	if slices.Contains(h.calls, "dobby") {
		t.Errorf("calls = %v; want no dobby start for a beam in its own landing", h.calls)
	}
	if len(h.starter.specs) != 1 {
		t.Errorf("starts = %d; want the orch started once", len(h.starter.specs))
	}
	if warnings := warningText(env); !strings.Contains(warnings, "dobby stays down") || !strings.Contains(warnings, "lym batten status b") {
		t.Errorf("warnings = %q; want the dobby-stays-down warning naming `lym batten status b`", warnings)
	}
}

func TestStart_ArchivesBeforeRefusingAForeignOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		owner        string
		move         string
		archiveErr   error
		wantArchives int
		wantIn       []string
		wantNotIn    string
	}{
		{name: "AForeignOwnerArchivesThenRefuses", owner: "laptop", wantArchives: 1, wantIn: []string{"lym adopt b"}, wantNotIn: "archiving"},
		{
			name: "AFailedArchiveJoinsTheRefusal", owner: "laptop", archiveErr: errors.New("origin unreachable"), wantArchives: 1,
			wantIn: []string{"lym adopt b", "origin unreachable", "a re-run of `lym beam start` retries it"},
		},
		{name: "AnotherRefusalArchivesNothing", move: "finish the anchor change", wantIn: []string{"anchor change"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.cli.readBeamFacts = func() (beamFacts, error) {
				return beamFacts{slug: "b", here: "desktop", owner: tt.owner, elsewhere: tt.owner != "", moveWayForward: tt.move}, nil
			}
			archives := 0

			code, env := h.runWith(t, BeamUpOptions{Prepare: true, ArchiveOwned: func() error {
				archives++
				return tt.archiveErr
			}})

			msg, _ := env["error"].(string)
			if code == 0 {
				t.Fatalf("exit = 0; env = %v; want a refusal", env)
			}
			if archives != tt.wantArchives {
				t.Errorf("archives = %d; want %d", archives, tt.wantArchives)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(msg, want) {
					t.Errorf("refusal %q missing %q", msg, want)
				}
			}
			if tt.wantNotIn != "" && strings.Contains(msg, tt.wantNotIn) {
				t.Errorf("refusal %q names %q; want an archive that succeeded left out", msg, tt.wantNotIn)
			}
		})
	}
}

// saveSeedState saves st as the state file start finds.
func saveSeedState(t *testing.T, h *startHarness, st orchengine.State) {
	t.Helper()
	if err := orchengine.SaveState(h.cli.paths, st); err != nil {
		t.Fatal(err)
	}
}

// readStateFile returns the state file's bytes, nil while it is absent.
func readStateFile(t *testing.T, h *startHarness) []byte {
	t.Helper()
	data, err := os.ReadFile(h.cli.paths.StatePath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return data
}

// envList returns the JSON array under key, failing the test when the key is absent or not an array.
func envList(t *testing.T, env map[string]any, key string) []any {
	t.Helper()
	list, ok := env[key].([]any)
	if !ok {
		t.Fatalf("envelope %s = %#v; want an array; env = %v", key, env[key], env)
	}
	return list
}

func TestStart_ReconcilesTheHubFirst(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const stopSentinel = "SENTINEL-way-forward-of-the-stopped-branch"
	addRemovedPair := func(h *startHarness) {
		h.report.Mutations = fabriclayout.MutationsOf([]fabriclayout.Mutation{
			{Kind: fabriclayout.KindWorktreeRemoved, Target: "/hub/ended-slug", Detail: "ended pair removed"},
		})
	}
	liveOrch := reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true}
	tests := []struct {
		name    string
		strands []reedengine.StrandStatus
		prepare func(t *testing.T, h *startHarness)
		wantOK  bool
		check   func(t *testing.T, h *startHarness, env map[string]any)
	}{
		{
			name: "the reconcile runs before the launch and its report and the failed pushes are on the envelope",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Branches = []fabriclayout.BranchOutcome{{Branch: "main", Repo: "code", State: fabriclayout.BranchFastForward, Moved: true}}
				failed := fabriclayout.FailedPush{Repo: "code", Branch: "feature", Class: fabriclayout.PushFailureAuth, Error: "403"}
				if err := fabricengine.RecordPushFailure(h.cli.location.HubPath, failed, time.Now()); err != nil {
					t.Fatal(err)
				}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 1 || h.callsAtReconcile != 0 || len(h.starter.specs) != 1 {
					t.Errorf("reconciles = %d at call %d, starts = %d; want one reconcile before the one launch", h.reconciles, h.callsAtReconcile, len(h.starter.specs))
				}
				if report, ok := env["reconcile"].(map[string]any); !ok || len(envList(t, report, "Branches")) != 1 {
					t.Errorf("envelope reconcile = %#v; want the report with its one branch", env["reconcile"])
				}
				pushes := envList(t, env, "failed_pushes")
				if row, _ := pushes[0].(map[string]any); len(pushes) != 1 || row["branch"] != "feature" {
					t.Errorf("failed_pushes = %v; want the one recorded push", pushes)
				}
				if got := envList(t, env, "mutations"); len(got) != 0 || env["partial"] != false {
					t.Errorf("mutations = %v, partial = %v; want an empty array and false", got, env["partial"])
				}
			},
		},
		{
			name:    "a teardown mutation is on the envelope",
			prepare: func(t *testing.T, h *startHarness) { addRemovedPair(h) },
			wantOK:  true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if got := envList(t, env, "mutations"); len(got) != 1 || env["partial"] != false {
					t.Errorf("mutations = %v, partial = %v; want the one mutation and false", got, env["partial"])
				}
			},
		},
		{
			name: "a stop launches and its summary is a line of the start prompt",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Branches = []fabriclayout.BranchOutcome{{Branch: "main", Repo: "code", State: fabriclayout.BranchDirty, WayForward: stopSentinel}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				summary := h.report.Summary()
				if !strings.Contains(summary, stopSentinel) {
					t.Fatalf("summary = %q; want the stop's way forward", summary)
				}
				if len(h.starter.specs) != 1 || !strings.Contains(h.starter.specs[0].Prompt, summary) {
					t.Errorf("starts = %d; want one whose prompt carries %q", len(h.starter.specs), summary)
				}
			},
		},
		{
			name: "a launch failing after a teardown mutation reports it as partial",
			prepare: func(t *testing.T, h *startHarness) {
				addRemovedPair(h)
				h.starter.err = errors.New("provider never came up")
			},
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if got := envList(t, env, "mutations"); len(got) != 1 || env["partial"] != true {
					t.Errorf("mutations = %v, partial = %v; want the one mutation and true", got, env["partial"])
				}
			},
		},
		{
			name:    "a launch failing after an empty reconcile record is not partial",
			prepare: func(t *testing.T, h *startHarness) { h.starter.err = errors.New("provider never came up") },
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if got := envList(t, env, "mutations"); len(got) != 0 || env["partial"] != false {
					t.Errorf("mutations = %v, partial = %v; want an empty array and false", got, env["partial"])
				}
			},
		},
		{
			name:    "an unreachable origin launches with the warning",
			prepare: func(t *testing.T, h *startHarness) { h.report.Unreachable = true },
			wantOK:  true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "unreachable") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the unreachable warning and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a reconcile error launches with the error reported",
			prepare: func(t *testing.T, h *startHarness) {
				h.reconcileErr = errors.New("ls-remote failed for the records repository")
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "ls-remote failed for the records repository") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the reconcile error and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a hub with no prime owner claims it once and reports the claim",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{claimed: "desktop"}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); h.claimCalls != 1 || !strings.Contains(warning, "claimed for machine desktop") || len(h.starter.specs) != 1 {
					t.Errorf("claims = %d, warning = %q, starts = %d; want one claim reported and one launch", h.claimCalls, warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a lost claim reports the other machine and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{lostTo: "laptop"}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "machine laptop") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the other machine named and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a failing claim warns and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{err: errors.New("origin is unreachable")}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "origin is unreachable") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the failure and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "under NoPrimeClaim a hub with no prime owner is reconciled but its prime is left unclaimed",
			prepare: func(t *testing.T, h *startHarness) {
				h.claims = []claimAnswer{{claimed: "desktop"}}
				h.noPrimeClaim = true
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 1 || h.claimCalls != 0 || strings.Contains(warningText(env), "claimed for machine") || len(h.starter.specs) != 1 {
					t.Errorf("reconciles = %d, claims = %d, warning = %q, starts = %d; want one reconcile, no claim and one launch", h.reconciles, h.claimCalls, warningText(env), len(h.starter.specs))
				}
			},
		},
		{
			name: "an owned_elsewhere beam and task are ended once before the launch, the dobby with the beam only, and named in owner_pauses",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{
					{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"},
					{Slug: "p2", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"},
				}
				h.pauseOwned = true
				h.beams = map[string]bool{"p1": true}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				ended := envList(t, env, "owner_pauses")
				if !reflect.DeepEqual(h.ownerPaused, []string{"p1", "p2"}) || !reflect.DeepEqual(h.ownerEndDobby, map[string]bool{"p1": true, "p2": false}) ||
					len(ended) != 2 || h.callsAtOwnerPause != 0 || len(h.starter.specs) != 1 {
					t.Errorf("ended = %v, dobby flags = %v, owner_pauses = %v, calls before the end = %d, starts = %d; want p1 with its dobby and p2 without, before any strand call, and one launch",
						h.ownerPaused, h.ownerEndDobby, ended, h.callsAtOwnerPause, len(h.starter.specs))
				}
				for i, want := range []string{"p1", "p2"} {
					if row, _ := ended[i].(map[string]any); row["slug"] != want || row["owner"] != "laptop" {
						t.Errorf("owner_pauses[%d] = %v; want slug %s owned by laptop", i, ended[i], want)
					}
				}
			},
		},
		{
			name: "a failing end warns naming the re-run of beam start and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
				h.pauseOwned, h.pauseOwnedErr = true, errors.New("end refused")
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				warning := warningText(env)
				if !strings.Contains(warning, "p1 is owned by machine laptop and could not be ended (end refused); re-run `lym beam start`, which ends it again") || len(envList(t, env, "owner_pauses")) != 0 || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want the failure and the re-run named, nothing ended and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name: "a failed beam read ends nothing for that entry and warns, and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
				h.pauseOwned, h.beamErr = true, errors.New("board unreadable")
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				warning := warningText(env)
				if !strings.Contains(warning, "p1 is owned by machine laptop and could not be ended (board unreadable); re-run `lym beam start`, which ends it again") || len(h.ownerPaused) != 0 || len(envList(t, env, "owner_pauses")) != 0 || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, ended = %v, starts = %d; want the read's error named, nothing ended and one launch", warning, h.ownerPaused, len(h.starter.specs))
				}
			},
		},
		{
			name: "with no end wired an owned_elsewhere entry is named under the warnings and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if warning := warningText(env); !strings.Contains(warning, "p1 is owned by machine laptop and was not ended; re-run `lym beam start`, which ends it again") || len(h.starter.specs) != 1 {
					t.Errorf("warning = %q, starts = %d; want p1 and its owner named as not ended and one launch", warning, len(h.starter.specs))
				}
			},
		},
		{
			name:    "an already-live strand still runs the reconcile and reports it",
			strands: []reedengine.StrandStatus{liveOrch},
			prepare: func(t *testing.T, h *startHarness) { addRemovedPair(h) },
			wantOK:  true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 1 || env["action"] != actionSpawnedWatcher || len(envList(t, env, "mutations")) != 1 {
					t.Errorf("reconciles = %d, env = %v; want one reconcile and its mutation reported", h.reconciles, env)
				}
			},
		},
		{
			name: "without Prepare nothing is reconciled, claimed or paused and the launch goes on",
			prepare: func(t *testing.T, h *startHarness) {
				addRemovedPair(h)
				h.report.Entries = []fabriclayout.EntryOutcome{{Slug: "p1", State: fabriclayout.EntryOwnedElsewhere, Local: true, Owner: "laptop"}}
				h.claims = []claimAnswer{{claimed: "desktop"}}
				h.pauseOwned = true
				h.prepareOff = true
			},
			wantOK: true,
			check: func(t *testing.T, h *startHarness, env map[string]any) {
				if h.reconciles != 0 || h.claimCalls != 0 || len(h.ownerPaused) != 0 || len(h.starter.specs) != 1 {
					t.Errorf("reconciles = %d, claims = %d, paused = %v, starts = %d; want none reconciled, claimed or paused and one launch", h.reconciles, h.claimCalls, h.ownerPaused, len(h.starter.specs))
				}
				if got := envList(t, env, "mutations"); len(got) != 0 || len(envList(t, env, "owner_pauses")) != 0 || warningText(env) != "" {
					t.Errorf("env = %v; want no mutation, owner end or warning", env)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, tt.strands...)
			tt.prepare(t, h)
			code, env := h.run(t)
			if (code == 0) != tt.wantOK {
				t.Fatalf("exit = %d; env = %v; want success = %v", code, env, tt.wantOK)
			}
			tt.check(t, h, env)
		})
	}
}

//testtiming:keep pins that a failed launch spawns no watcher and leaves the saved state unchanged
func TestStart_StarterErrorFailsAndSavesNoState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		err  string
		// seed, when set, is the state saved before start runs.
		seed *orchengine.State
	}{
		{name: "fresh launch", err: "provider never came up"},
		{
			name: "a failed resume",
			err:  "pane never came up",
			seed: &orchengine.State{Phase: orchengine.PhaseIdle, SessionID: "rec-id"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.starter.err = errors.New(c.err)
			if c.seed != nil {
				saveSeedState(t, h, *c.seed)
			}
			before := h.state(t)

			code, env := h.run(t)
			msg, _ := env["error"].(string)
			if code == 0 || !strings.Contains(msg, c.err) {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if h.spawns != 0 {
				t.Errorf("spawns = %d; want none after a failed launch", h.spawns)
			}
			if st := h.state(t); !reflect.DeepEqual(st, before) {
				t.Errorf("state = %+v; want the seeded state %+v, unchanged", st, before)
			}
		})
	}
}

func TestStart_ResumesTheRecordedSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	corpse := []reedengine.StrandStatus{{GUID: "corpse", Name: "orch", Live: false}}
	cases := []struct {
		name    string
		strands []reedengine.StrandStatus
		warning string
		// recorded is the session id the seeded state holds.
		recorded string
		// note, when set, is a last completed handoff file that exists, in place of a missing one.
		note bool
		// resumeErr is the error a resume start fails with.
		resumeErr error
		// seedStrand is the strand the seeded state names.
		seedStrand string
		// noSessionID makes the starter name no session id for a launch that resumes none.
		noSessionID bool
		// stopping seeds WatcherStopping and holds watch.lock for the whole run.
		stopping bool
		// stopFirst runs the stop verb, then reports no strand as reed does after the removal.
		stopFirst bool
		// presence sets the machine's presence to slack, so the pointer the launch carries ends with the presence line.
		presence bool
		// carried is the count of operator instructions the starter reports a launch carried over.
		carried int
		// roleCurrent renders the role files and records the session as launched after them,
		// so no role file is newer than the launch.
		roleCurrent bool
		// phase is the phase the seeded state holds; empty seeds idle.
		phase orchengine.Phase
		// owed seeds a role reread an earlier launch handed and no turn end has settled.
		owed bool
		// wantWarning is the warning the start adds beside the starter's own.
		wantWarning string

		wantStarts    int
		wantResumeID  string
		wantSource    string
		wantSaved     string
		wantHint      string
		wantAbandoned string
		wantSessionID string
	}{
		{
			name: "a recorded id is resumed with the restart pointer, naming no unchanged role", strands: corpse, recorded: recordedTestSessionID, roleCurrent: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "no strand listed resumes the recorded id too, naming the role its render changed", recorded: recordedTestSessionID,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a starter warning reaches the report", warning: "registry unreadable", recorded: recordedTestSessionID,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a recorded id left partway through a clear cycle is resumed with the restart pointer naming the role", strands: corpse, recorded: recordedTestSessionID, roleCurrent: true, phase: orchengine.PhaseResuming,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a recorded id whose last restart pointer went unread is resumed with the restart pointer naming the role", strands: corpse, recorded: recordedTestSessionID, roleCurrent: true, owed: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name:    "a stop leaves the id and the next start resumes it",
			strands: []reedengine.StrandStatus{{GUID: "g1", Name: "orch", Live: true}}, recorded: recordedTestSessionID, seedStrand: "g1", stopFirst: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "a session with no transcript here launches fresh from the last note with the carry-over, names the id it gave up and says so", recorded: "old-id", note: true, resumeErr: noTranscriptErr, carried: 2,
			wantStarts: 2, wantResumeID: "old-id", wantSource: orchengine.SourceLastHandoff, wantSaved: "minted-id", wantAbandoned: "old-id", wantWarning: freshLaunchNote("old-id", 2),
		},
		{
			name: "a session with no transcript here and no note launches the start stencil", recorded: "old-id", resumeErr: noTranscriptErr,
			wantStarts: 2, wantResumeID: "old-id", wantSource: orchengine.SourceFresh, wantSaved: "minted-id", wantAbandoned: "old-id", wantWarning: freshLaunchNote("old-id", 0),
		},
		{
			name: "presence slack: a recorded id is resumed with the restart pointer and the presence line", strands: corpse, recorded: recordedTestSessionID, presence: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID,
		},
		{
			name: "presence slack: a launch from the last note carries the presence line", note: true, presence: true,
			wantStarts: 1, wantSource: orchengine.SourceLastHandoff, wantSaved: "minted-id",
		},
		{name: "no id recorded and a last note launches from the note", note: true, wantStarts: 1, wantSource: orchengine.SourceLastHandoff, wantSaved: "minted-id"},
		{name: "no id recorded and no note launches the start stencil", wantStarts: 1, wantSource: orchengine.SourceFresh, wantSaved: "minted-id"},
		{name: "a launch naming no id records none", noSessionID: true, wantStarts: 1, wantSource: orchengine.SourceFresh, wantSaved: ""},
		{
			name: "a stopping watcher carries its hint with the resume", recorded: recordedTestSessionID, stopping: true,
			wantStarts: 1, wantResumeID: recordedTestSessionID, wantSource: orchengine.SourceResume, wantSaved: recordedTestSessionID, wantSessionID: recordedTestSessionID, wantHint: stoppingWatcherHint,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t, c.strands...)
			h.starter.warning = c.warning
			h.starter.resumeErr = c.resumeErr
			h.starter.carried = c.carried
			h.starter.runDir = "/runs/launched"
			if c.noSessionID {
				h.starter.sessionID = ""
			}
			h.cli.cfg.PermissionMode = "bypass"
			if c.presence {
				h.cli.paths.SlackPresencePath = filepath.Join(t.TempDir(), "presence.json")
				if _, err := slackengine.WritePresence(h.cli.paths.SlackPresencePath, slackengine.PresenceSlack, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			seed := orchengine.State{Phase: orchengine.PhaseIdle, Strand: c.seedStrand, LastHandoff: "/keep/me.md", SessionID: c.recorded, RunDir: "/runs/recorded", WatcherStopping: c.stopping}
			if c.note {
				seed.LastHandoff = filepath.Join(t.TempDir(), "handoff.md")
				if err := os.WriteFile(seed.LastHandoff, []byte("h"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if c.phase != "" {
				seed.Phase = c.phase
			}
			if c.roleCurrent {
				if err := orchengine.RenderRoleFile(h.cli.paths); err != nil {
					t.Fatal(err)
				}
				seed.LaunchedAt = time.Now()
			}
			seed.RoleRereadOwed, seed.RoleRereadOnLaunch = c.owed, c.owed
			saveSeedState(t, h, seed)
			if c.stopping {
				l, err := lock.AcquireWriteLock(h.cli.paths.WatchLockPath)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Release()
			}
			if c.stopFirst {
				if code, env := runVerb(t, h.cli.stopCmd()); code != 0 {
					t.Fatalf("stop exit = %d; env = %v", code, env)
				}
				h.strands.strands = nil
			}

			code, env := h.run(t)
			if code != 0 || env["prompt_source"] != c.wantSource || env["action"] != actionRelaunched {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			for key, want := range map[string]string{"hint": c.wantHint, "session_id": c.wantSessionID, "abandoned_session": c.wantAbandoned} {
				got, has := env[key].(string)
				if got != want || has != (want != "") {
					t.Errorf("report %s = %q (present %v); want %q", key, got, has, want)
				}
			}
			if warning, want := warningText(env), joinFailures(c.warning, c.wantWarning); warning != want {
				t.Errorf("warnings = %q; want %q", warning, want)
			}
			if len(h.starter.specs) != c.wantStarts || h.spawns != 1 {
				t.Fatalf("starts = %d, spawns = %d; want %d and 1", len(h.starter.specs), h.spawns, c.wantStarts)
			}
			first := h.starter.specs[0]
			if first.ResumeSessionID != c.wantResumeID || first.PermissionMode != "bypass" || !first.ForkSubagents {
				t.Errorf("first spec = %+v; want resume id %q, bypass and ForkSubagents", first, c.wantResumeID)
			}
			wantResumeRunDir := ""
			if c.wantResumeID != "" {
				wantResumeRunDir = "/runs/recorded"
			}
			if first.ResumeRunDir != wantResumeRunDir {
				t.Errorf("first spec ResumeRunDir = %q; want %q", first.ResumeRunDir, wantResumeRunDir)
			}
			launched := h.starter.specs[len(h.starter.specs)-1]
			// Every fresh launch's pointer names the role; a resume's does when the role may not be current.
			wantReread := c.wantSource != orchengine.SourceResume || !c.roleCurrent || c.phase != "" || c.owed
			switch c.wantSource {
			case orchengine.SourceResume:
				restart, err := orchengine.RenderRestartPrompt(h.cli.stencilsDir, h.cli.paths.RolePath, wantReread)
				if err != nil {
					t.Fatal(err)
				}
				wantPrompt := orchengine.WithPresence(h.cli.paths, restart)
				if !strings.HasPrefix(launched.Prompt, wantPrompt) || (c.presence && wantPrompt == restart) || !launched.SkipSkillLoadTurn {
					t.Errorf("resume spec = %+v; want the restart pointer %q, with the presence line when presence is slack, and no skill-load turn", launched, wantPrompt)
				}
				if names := strings.Contains(launched.Prompt, h.cli.paths.RolePath); names != wantReread {
					t.Errorf("prompt = %q names the role file %v; want it named only when a role file is newer than the launch, the phase is inside a cycle or a reread is owed", launched.Prompt, names)
				}
			case orchengine.SourceLastHandoff:
				resume, err := orchengine.RenderResumePrompt(h.cli.stencilsDir, h.cli.paths.RolePath, seed.LastHandoff)
				if err != nil {
					t.Fatal(err)
				}
				wantPrompt := orchengine.WithPresence(h.cli.paths, resume)
				if !strings.HasPrefix(launched.Prompt, wantPrompt) || (c.presence && wantPrompt == resume) || launched.ResumeSessionID != "" || launched.SkipSkillLoadTurn {
					t.Errorf("fresh spec = %+v; want the note %s named by %q, with the presence line when presence is slack, no resume id and a skill-load turn", launched, seed.LastHandoff, wantPrompt)
				}
			case orchengine.SourceFresh:
				wantPrompt, err := orchengine.RenderStartPrompt(h.cli.stencilsDir, h.cli.paths.RolePath)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(launched.Prompt, wantPrompt) || launched.ResumeSessionID != "" || launched.SkipSkillLoadTurn {
					t.Errorf("fresh spec = %+v; want the start stencil %q, no resume id and a skill-load turn", launched, wantPrompt)
				}
			}
			if strings.Contains(launched.Prompt, "Autonomy is") {
				t.Errorf("prompt = %q; want it to carry no autonomy line", launched.Prompt)
			}
			wantNote := "/keep/me.md"
			if c.note {
				wantNote = seed.LastHandoff
			}
			if st := h.state(t); st.Strand != "new-guid" || st.SessionID != c.wantSaved || st.RunDir != "/runs/launched" || st.LastHandoff != wantNote {
				t.Errorf("state = %+v; want LastHandoff %q kept, strand new-guid, session id %q and run dir /runs/launched", st, wantNote, c.wantSaved)
			}
			if st := h.state(t); st.RoleRereadOwed != wantReread || st.RoleRereadOnLaunch != wantReread {
				t.Errorf("RoleRereadOwed = %v, RoleRereadOnLaunch = %v; want both %v, owed until the launched session answers a pointer naming the role", st.RoleRereadOwed, st.RoleRereadOnLaunch, wantReread)
			}
		})
	}
}

// noTranscriptErr is a resume refusal for a session this machine holds no transcript of.
var noTranscriptErr = fmt.Errorf("shuttle: resume check: claudeengine: no transcript for that session: %w", shuttleengine.ErrNoTranscript)

func TestStart_ResumeOverALiveHolder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	held := &shuttleengine.SessionHeldError{SessionID: recordedTestSessionID, PID: 4242, TranscriptCopied: true, Err: errors.New("claudeengine: session held by live process 4242")}
	tests := []struct {
		name       string
		resumeErrs []error
		registered bool
		// registeredErr is the error the read of who registered the holder fails with.
		registeredErr error
		endErr        error
		wantCode      int
		wantAsked     []int
		wantEnds      int
		wantStarts    int
		wantError     []string
	}{
		{name: "ThisWorktreesOwnEarlierOrchIsEndedAndTheSameSessionResumed", resumeErrs: []error{held, nil}, registered: true, wantAsked: []int{4242}, wantEnds: 1, wantStarts: 2},
		{name: "AHolderLymDidNotRegisterRefusesNamingItsPIDAndLaunchesNothingFresh", resumeErrs: []error{held}, wantCode: 1, wantAsked: []int{4242}, wantStarts: 1, wantError: []string{"live process 4242", "lym beam start"}},
		{name: "AFailedEndOfTheOwnHolderRefusesAndLaunchesNothingFresh", resumeErrs: []error{held}, registered: true, endErr: errors.New("signal refused"), wantCode: 1, wantAsked: []int{4242}, wantEnds: 1, wantStarts: 1, wantError: []string{"signal refused", "lym beam start"}},
		{name: "AResumeThatFailsForAnotherCauseLaunchesNothingFresh", resumeErrs: []error{errors.New("pane never came up")}, wantCode: 1, wantStarts: 1, wantError: []string{"pane never came up", "lym beam start"}},
		{name: "AFailedReadOfWhoRegisteredTheHolderRefusesAndLaunchesNothingFresh", resumeErrs: []error{held}, registeredErr: errors.New("process table unreadable"), wantCode: 1, wantAsked: []int{4242}, wantStarts: 1, wantError: []string{"process table unreadable", "lym beam start"}},
		{name: "AResumeThatFailsAfterTheOwnHolderWasEndedLaunchesNothingFresh", resumeErrs: []error{held, held}, registered: true, wantCode: 1, wantAsked: []int{4242}, wantEnds: 1, wantStarts: 2, wantError: []string{"session held by live process 4242", "lym beam start"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.starter.resumeErrs = tt.resumeErrs
			var asked []int
			h.cli.orchRegistered = func(pid int) (bool, error) {
				asked = append(asked, pid)
				return tt.registered, tt.registeredErr
			}
			ends := 0
			h.cli.endOrch = func() ([]runproc.Ended, error) {
				ends++
				return nil, tt.endErr
			}
			saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, SessionID: recordedTestSessionID})

			code, env := h.run(t)

			if code != tt.wantCode {
				t.Fatalf("exit = %d; env = %v; want exit %d", code, env, tt.wantCode)
			}
			msg, _ := env["error"].(string)
			for _, want := range tt.wantError {
				if !strings.Contains(msg, want) {
					t.Errorf("error = %q; want it to name %q", msg, want)
				}
			}
			if !slices.Equal(asked, tt.wantAsked) || ends != tt.wantEnds {
				t.Errorf("registration asked for %v and ends = %d; want %v and %d", asked, ends, tt.wantAsked, tt.wantEnds)
			}
			if len(h.starter.specs) != tt.wantStarts {
				t.Fatalf("starts = %d; want %d", len(h.starter.specs), tt.wantStarts)
			}
			for i, spec := range h.starter.specs {
				if spec.ResumeSessionID != recordedTestSessionID {
					t.Errorf("started spec resumes %q; want every start to resume %q and none to launch fresh", spec.ResumeSessionID, recordedTestSessionID)
				}
				if wantCopied := i > 0; spec.TranscriptCopied != wantCopied {
					t.Errorf("start %d carries TranscriptCopied = %v; want %v, the held error's copy fact for a retry and none for the first start", i, spec.TranscriptCopied, wantCopied)
				}
			}
			if tt.wantCode != 0 {
				return
			}
			if env["session_id"] != recordedTestSessionID || env["prompt_source"] != orchengine.SourceResume {
				t.Errorf("report = %v; want the session %s resumed", env, recordedTestSessionID)
			}
			if st := h.state(t); st.SessionID != recordedTestSessionID {
				t.Errorf("state session id = %q; want %q kept", st.SessionID, recordedTestSessionID)
			}
		})
	}
}

func TestStart_RegistersTheLaunchedOrchProcess(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		holderPID      int
		holderErr      error
		registerErr    error
		wantRegistered []int
		wantWarning    string
	}{
		{name: "TheProviderProcessIsRegistered", holderPID: 777, wantRegistered: []int{777}},
		{name: "NoProviderProcessFoundWarns", wantWarning: "is not registered as this worktree's orch (the provider names no live process holding it)"},
		{name: "AHolderReadFailureIsNamedInTheWarning", holderErr: errors.New("process table unreadable"), wantWarning: "is not registered as this worktree's orch (process table unreadable)"},
		{name: "AFailedRegistrationWarns", holderPID: 777, registerErr: errors.New("disk full"), wantRegistered: []int{777}, wantWarning: "process 777 is not registered as this worktree's orch (disk full)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStartHarness(t)
			h.starter.holderPID = tt.holderPID
			h.starter.holderErr = tt.holderErr
			var registered []int
			h.cli.registerOrch = func(pid int) error {
				registered = append(registered, pid)
				return tt.registerErr
			}

			code, env := h.run(t)

			if code != 0 {
				t.Fatalf("exit = %d; env = %v", code, env)
			}
			if !slices.Equal(registered, tt.wantRegistered) {
				t.Errorf("registered = %v; want %v", registered, tt.wantRegistered)
			}
			warning := warningText(env)
			if (warning == "") != (tt.wantWarning == "") || !strings.Contains(warning, tt.wantWarning) {
				t.Errorf("warnings = %q; want %q", warning, tt.wantWarning)
			}
		})
	}
}
