// cardfixer_test.go covers the card fixer of the detached runner.
// It checks which requests hand a red verdict to a cold fixer, and the earlier-commit list the fixer reads.
// It also checks the runner's fixer phase over a scripted gate tree and a scripted fixer.

package gatecli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHandsOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cfg := gateslot.Config{Gates: map[string]gateslot.GateKey{"card": {Fixer: "sonnet[medium]"}, "batch": {}}}
	card := []string{"--gate=card", "--card=1"}
	tests := []struct {
		name    string
		request detachRequest
		slug    string
		wantKey string
		want    bool
	}{
		{"CardKeyWithAFixer", detachRequest{Verb: verbTest, Args: card, Role: "implementer"}, "task", "card", true},
		{"RoleOfAnOlderFront", detachRequest{Verb: verbTest, Args: card}, "task", "card", true},
		{"GateFixerRole", detachRequest{Verb: verbTest, Args: card, Role: "gate-fixer"}, "task", "", false},
		{"NumberedGateFixerRole", detachRequest{Verb: verbTest, Args: card, Role: "gate-fixer-2"}, "task", "", false},
		{"VerifyFixerRole", detachRequest{Verb: verbTest, Args: card, Role: "verify-fixer"}, "task", "", false},
		{"NoGateWord", detachRequest{Verb: verbTest, Args: []string{"--card=1"}}, "task", "", false},
		{"KeyWithoutAFixer", detachRequest{Verb: verbTest, Args: []string{"--gate=batch", "--card=1"}}, "task", "", false},
		{"UnknownKey", detachRequest{Verb: verbTest, Args: []string{"--gate=other"}}, "task", "", false},
		{"EmptySlug", detachRequest{Verb: verbTest, Args: card}, "", "", false},
		{"CardVerifyVerb", detachRequest{Verb: verbCardVerify, Args: []string{"1"}}, "task", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key, got := handsOff(tt.request, cfg, tt.slug)
			if got != tt.want || key != tt.wantKey {
				t.Errorf("handsOff() = %q, %v; want %q, %v", key, got, tt.wantKey, tt.want)
			}
		})
	}
}

func TestRenderEarlierCommits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	move := fabricengine.LineCommit{SHA: "0123456789abcdef0123", Message: "Move the write to its own file\n\nBody line."}
	records := fabricengine.LineCommit{SHA: "fedcba9876543210fedc", Message: "Record the run", RecordsOnly: true}
	fix := fabricengine.LineCommit{SHA: "1111111111112222", Message: "fix: allow the moved write"}
	tests := []struct {
		name string
		line []fabricengine.LineCommit
		want string
	}{
		{"NoCommits", nil, "none"},
		{"RecordsOnlyCommitsAlone", []fabricengine.LineCommit{records}, "none"},
		{"CodeCommitsInLineOrder", []fabricengine.LineCommit{move, records, fix}, "- `0123456789ab` Move the write to its own file\n- `111111111111` fix: allow the moved write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := renderEarlierCommits(tt.line); got != tt.want {
				t.Errorf("renderEarlierCommits() = %q; want %q", got, tt.want)
			}
		})
	}
}

// earlierCommitsOfRig is the earlier-commit list that the fixer in these tests receives.
const earlierCommitsOfRig = "- `0123456789ab` Move the allowlisted write to its own file"

// fakeCardFixer is a scripted fixer.
// It records the spec it is handed and the phase the run was in at its spawn and at its first wait,
// and it answers each call as its fields say.
type fakeCardFixer struct {
	run detachRun

	spawnErr error
	awaitErr error
	stopErr  error
	// result is the answer of a wait; a zero Status answers StatusRunning.
	result gatefixer.Result
	// beforeAwait, when set, runs at the first wait.
	beforeAwait func()

	mu           sync.Mutex
	specs        []gatefixer.Spec
	phaseAtSpawn string
	phaseAtAwait string
	stopped      []string
	awaited      bool
	awaitedGuids []string
}

// Returns the state the run's phase file holds.
func (f *fakeCardFixer) phase() string {
	phase, _ := readRunFile[runPhase](f.run.path(phaseFile))
	return phase.State
}

// Records spec and the run's phase, then answers as the fake's fields say.
func (f *fakeCardFixer) SpawnOrAttach(store gatefixer.Store, spec gatefixer.Spec) (*gatefixer.Record, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	f.phaseAtSpawn = f.phase()
	if f.spawnErr != nil {
		return nil, false, f.spawnErr
	}
	record := &gatefixer.Record{StrandGUID: "strand-1", SpawnedAt: "2026-01-01T00:00:00Z", ReportPath: spec.ReportPath, ReplyPath: spec.ReplyPath}
	if err := store.Save(record); err != nil {
		return nil, false, err
	}
	return record, true, nil
}

// Records the phase at the first wait, then answers as the fake's fields say.
// A result with no status answers running.
func (f *fakeCardFixer) Await(rec *gatefixer.Record, _, _ time.Duration) (*gatefixer.Result, error) {
	f.mu.Lock()
	first := !f.awaited
	f.awaited = true
	f.awaitedGuids = append(f.awaitedGuids, rec.StrandGUID)
	if first {
		f.phaseAtAwait = f.phase()
	}
	f.mu.Unlock()
	if first && f.beforeAwait != nil {
		f.beforeAwait()
	}
	if f.awaitErr != nil {
		return nil, f.awaitErr
	}
	result := f.result
	if result.Status == "" {
		// A running answer comes after a short tick, so repeated waits do not spin.
		time.Sleep(10 * time.Millisecond)
		result.Status = gatefixer.StatusRunning
	}
	return &result, nil
}

// Records the record's strand as stopped, then answers as the fake's fields say.
func (f *fakeCardFixer) Stop(rec *gatefixer.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, rec.StrandGUID)
	return f.stopErr
}

// fixerRig is one run directory under a key directory.
// It holds the scripted gate tree, fixer, stopper and tree-identity seam.
type fixerRig struct {
	t       *testing.T
	run     detachRun
	keyDir  string
	store   keyFixerStore
	fixer   *fakeCardFixer
	stencil string

	// on and kitErr are what the card fixer lookup answers.
	on     bool
	kitErr error
	// engine is the name of the prompt engine the fixer is given.
	engine string
	// codes are the exit codes of the gate calls in order; the last repeats.
	codes []int
	calls atomic.Int32
	// treeAtCall holds the tree record found on disk when each gate call ran.
	treeMu     sync.Mutex
	treeAtCall []treeRecord
	// recordStatusAtCall holds the status of the key directory's fixer record when each gate call ran;
	// empty means live or absent.
	recordStatusAtCall []string
	// silent makes a gate call exit without writing a failure report, as a refusal does.
	silent bool
	// closing is written after the failure report of every gate call, as the closing line a call ends with.
	closing string
	// abandonRerun makes the lease pass during the second gate call, which then runs until it is cancelled.
	abandonRerun bool

	stopperErr   error
	stoppedGuids []string
	treeDirs     []string
	// callsAtFormat holds how many gate calls had run each time the fixer's files were formatted.
	callsAtFormat []int32
	// contentReads counts the reads of the worktree's content.
	// The first finds `card.go` uncommitted, and later ones find it changed beside a new `fixed.go`.
	contentReads int
}

var identityAfterFix = treeRecord{Tree: "tree-after-fix", Dirty: []string{"fixed.go"}}

// Returns a rig for a new run with a live lease.
// Its gate calls exit with the codes in order, the last one repeating; its fixer answers done.
func newFixerRig(t *testing.T, codes ...int) *fixerRig {
	t.Helper()
	keyDir := t.TempDir()
	run := detachRun{dir: filepath.Join(keyDir, "run-1")}
	if err := os.Mkdir(run.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeLiveLease(t, run)
	return &fixerRig{t: t, run: run, keyDir: keyDir, store: keyFixerStore{dir: keyDir}, fixer: &fakeCardFixer{run: run, result: gatefixer.Result{Status: gatefixer.StatusDone, Reply: "FIXER REPLY"}}, stencil: stencilkit.Seed(t), on: true, engine: "claude", codes: codes}
}

// Returns the rig's gate command tree; its `test` command exits with the rig's codes, in order.
func (r *fixerRig) gateTree() *cobra.Command {
	root := &cobra.Command{Use: "gate", Args: cobra.ArbitraryArgs}
	root.AddCommand(&cobra.Command{
		Use:                "test",
		Args:               cobra.ArbitraryArgs,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, _ []string) error {
			call := int(r.calls.Add(1))
			tree, _ := readRunFile[treeRecord](r.run.path(treeFile))
			r.treeMu.Lock()
			r.treeAtCall = append(r.treeAtCall, tree)
			record, _ := readRunFile[gatefixer.Record](filepath.Join(r.keyDir, fixerRecordFile))
			r.recordStatusAtCall = append(r.recordStatusAtCall, record.Status)
			r.treeMu.Unlock()
			if !r.silent {
				_, _ = cmd.ErrOrStderr().Write([]byte("failure report " + string(rune('0'+call)) + "\n" + r.closing))
			}
			if r.abandonRerun && call == 2 {
				if err := r.run.expireLease(time.Now()); err != nil {
					r.t.Error(err)
				}
				<-cmd.Context().Done()
			}
			code := r.codes[min(call, len(r.codes))-1]
			clihelp.SetExit(cmd.Context(), code)
			return nil
		},
	})
	return root
}

// Returns the run's seams, backed by the rig's fields: the card fixer lookup, the fixer stopper and the tree identity.
func (r *fixerRig) seams() detachSeams {
	var leaseReadPeriod time.Duration
	if r.abandonRerun {
		leaseReadPeriod = 10 * time.Millisecond
	}
	return detachSeams{
		leaseReadPeriod: leaseReadPeriod,
		cardFixer: func(detachRequest) (cardFixerKit, bool, error) {
			if r.kitErr != nil || !r.on {
				return cardFixerKit{}, false, r.kitErr
			}
			format := func(context.Context, treeRecord, treeRecord) bool {
				r.callsAtFormat = append(r.callsAtFormat, r.calls.Load())
				return true
			}
			content := func() (worktreeContent, error) {
				r.contentReads++
				if r.contentReads == 1 {
					return worktreeContent{Tree: "head", Uncommitted: map[string]string{"card.go": "by the card", "kept.go": "by the card"}}, nil
				}
				return worktreeContent{Tree: "head", Uncommitted: map[string]string{"card.go": "by the fixer", "kept.go": "by the card", "fixed.go": "by the fixer"}}, nil
			}
			return cardFixerKit{fixer: r.fixer, timeout: time.Minute, worktreeRoot: "/work", stencilsDir: r.stencil, engine: r.engine, earlierCommits: func() string { return earlierCommitsOfRig }, content: content, format: format}, true, nil
		},
		fixerStopper: func(detachRequest) (func(string) error, error) {
			return func(guid string) error {
				r.stoppedGuids = append(r.stoppedGuids, guid)
				return r.stopperErr
			}, nil
		},
		treeIdentity: func(dir string) treeRecord {
			r.treeDirs = append(r.treeDirs, dir)
			return identityAfterFix
		},
	}
}

// Runs request in the rig's run with the rig's gate and seams, and returns its exit.
func (r *fixerRig) runRequest(request detachRequest) detachExit {
	r.t.Helper()
	return r.run.runWithFixer(context.Background(), request, r.gateTree, r.seams())
}

// Returns the contents of the run's stderr file.
func (r *fixerRig) stderr() string {
	r.t.Helper()
	data, err := os.ReadFile(r.run.path(stderrFile))
	if err != nil {
		r.t.Fatalf("read the run's stderr: %v", err)
	}
	return string(data)
}

// Returns the fixer record saved in the key directory.
func (r *fixerRig) storedRecord() gatefixer.Record {
	r.t.Helper()
	record, found := readRunFile[gatefixer.Record](filepath.Join(r.keyDir, fixerRecordFile))
	if !found {
		r.t.Fatal("the key directory holds no fixer record")
	}
	return record
}

func TestRunWithFixer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	request := detachRequest{Verb: verbTest, Args: []string{"--gate=card", "--card=3-core", "--card=4"}, Cwd: "/work", Role: "implementer"}
	liveRecord := &gatefixer.Record{StrandGUID: "old-strand", SpawnedAt: "2026-01-01T00:00:00Z"}

	t.Run("GreenCallSpawnsNone", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 0)
		if exit := rig.runRequest(request); exit != (detachExit{}) {
			t.Errorf("exit = %+v; want a pass", exit)
		}
		if len(rig.fixer.specs) != 0 || rig.calls.Load() != 1 {
			t.Errorf("spawned %d fixers over %d gate calls; want none over one", len(rig.fixer.specs), rig.calls.Load())
		}
	})

	t.Run("RedCallIsFixedAndRerun", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 1, 2)
		exit := rig.runRequest(request)
		if exit != (detachExit{Code: 2}) {
			t.Errorf("exit = %+v; want the re-run's code 2", exit)
		}
		if len(rig.fixer.specs) != 1 || rig.calls.Load() != 2 {
			t.Fatalf("spawned %d fixers over %d gate calls; want one over two", len(rig.fixer.specs), rig.calls.Load())
		}
		if rig.fixer.phaseAtSpawn != phaseFixing {
			t.Errorf("phase at the spawn = %q; want %q", rig.fixer.phaseAtSpawn, phaseFixing)
		}

		spec := rig.fixer.specs[0]
		noParent, err := parentdirective.Directive(rig.stencil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"lym gate test --gate=card --card=3-core --card=4", "3-core, 4", rig.run.path("reply/" + fixerReplyFile), "/work", noParent, earlierCommitsOfRig} {
			if !strings.Contains(string(spec.Prompt), want) {
				t.Errorf("the fixer's prompt lacks %q", want)
			}
		}
		if spec.Role != gatefixer.RoleGateFixer || spec.ReplyPath != rig.run.path("reply/"+fixerReplyFile) || spec.Timeout != time.Minute {
			t.Errorf("spec = role %q, reply %q, timeout %v; want the gate fixer role, the run's reply file and the kit's timeout", spec.Role, spec.ReplyPath, spec.Timeout)
		}
		if spec.PromptEngine != "claude" {
			t.Errorf("spec.PromptEngine = %q; want %q, the engine the kit names", spec.PromptEngine, "claude")
		}
		report, err := os.ReadFile(rig.run.path(fixerReportFile))
		if err != nil || string(report) != "failure report 1\n" {
			t.Errorf("fixer report = %q, %v; want the first run's stderr", report, err)
		}

		stderr := rig.stderr()
		if !strings.Contains(stderr, "failure report 2") || strings.Contains(stderr, "failure report 1") {
			t.Errorf("stderr = %q; want the re-run's report alone", stderr)
		}
		_, afterReport, _ := strings.Cut(stderr, "## Cold fixer reply\n")
		if mark, _, found := strings.Cut(afterReport, "FIXER REPLY"); !found || !strings.Contains(mark, "earlier, failed run") {
			t.Errorf("stderr = %q; want the fixer's reply after the report, marked as describing the earlier run", stderr)
		}
		if line := "the files the cold fixer changed, read from the worktree: `card.go`, `fixed.go`\n"; !strings.Contains(stderr, line) {
			t.Errorf("stderr = %q; want it to hold %q", stderr, line)
		}
		if got := rig.treeAtCall[1]; got.Tree != identityAfterFix.Tree || len(got.Dirty) != 1 || got.Dirty[0] != "fixed.go" {
			t.Errorf("tree record at the re-run = %+v; want the identity the seam answered", got)
		}
		if len(rig.callsAtFormat) != 1 || rig.callsAtFormat[0] != 1 {
			t.Errorf("gate calls run at each formatting = %v; want one formatting, between the red run and the re-run", rig.callsAtFormat)
		}
		if len(rig.treeDirs) != 2 || rig.treeDirs[0] != "/work" || rig.treeDirs[1] != "/work" {
			t.Errorf("tree identity read in %v; want the kit's worktree root before and after the formatting", rig.treeDirs)
		}
		if record := rig.storedRecord(); record.Status != gatefixer.StatusDone {
			t.Errorf("fixer record status = %q; want %q", record.Status, gatefixer.StatusDone)
		}
		if len(rig.recordStatusAtCall) != 2 || rig.recordStatusAtCall[1] != "" {
			t.Errorf("fixer record status at each gate call = %q; want it still live at the re-run", rig.recordStatusAtCall)
		}
	})

	t.Run("CodexKitRendersTheCodexPrompt", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 1, 0)
		rig.engine = "codex"
		rig.runRequest(request)
		if len(rig.fixer.specs) != 1 {
			t.Fatalf("spawned %d fixers; want one", len(rig.fixer.specs))
		}
		spec := rig.fixer.specs[0]
		if spec.PromptEngine != "codex" {
			t.Errorf("spec.PromptEngine = %q; want %q, the engine the kit names", spec.PromptEngine, "codex")
		}
		stencilkit.RequireEditDirectiveOf(t, rig.stencil, string(spec.Prompt), "codex", "claude")
	})

	t.Run("NonZeroExitWithNoStderrSpawnsNone", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 1)
		rig.silent = true
		if exit := rig.runRequest(request); exit != (detachExit{Code: 1}) {
			t.Errorf("exit = %+v; want the first exit", exit)
		}
		if len(rig.fixer.specs) != 0 || rig.calls.Load() != 1 {
			t.Errorf("spawned %d fixers over %d gate calls; want none over one", len(rig.fixer.specs), rig.calls.Load())
		}
		if stderr := rig.stderr(); stderr != "" {
			t.Errorf("stderr = %q; want it empty, so the guard is what stopped the hand-off", stderr)
		}
	})

	for _, unjudged := range []struct {
		name    string
		code    int
		closing string
		// wantFixers is how many fixers the red run gets, each followed by a re-run of the gate.
		wantFixers int
	}{
		{name: "RunnerCrashLineSpawnsNone", code: 134, closing: lineOf(gateslot.CauseRunnerCrash, "tier1 (exit 134, SIGABRT)")},
		{name: "MemoryPressureLineSpawnsNone", code: 1, closing: lineOf(gateslot.CauseMemoryPressure, "tier1 (exit 1)")},
		{name: "PrebuiltLostLineSpawnsNone", code: 1, closing: lineOf(gateslot.CausePrebuiltLost, "tier1 (exit 1)")},
		{name: "FarmFaultLineSpawnsNone", code: 1, closing: lineOf(gateslot.CauseFarmFault, "tier1 (not run)")},
		{name: "MissingToolchainLineSpawnsNone", code: 127, closing: lineOf(gateslot.CauseMissingToolchain, "build (exit 127, cargo not found)")},
		{name: "ConfigRefusalLineSpawnsOne", code: 1, closing: lineOf(gateslot.CauseConfigRefused, `scope "newer"`), wantFixers: 1},
		{name: "BudgetOnlyLineSpawnsNone", code: 1, closing: "budget findings: example.com/m/slow; other failures: none; way forward: cut the tests"},
	} {
		t.Run(unjudged.name, func(t *testing.T) {
			t.Parallel()
			rig := newFixerRig(t, unjudged.code, unjudged.code)
			rig.closing = unjudged.closing + "\n"
			if exit := rig.runRequest(request); exit != (detachExit{Code: unjudged.code}) {
				t.Errorf("exit = %+v; want the exit %d", exit, unjudged.code)
			}
			if len(rig.fixer.specs) != unjudged.wantFixers || int(rig.calls.Load()) != 1+unjudged.wantFixers {
				t.Errorf("spawned %d fixers over %d gate calls; want %d over %d", len(rig.fixer.specs), rig.calls.Load(), unjudged.wantFixers, 1+unjudged.wantFixers)
			}
			if stderr := rig.stderr(); strings.Contains(stderr, "Cold fixer reply") != (unjudged.wantFixers > 0) {
				t.Errorf("stderr = %q; want a fixer reply only from a spawned fixer, %d here", stderr, unjudged.wantFixers)
			}
		})
	}

	t.Run("BudgetLineBesideAFailureSpawnsAFixerWhoseReportLeavesItOut", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 1, 1)
		rig.closing = "budget findings: example.com/m/slow; other failures: stand; way forward: cut the tests\n"
		rig.runRequest(request)
		if len(rig.fixer.specs) != 1 {
			t.Fatalf("spawned %d fixers; want one for the failure beside the budget line", len(rig.fixer.specs))
		}
		if report, err := os.ReadFile(rig.run.path(fixerReportFile)); err != nil || string(report) != "failure report 1\n" {
			t.Errorf("fixer report = %q, %v; want the first run's stderr without its budget line", report, err)
		}
	})

	t.Run("DeadFixerCarriesTheDeadNote", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 1, 1)
		rig.fixer.result = gatefixer.Result{Status: gatefixer.StatusDead, DeadReason: gatefixer.DeadReasonAsking}
		if exit := rig.runRequest(request); exit != (detachExit{Code: 1}) {
			t.Errorf("exit = %+v; want the re-run's code 1", exit)
		}
		if stderr := rig.stderr(); !strings.Contains(stderr, "ended without a reply (asking)") || !strings.Contains(stderr, "left uncommitted is in the worktree") {
			t.Errorf("stderr = %q; want the dead note naming the reason and the uncommitted change", stderr)
		}
		if record := rig.storedRecord(); record.Status != gatefixer.StatusDead || record.DeadReason != gatefixer.DeadReasonAsking {
			t.Errorf("fixer record = %q %q; want dead for asking", record.Status, record.DeadReason)
		}
	})

	for _, tt := range []struct {
		name string
		// cardWork is the dirty paths of the tree the red run judged.
		cardWork []string
		// abandonRerun makes the lease pass during a re-run.
		abandonRerun bool
		want         detachExit
		// wantCalls is how many gate calls run; one means the fixer's edits end the call before a re-run.
		wantCalls int32
		// wantLine reports whether stderr names the fixer's uncommitted edit outside the card's work.
		wantLine bool
		// wantGoneLine reports whether stderr names card work the fixer committed or reverted.
		wantGoneLine bool
	}{
		{name: "FixerEditLeftUncommittedOutsideTheCardsWorkEndsTheCall", cardWork: nil, want: detachExit{Code: 1}, wantCalls: 1, wantLine: true},
		{name: "FixerEditLeftUncommittedIsNamedWhenARerunWouldBeAbandoned", cardWork: nil, abandonRerun: true, want: detachExit{Code: 1}, wantCalls: 1, wantLine: true},
		{name: "FixerEditInsideTheCardsWorkLeavesThePassStanding", cardWork: []string{"fixed.go"}, want: detachExit{}, wantCalls: 2},
		{name: "CardWorkTheFixerCommittedOrRevertedEndsTheCall", cardWork: []string{"fixed.go", "gone.go"}, want: detachExit{Code: 1}, wantCalls: 1, wantGoneLine: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rig := newFixerRig(t, 1, 0)
			rig.abandonRerun = tt.abandonRerun
			rig.run.rewriteTreeIdentity(treeRecord{Tree: "tree-before-fix", Dirty: tt.cardWork})

			if exit := rig.runRequest(request); exit != tt.want {
				t.Errorf("exit = %+v; want %+v", exit, tt.want)
			}
			if calls := rig.calls.Load(); calls != tt.wantCalls {
				t.Errorf("gate calls = %d; want %d", calls, tt.wantCalls)
			}
			if tree, _ := readRunFile[treeRecord](rig.run.path(treeFile)); !reflect.DeepEqual(tree, identityAfterFix) {
				t.Errorf("tree record after the run = %+v; want the tree the fixer left, %+v", tree, identityAfterFix)
			}
			if stderr := rig.stderr(); !strings.Contains(stderr, "FIXER REPLY") || strings.Contains(stderr, earlierReplyLine) != (tt.wantCalls == 2) {
				t.Errorf("stderr = %q; want the fixer's reply, marked as older than the report only after a re-run", stderr)
			}
			line := "the cold fixer left edits uncommitted outside the card's uncommitted work: `fixed.go`"
			if got := strings.Contains(rig.stderr(), line); got != tt.wantLine {
				t.Errorf("stderr holds %q = %v; want %v:\n%s", line, got, tt.wantLine, rig.stderr())
			}
			goneLine := "the cold fixer committed or reverted the card's uncommitted work: `gone.go`"
			if got := strings.Contains(rig.stderr(), goneLine); got != tt.wantGoneLine {
				t.Errorf("stderr holds %q = %v; want %v:\n%s", goneLine, got, tt.wantGoneLine, rig.stderr())
			}
		})
	}

	t.Run("LiveFixerOfAnEarlierRunLeavingEditsOutsideTheCardsWorkEndsTheCall", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 0)
		earlier := detachRun{dir: filepath.Join(rig.keyDir, "run-0")}
		if err := os.Mkdir(earlier.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		earlier.rewriteTreeIdentity(treeRecord{Tree: "tree-before-fix", Dirty: []string{"card.go"}})
		earlierRecord := &gatefixer.Record{StrandGUID: "old-strand", SpawnedAt: "2026-01-01T00:00:00Z", ReportPath: earlier.path(fixerReportFile)}
		if err := rig.store.Save(earlierRecord); err != nil {
			t.Fatal(err)
		}
		if exit := rig.runRequest(request); exit != (detachExit{Code: 1}) {
			t.Errorf("exit = %+v; want exit 1", exit)
		}
		if rig.calls.Load() != 0 {
			t.Errorf("gate calls = %d; want the gate not to run over a fixer's uncommitted edits", rig.calls.Load())
		}
		if tree, _ := readRunFile[treeRecord](rig.run.path(treeFile)); !reflect.DeepEqual(tree, identityAfterFix) {
			t.Errorf("tree record after the run = %+v; want the tree the fixer left, %+v", tree, identityAfterFix)
		}
		line := "the cold fixer left edits uncommitted outside the card's uncommitted work: `fixed.go`"
		if stderr := rig.stderr(); !strings.Contains(stderr, line) {
			t.Errorf("stderr = %q; want it to hold %q", stderr, line)
		}
	})

	t.Run("SpawnErrorEndsWithTheFirstVerdict", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 3)
		rig.fixer.spawnErr = errors.New("provider would not start")
		if exit := rig.runRequest(request); exit != (detachExit{Code: 3}) {
			t.Errorf("exit = %+v; want the first verdict's code 3", exit)
		}
		stderr := rig.stderr()
		for _, want := range []string{"failure report 1", "provider would not start", "no cold fixer ran"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr = %q; want it to hold %q", stderr, want)
			}
		}
		if rig.calls.Load() != 1 {
			t.Errorf("gate calls = %d; want the first run alone", rig.calls.Load())
		}
	})

	for _, tt := range []struct {
		name   string
		on     bool
		kitErr error
	}{
		{"TurnedDownRequestSpawnsNone", false, nil},
		{"CardFixerErrorSpawnsNone", false, errors.New("config unreadable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rig := newFixerRig(t, 1)
			rig.on, rig.kitErr = tt.on, tt.kitErr
			if exit := rig.runRequest(request); exit != (detachExit{Code: 1}) {
				t.Errorf("exit = %+v; want the first verdict", exit)
			}
			if len(rig.fixer.specs) != 0 || rig.calls.Load() != 1 {
				t.Errorf("spawned %d fixers over %d gate calls; want none over one", len(rig.fixer.specs), rig.calls.Load())
			}
		})
	}

	t.Run("LiveRecordIsWaitedOnBeforeTheGateRuns", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 0)
		if err := rig.store.Save(liveRecord); err != nil {
			t.Fatal(err)
		}
		var callsAtWait int32 = -1
		rig.fixer.beforeAwait = func() { callsAtWait = rig.calls.Load() }
		if exit := rig.runRequest(request); exit != (detachExit{}) {
			t.Errorf("exit = %+v; want a pass", exit)
		}
		if rig.fixer.phaseAtAwait != phaseFixing || callsAtWait != 0 {
			t.Errorf("at the wait phase = %q with %d gate calls; want %q before any", rig.fixer.phaseAtAwait, callsAtWait, phaseFixing)
		}
		if len(rig.fixer.specs) != 0 || len(rig.fixer.awaitedGuids) != 1 || rig.fixer.awaitedGuids[0] != "old-strand" {
			t.Errorf("spawned %d, waited on %v; want a wait on the old strand and no spawn", len(rig.fixer.specs), rig.fixer.awaitedGuids)
		}
		if record := rig.storedRecord(); record.Status != gatefixer.StatusDone {
			t.Errorf("fixer record status = %q; want %q", record.Status, gatefixer.StatusDone)
		}
	})

	for _, tt := range []struct {
		name     string
		on       bool
		awaitErr error
	}{
		{"NoKitStopsTheStrand", false, nil},
		{"FailedWaitStopsTheStrand", true, errors.New("events unreadable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rig := newFixerRig(t, 0)
			rig.on = tt.on
			rig.fixer.awaitErr = tt.awaitErr
			record := *liveRecord
			record.ReportPath = filepath.Join(rig.keyDir, "run-0", fixerReportFile)
			if err := rig.store.Save(&record); err != nil {
				t.Fatal(err)
			}
			if exit := rig.runRequest(request); exit != (detachExit{}) {
				t.Errorf("exit = %+v; want a pass", exit)
			}
			// The files are named only with a card fixer, which holds the worktree they are in.
			line := "the files changed since the cold fixer of an earlier run started"
			if got := strings.Contains(rig.stderr(), line); got != tt.on {
				t.Errorf("stderr holds %q = %v; want %v:\n%s", line, got, tt.on, rig.stderr())
			}
			if len(rig.stoppedGuids) != 1 || rig.stoppedGuids[0] != "old-strand" {
				t.Errorf("stopped %v; want the old strand through the stopper", rig.stoppedGuids)
			}
			if record := rig.storedRecord(); record.Status != gatefixer.StatusDead || record.DeadReason != gatefixer.DeadReasonDied {
				t.Errorf("fixer record = %q %q; want dead, died", record.Status, record.DeadReason)
			}
			if len(rig.fixer.specs) != 0 || rig.calls.Load() != 1 {
				t.Errorf("spawned %d fixers over %d gate calls; want none over one", len(rig.fixer.specs), rig.calls.Load())
			}
		})
	}

	for _, tt := range []struct {
		name string
		// unreadable leaves a record file that does not decode in place of the live record.
		unreadable bool
		wantNamed  string
	}{
		{"FailedStopLeavesTheRecordLiveAndEndsTheCall", false, "old-strand"},
		{"UnreadableRecordStaysAndEndsTheCall", true, fixerRecordFile},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rig := newFixerRig(t, 0)
			rig.on = tt.unreadable
			rig.stopperErr = errors.New("reed unreachable")
			if err := rig.store.Save(liveRecord); err != nil {
				t.Fatal(err)
			}
			if tt.unreadable {
				if err := os.WriteFile(rig.store.path(), []byte(`{"strandGuid":`), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(rig.store.path())
			if err != nil {
				t.Fatal(err)
			}
			if exit := rig.runRequest(request); exit != (detachExit{Code: 1}) {
				t.Errorf("exit = %+v; want exit 1", exit)
			}
			if rig.calls.Load() != 0 {
				t.Fatalf("gate calls = %d; want the gate not to run over a fixer's edits", rig.calls.Load())
			}
			if stderr := rig.stderr(); !strings.Contains(stderr, tt.wantNamed) || !strings.Contains(stderr, "way forward") {
				t.Errorf("stderr = %q; want %q and the way forward", stderr, tt.wantNamed)
			}
			if after, err := os.ReadFile(rig.store.path()); err != nil || string(after) != string(before) {
				t.Errorf("fixer record = %q, %v; want it left as %q", after, err, before)
			}
		})
	}

	// A one-second lease read, a package constant, makes this subtest slow.
	t.Run("LapsedLeaseDuringTheFixerStopsIt", func(t *testing.T) {
		t.Parallel()
		rig := newFixerRig(t, 1)
		rig.fixer.result = gatefixer.Result{}
		rig.fixer.beforeAwait = func() {
			if err := rig.run.expireLease(time.Now()); err != nil {
				t.Error(err)
			}
		}
		if exit := rig.runRequest(request); exit != (detachExit{Code: 1, Abandoned: true}) {
			t.Errorf("exit = %+v; want {1, abandoned}", exit)
		}
		if len(rig.fixer.stopped) != 1 || rig.fixer.stopped[0] != "strand-1" {
			t.Errorf("stopped %v; want the fixer's strand", rig.fixer.stopped)
		}
		if stderr := rig.stderr(); !strings.Contains(stderr, abandonedLine(verbTest)) {
			t.Errorf("stderr = %q; want the abandoned line", stderr)
		}
		if record := rig.storedRecord(); record.Status != gatefixer.StatusDead || record.DeadReason != gatefixer.DeadReasonDied {
			t.Errorf("fixer record = %q %q; want dead, died", record.Status, record.DeadReason)
		}
		if rig.calls.Load() != 1 {
			t.Errorf("gate calls = %d; want no re-run", rig.calls.Load())
		}
	})
}
