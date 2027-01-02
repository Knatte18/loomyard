// harness_test.go holds the untagged start harness and verb runner, one CLI fake under both entry points.

package orchcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/spf13/cobra"
)

// fakeAdd is one AddStrand call a fakeStrands recorded, with the guid it answered.
type fakeAdd struct {
	spec reedengine.AddSpec
	guid string
}

// fakeReplace is one ReplaceStrand call a fakeStrands recorded, with the guid it replaced and the guid it answered.
type fakeReplace struct {
	replaced string
	spec     reedengine.AddSpec
	guid     string
}

// fakeStrands is a strandOps over a fixed strand list that records removals, adds and replaces.
type fakeStrands struct {
	strands  []reedengine.StrandStatus
	removed  []string
	added    []fakeAdd
	replaced []fakeReplace
	// addErr, when set, is what AddStrand returns instead of adding.
	addErr error
	// calls, when set, receives "add", "replace" and "remove" as they happen.
	calls *[]string
	// after, when non-nil, is the list Strands answers from its second call on.
	after        []reedengine.StrandStatus
	strandsCalls int
	// onRemove, when set, runs in RemoveStrand before it records the removal.
	onRemove func()
}

func (f *fakeStrands) Strands() ([]reedengine.StrandStatus, error) {
	f.strandsCalls++
	if f.after != nil && f.strandsCalls >= 2 {
		return f.after, nil
	}
	return f.strands, nil
}

func (f *fakeStrands) RemoveStrand(guid, _ string) error {
	if f.onRemove != nil {
		f.onRemove()
	}
	if f.calls != nil {
		*f.calls = append(*f.calls, "remove")
	}
	f.removed = append(f.removed, guid)
	return nil
}

func (f *fakeStrands) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	if f.calls != nil {
		*f.calls = append(*f.calls, "add")
	}
	if f.addErr != nil {
		return reedengine.Strand{}, f.addErr
	}
	guid := "added-" + spec.NameOverride
	f.added = append(f.added, fakeAdd{spec: spec, guid: guid})
	return reedengine.Strand{GUID: guid}, nil
}

func (f *fakeStrands) ReplaceStrand(guid string, spec reedengine.AddSpec) (reedengine.Strand, error) {
	if f.calls != nil {
		*f.calls = append(*f.calls, "replace")
	}
	replacement := "replaced-" + spec.NameOverride
	f.replaced = append(f.replaced, fakeReplace{replaced: guid, spec: spec, guid: replacement})
	return reedengine.Strand{GUID: replacement}, nil
}

// newTestCLI builds a receiver over a temporary Paths and the given fake.
func newTestCLI(t *testing.T, fake *fakeStrands) *orchCLI {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "orch")
	return &orchCLI{
		cfg:        orchengine.Config{ThresholdTokens: 1234},
		orchSkills: []string{"scribe:prose"},
		strands:    fake,
		// The record is absent until a test writes it with pauserecord.Update.
		pauseRecordPath: filepath.Join(filepath.Dir(dir), "pause", pauserecord.RecordFileName),
		engines:         shuttleengine.NewEngineSet("claude", map[string]shuttleengine.Engine{"claude": claudeengine.New()}),
		newCreel:        func() (orchengine.Creel, error) { return &fakeCreel{}, nil },
		spawnWatcher:    func() error { return nil },
		reapInherited:   func() {},
		// The synthetic location holds no git worktree list to tell the prime by, so the prime's fixed name stands in.
		fixedOrchStrandName: func() (string, error) { return "tst:orch", nil },
		// A short wait keeps a stop that finds start.lock held from waiting out the production minute.
		startLockWait: 100 * time.Millisecond,
		paths: orchengine.Paths{
			Dir:              dir,
			StatePath:        filepath.Join(dir, "state.json"),
			StateLockPath:    filepath.Join(dir, "state.json.lock"),
			WatchLockPath:    filepath.Join(dir, "watch.lock"),
			StartLockPath:    filepath.Join(dir, "start.lock"),
			StopLockPath:     filepath.Join(dir, "stop.lock"),
			CycleRequestPath: filepath.Join(dir, "cycle-request"),
		},
	}
}

// runVerb executes cmd as a root command and decodes its single JSON envelope.
func runVerb(t *testing.T, cmd *cobra.Command) (int, map[string]any) {
	t.Helper()
	var out bytes.Buffer
	// An empty, non-nil slice keeps cobra from reading the test binary's own flags as arguments.
	code := clihelp.Execute(cmd, &out, []string{})
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("output %q is not one JSON object: %v", out.String(), err)
	}
	return code, env
}

// requestedAt is the request time requestAt writes, and requestedAtText its RFC 3339 UTC spelling in an envelope.
var requestedAt = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

const requestedAtText = "2026-10-01T12:00:00Z"

// requestAt writes a cycle request of mode made at requestedAt.
func requestAt(t *testing.T, c *orchCLI, mode string) {
	t.Helper()
	if err := orchengine.RequestCycle(c.paths, mode, requestedAt); err != nil {
		t.Fatal(err)
	}
}

// pauseHubAt writes a live hub entry into the pause record, paused at requestedAt.
func pauseHubAt(t *testing.T, c *orchCLI) {
	t.Helper()
	entry := pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: requestedAt, GraceEnd: requestedAt.Add(30 * time.Second)}
	_, err := pauserecord.Update(c.pauseRecordPath, requestedAt, func(r *pauserecord.Record) error {
		r.Live = append(r.Live, entry)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// fakeStarter records the specs it is asked to start.
// It answers a fixed guid, warning, holder pid and carry-over count, and the resumed session id or else sessionID.
type fakeStarter struct {
	specs     []shuttleengine.Spec
	guid      string
	sessionID string
	warning   string
	err       error
	// resumeErr, when set, is returned only for a spec whose ResumeSessionID is set,
	// so a resume fails and the fresh launch after it succeeds.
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

// scriptedCreel is a recording fake of creel.
// Its withdraws and releases answer the errors and withdrawn messages a test scripts, one per call in call order.
// Every call is recorded as "<method>:<receiver>" in two lists.
// One is the fake's own, and the other is order, the harness's order of start's calls.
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
	// claims, when set, wires the prime claim to answer each call with the next entry, the last one repeating;
	// claimCalls counts the calls.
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

// newStartHarness returns a harness over a temporary hub whose fake strand list holds strands.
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

// harnessRunsWindowTitle is the title the harness's runsWindowTitle answers.
// It is distinct from every title the production func computes,
// so a spec carrying it proves the func's answer reached the spec.
const harnessRunsWindowTitle = "harness-runs-window"

// run brings the beam up and decodes the report as the envelope a verb would print.
// It asks for Prepare unless the test set prepareOff.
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

// state returns the orch state the state file holds.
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
