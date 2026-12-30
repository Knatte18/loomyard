// run_fixture_test.go holds the fakes behind a run's dependencies and the fixture that wires them together.
// The scripted runner wraps a real runner on fakes.
// Among the other fakes are an in-memory git, a scripted verify and a scripted fixer.

package weaverengine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// testGateConfig returns a gate config holding the `card`, `batch` and `weave` keys.
func testGateConfig() gateslot.Config {
	return gateslot.Config{
		Tiers: map[string]gateslot.Tier{"tier0": {About: "unit"}, "tier1": {About: "integration"}},
		Gates: map[string]gateslot.GateKey{
			"card":  {Tiers: []int{0}, Scope: "card"},
			"batch": {Tiers: []int{0, 1}, Scope: "card"},
			"weave": {Tiers: []int{0, 1}, Scope: "all"},
		},
	}
}

// fakeClock is a clock whose time advances only when Sleep is called.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

// Now returns the clock's current time.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep advances the clock by d without blocking.
func (c *fakeClock) Sleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeGit is a git over an in-memory commit chain.
// Calling any other method panics, since the fake does not implement it.
type fakeGit struct {
	weaverengine.Git
	mu      sync.Mutex
	counter int
	head    string
	parents map[string][]string
	dirty   []string
	// merging is what MergeInProgress answers.
	merging bool
	// rejection is what MergeRejection answers for every merge.
	rejection string
	log       []runplan.CommitLogEntry
}

// newFakeGit returns a fake git whose HEAD is a single commit with no parents.
func newFakeGit() *fakeGit {
	g := &fakeGit{parents: map[string][]string{}}
	g.head = g.mint()
	return g
}

// mint returns a new 40-digit commit id.
func (g *fakeGit) mint() string {
	g.counter++
	return fmt.Sprintf("%040x", g.counter)
}

// commit adds a commit on top of HEAD carrying the departures as `Pattern-Departure:` trailers, and returns it.
func (g *fakeGit) commit(subject string, departures ...string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	sha := g.mint()
	g.parents[sha] = []string{g.head}
	g.head = sha
	g.log = append(g.log, runplan.CommitLogEntry{SHA: sha, Subject: subject, Departures: departures})
	return sha
}

// merge adds a two-parent commit on top of HEAD and returns it.
func (g *fakeGit) merge() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	sha := g.mint()
	g.parents[sha] = []string{g.head, g.mint()}
	g.head = sha
	return sha
}

// HeadSHA returns the id of the commit at HEAD.
func (g *fakeGit) HeadSHA(string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.head, nil
}

// MergeInProgress reports whether the fake has a merge in progress.
func (g *fakeGit) MergeInProgress(string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.merging, nil
}

// DirtyPaths returns a copy of the dirty paths set on the fake.
func (g *fakeGit) DirtyPaths(string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.dirty...), nil
}

// CommitParents returns the parent ids recorded for commit.
func (g *fakeGit) CommitParents(_, commit string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.parents[commit], nil
}

// MergeRejection returns the rejection set on the fake, the same for every merge.
func (g *fakeGit) MergeRejection(string, string, []string, weaverengine.ParentBranchFunc) string {
	return g.rejection
}

// CommitsNamedBy returns the commits added after the first whose ids start with prefix.
func (g *fakeGit) CommitsNamedBy(_, prefix string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var named []string
	for sha := range g.parents {
		if strings.HasPrefix(sha, prefix) {
			named = append(named, sha)
		}
	}
	return named, nil
}

// CommitLog returns the commits after base up to and including head, in commit order.
// The ids must keep the fixed width `mint` gives them, since the range compares them as strings.
func (g *fakeGit) CommitLog(_, base, head string) ([]runplan.CommitLogEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var entries []runplan.CommitLogEntry
	for _, entry := range g.log {
		if entry.SHA > base && entry.SHA <= head {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// fakeIndex is an index whose zero value reports nothing wrong.
// Calling any other method panics, since the fake does not implement it.
type fakeIndex struct {
	planindex.Index
	// notDone is what DoneChecks reports.
	notDone []planindex.Finding
	// notDoneTarget, when set, limits notDone to the asked cards that still name this Create target.
	notDoneTarget string
	// removed is what the delta reports as removed later targets.
	removed []planindex.Finding
	// removedOnlyWithLaterCards limits removed to a batch that has a card still to be built after it.
	removedOnlyWithLaterCards bool
	// rewriteRenames makes the drift pass rewrite each reported rename into every card not yet built.
	rewriteRenames bool
	// dispatch is what the dispatch re-resolution reports.
	dispatch []planindex.Finding
	// outsideTargets is what the scope guard reports as files changed outside the batch's targets.
	outsideTargets []planindex.Finding
}

// ValidateDispatch returns the dispatch findings set on the fake, whatever it is asked.
func (i fakeIndex) ValidateDispatch(*planparser.Plan, string, []planparser.Card, []planparser.Card) ([]planindex.Finding, error) {
	return i.dispatch, nil
}

// DoneChecks returns the findings set on the fake for the cards given.
// When notDoneTarget is set, it returns them only while a Create group of the cards still names that target.
func (i fakeIndex) DoneChecks(_ *planparser.Plan, cards []planparser.Card, _ string) ([]planindex.Finding, error) {
	if i.notDoneTarget == "" {
		return i.notDone, nil
	}
	for _, c := range cards {
		for _, g := range c.TargetGroups {
			if g.Type == planparser.CardTypeCreate && slices.Contains(g.Refs, i.notDoneTarget) {
				return i.notDone, nil
			}
		}
	}
	return nil, nil
}

// RebindResigns returns no findings, whatever it is asked.
func (fakeIndex) RebindResigns(*planparser.Plan, []planparser.Card, string) ([]planindex.Finding, error) {
	return nil, nil
}

// Delta returns a delta built from the removed, rename and outside-target settings of the fake.
func (i fakeIndex) Delta(string, string, string) (planindex.Delta, error) {
	return fakeDelta{removed: i.removed, removedOnlyWithLaterCards: i.removedOnlyWithLaterCards, rewriteRenames: i.rewriteRenames, outsideTargets: i.outsideTargets}, nil
}

// fakeDelta is a delta whose findings are the ones it is built with.
type fakeDelta struct {
	planindex.Delta
	removed                   []planindex.Finding
	removedOnlyWithLaterCards bool
	rewriteRenames            bool
	outsideTargets            []planindex.Finding
}

// BindHandles returns no findings, whatever it is asked.
func (fakeDelta) BindHandles(*planparser.Plan, string, []planparser.Card) ([]planindex.Finding, error) {
	return nil, nil
}

// ScopeGuard returns the outside-target findings set on the fake.
func (d fakeDelta) ScopeGuard(*planparser.Plan, []planparser.Card) []planindex.Finding {
	return d.outsideTargets
}

// RemovedTargets returns the removed findings set on the fake.
// It returns none instead when those are limited to a batch and no card is left to build.
func (d fakeDelta) RemovedTargets(plan *planparser.Plan, completed, own []planparser.Card, _ []planindex.Rename) []planindex.Finding {
	if d.removedOnlyWithLaterCards {
		later := slices.ContainsFunc(plan.Cards, func(card planparser.Card) bool {
			built := func(c planparser.Card) bool { return c.Number == card.Number }
			return !slices.ContainsFunc(completed, built) && !slices.ContainsFunc(own, built)
		})
		if !later {
			return nil
		}
	}
	return d.removed
}

// DetectDrift returns no findings.
// When the fake rewrites renames, it applies each reported rename to the card files not yet built in planDir.
func (d fakeDelta) DetectDrift(plan *planparser.Plan, completed []planparser.Card, reported []planindex.Rename, planDir, _, _, _ string) ([]planindex.Finding, error) {
	if !d.rewriteRenames {
		return nil, nil
	}
	return nil, planparser.KeepApproval(planDir, func() error {
		for _, card := range plan.Cards {
			if slices.ContainsFunc(completed, func(c planparser.Card) bool { return c.Number == card.Number }) {
				continue
			}
			path := filepath.Join(planDir, runplan.CardID(card)+".md")
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(data)
			for _, rename := range reported {
				text = strings.ReplaceAll(text, rename.Old, rename.New)
			}
			if text == string(data) {
				continue
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				return err
			}
		}
		return nil
	})
}

// chunkBatcher is a batcher whose batches hold at most size cards each.
type chunkBatcher struct{ size int }

// Name returns the batcher's name, `chunk`.
func (chunkBatcher) Name() string { return "chunk" }

// Batch returns cards split into consecutive batches of the chunk size, the last one possibly shorter.
func (b chunkBatcher) Batch(_ *planparser.Plan, cards []planparser.Card, _ batcher.SizeSource, _ int) ([]batcher.Batch, error) {
	var batches []batcher.Batch
	for start := 0; start < len(cards); start += b.size {
		batches = append(batches, batcher.Batch{Cards: cards[start:min(start+b.size, len(cards))]})
	}
	return batches, nil
}

// attemptScript scripts one batch attempt.
type attemptScript struct {
	// startErr makes the start fail.
	startErr error
	// noReport leaves the report file unwritten.
	noReport bool
	// report is the report written, with HeadSHA left empty for HEAD at the time it is written.
	report runplan.Report
	// commit makes the attempt commit before it writes its report.
	commit bool
	// departure makes the attempt commit with this `Pattern-Departure:` trailer before it writes its report.
	departure string
	// rawReport writes these bytes as the report instead.
	rawReport string
	// failGate makes the named gate entry fail terminally.
	failGate string
	// dieAfterStart makes the strand's status fail after the start, so the wait fails.
	dieAfterStart bool
	// paneDies marks the strand not live after the start and writes no report, so the strand dies before its report.
	paneDies bool
	// dirty is the dirty paths the worktree holds when the attempt ends.
	dirty []string
	// lateDirty is the dirty paths the strand adds between the attempt's end and its stop.
	lateDirty []string
	// abbreviate writes the report's head_sha as its first twelve digits.
	abbreviate bool
	// mergeOnTop adds a clean parent merge on top of the report's head.
	mergeOnTop bool
	// onGate runs once, when the strand's first gate entry is evaluated, while the run waits on the strand.
	onGate func()
}

// scriptedRunner is a runner that plays one attempt script per start, in start order.
// A start past the last script plays an empty one.
type scriptedRunner struct {
	inner *shuttleengine.Runner
	reed  *shuttlefake.Reed
	git   *fakeGit

	mu      sync.Mutex
	scripts []attemptScript
	specs   []shuttleengine.Spec
	gates   []shuttleengine.GateSpec
	stops   []string
	stopErr error
	// onStart is called with the index of each start, before the script is read.
	onStart func(index int)
	// probe answers ProbeGated; nil finds no run.
	probe func(spec shuttleengine.Spec) (*shuttleengine.Run, bool, error)
	// probed holds the spec of every probe.
	probed []shuttleengine.Spec
	// late holds, by strand guid, the dirty paths a stop of the strand adds.
	late map[string][]string
}

var _ weaverengine.StrandRunner = (*scriptedRunner)(nil)

// EngineName returns the engine the choice names, else "claude", which the seeded stencils ship a directive for.
func (r *scriptedRunner) EngineName(choice shuttleengine.ModelChoice) string {
	if choice.Engine != "" {
		return choice.Engine
	}
	return "claude"
}

// StartGated starts spec with gate, playing the attempt script of this start, and returns the run.
func (r *scriptedRunner) StartGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (*shuttleengine.Run, error) {
	r.reed.StatusErr = nil
	r.mu.Lock()
	index := len(r.specs)
	if r.onStart != nil {
		r.onStart(index)
	}
	r.specs = append(r.specs, spec)
	r.gates = append(r.gates, gate)
	var script attemptScript
	if index < len(r.scripts) {
		script = r.scripts[index]
	}
	r.mu.Unlock()
	if script.startErr != nil {
		return nil, script.startErr
	}

	scripted := make(shuttleengine.GateSpec, len(gate))
	copy(scripted, gate)
	var onGateOnce sync.Once
	for i := range scripted {
		failing := scripted[i].Name == script.failGate
		scripted[i].Gate = func() (shuttleengine.GateResult, error) {
			if script.onGate != nil {
				onGateOnce.Do(script.onGate)
			}
			if failing {
				return shuttleengine.GateResult{Terminal: true, Findings: "the gate found a failure"}, nil
			}
			return shuttleengine.GateResult{Passed: true}, nil
		}
	}
	run, err := r.inner.StartGated(spec, scripted)
	if err != nil {
		return nil, err
	}
	switch {
	case script.departure != "":
		r.git.commit("the attempt's work", script.departure)
	case script.commit:
		r.git.commit("the attempt's work")
	}
	r.git.mu.Lock()
	r.git.dirty = script.dirty
	r.git.mu.Unlock()
	r.mu.Lock()
	if r.late == nil {
		r.late = map[string][]string{}
	}
	r.late[run.StrandGUID()] = script.lateDirty
	r.mu.Unlock()
	if script.dieAfterStart {
		r.reed.StatusErr = fmt.Errorf("reed lost the strand")
		return run, nil
	}
	if script.paneDies {
		for i := range r.reed.Strands {
			if r.reed.Strands[i].GUID == run.StrandGUID() {
				r.reed.Strands[i].Live = false
			}
		}
		return run, nil
	}
	if script.noReport {
		return run, nil
	}
	if script.rawReport != "" {
		return run, os.WriteFile(spec.OutputFiles[0], []byte(script.rawReport), 0o644)
	}
	report := script.report
	if report.Status == "" {
		report.Status = runplan.ReportStatusOK
	}
	if report.HeadSHA == "" {
		report.HeadSHA, _ = r.git.HeadSHA("")
	}
	if script.mergeOnTop {
		r.git.merge()
	}
	if script.abbreviate {
		report.HeadSHA = report.HeadSHA[:12]
	}
	return run, writeReport(spec.OutputFiles[0], &report)
}

// writeReport writes report to path as the YAML a batch's attempt leaves.
func writeReport(path string, report *runplan.Report) error {
	data, err := yaml.Marshal(report)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ProbeGated records spec and returns what the probe set on the fake answers for it.
// It returns no run when no probe is set.
func (r *scriptedRunner) ProbeGated(spec shuttleengine.Spec, _ shuttleengine.GateSpec) (*shuttleengine.Run, bool, error) {
	r.mu.Lock()
	r.probed = append(r.probed, spec)
	probe := r.probe
	r.mu.Unlock()
	if probe == nil {
		return nil, false, nil
	}
	return probe(spec)
}

// StopStrand records guid as stopped, adds the strand's late dirty paths and returns the stop error set on the fake.
func (r *scriptedRunner) StopStrand(guid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stops = append(r.stops, guid)
	r.git.mu.Lock()
	r.git.dirty = append(slices.Clone(r.git.dirty), r.late[guid]...)
	r.git.mu.Unlock()
	return r.stopErr
}

// gateNames returns the entry names of the spec the nth start was handed.
func (r *scriptedRunner) gateNames(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var names []string
	for _, entry := range r.gates[n] {
		names = append(names, entry.Name)
	}
	return names
}

// fixerScript scripts one verify fixer.
type fixerScript struct {
	// dead ends the fixer dead, and otherwise it ends done.
	dead bool
	// warnings are what its wait returns.
	warnings []string
	// commit is the subject of a commit the fixer makes, empty for none.
	commit string
	// onAwait runs while the run waits on the fixer, nil for nothing.
	onAwait func()
}

// The time one run of the scripted verify and one wait on a fake fixer take on the run's clock.
const (
	verifyRunTime = time.Minute
	fixerRunTime  = 5 * time.Minute
)

// fakeFixer is a fixer over scripts.
type fakeFixer struct {
	git   *fakeGit
	clock *fakeClock

	mu      sync.Mutex
	scripts []fixerScript
	specs   []gatefixer.Spec
	saved   []gatefixer.Record
	// attached counts the calls that found a live record and spawned nothing.
	attached int
}

var _ gatefixer.Fixer = (*fakeFixer)(nil)

// SpawnOrAttach returns the live record in the store with false when there is one.
// Otherwise it returns a new record for spec, saved to the store, with true.
func (f *fakeFixer) SpawnOrAttach(store gatefixer.Store, spec gatefixer.Spec) (*gatefixer.Record, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if live, _ := store.Live(); live != nil {
		f.attached++
		return live, false, nil
	}
	f.specs = append(f.specs, spec)
	rec := &gatefixer.Record{StrandGUID: fmt.Sprintf("fixer-%d", len(f.specs)), SpawnedAt: time.Unix(0, 0).UTC().Format(time.RFC3339), ReplyPath: spec.ReplyPath}
	return rec, true, store.Save(rec)
}

// Await returns the result scripted for the latest spawned fixer.
// It advances the clock by one fixer run's time.
func (f *fakeFixer) Await(rec *gatefixer.Record, _, _ time.Duration) (*gatefixer.Result, error) {
	f.mu.Lock()
	index := len(f.specs) - 1
	var script fixerScript
	if index >= 0 && index < len(f.scripts) {
		script = f.scripts[index]
	}
	f.mu.Unlock()
	if script.onAwait != nil {
		script.onAwait()
	}
	if script.commit != "" {
		f.git.commit(script.commit)
	}
	f.clock.Sleep(fixerRunTime)
	result := &gatefixer.Result{Status: gatefixer.StatusDone, Warnings: script.warnings}
	if script.dead {
		result.Status, result.DeadReason = gatefixer.StatusDead, gatefixer.DeadReasonDied
	}
	return result, nil
}

// Stop does nothing and returns no error.
func (f *fakeFixer) Stop(*gatefixer.Record) error { return nil }

// verifyScript scripts one call of the verify seam.
type verifyScript struct {
	status verifytree.Status
	// failing names the test the failed run's log reports as failing.
	failing  string
	timedOut bool
	crash    bool
	dirty    []string
	// budget names the packages the run finds over their time budget,
	// and othersStand whether other failures stand beside.
	budget      string
	othersStand bool
	// rawLog, when set, is the run's whole log, in place of the one built from failing for a failed run.
	rawLog string
}

// scriptedVerify is a verify function over scripts; a call past the scripts passes.
type scriptedVerify struct {
	dir   string
	clock *fakeClock

	mu      sync.Mutex
	scripts []verifyScript
	calls   []string
	// dropped holds the commands drop was called with, in order.
	dropped []string
}

// drop stands in for the removal of command's verified-tree entry, and only records the call.
func (v *scriptedVerify) drop(command string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.dropped = append(v.dropped, command)
	return nil
}

// run returns the next scripted result for command and advances the clock by one verify run's time.
// A call past the scripts returns a passed result.
// A failed result carries a log in the fake's directory.
func (v *scriptedVerify) run(_ verifytree.Site, command string) (verifytree.Result, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	index := len(v.calls)
	v.calls = append(v.calls, command)
	v.clock.Sleep(verifyRunTime)
	if index >= len(v.scripts) {
		return verifytree.Result{Status: verifytree.StatusPassed}, nil
	}
	script := v.scripts[index]
	if script.status == "" {
		script.status = verifytree.StatusFailed
	}
	res := verifytree.Result{Status: script.status, ExitCode: 1, TimedOut: script.timedOut, Dirty: script.dirty, Detail: "scripted", BudgetFindings: script.budget, OtherFailuresStand: script.othersStand}
	if script.crash {
		res.Cause = gateslot.CauseRunnerCrash
	}
	if script.status == verifytree.StatusFailed || script.rawLog != "" {
		res.Log = filepath.Join(v.dir, fmt.Sprintf("verify-%d.log", index))
		body := fmt.Sprintf("--- FAIL: %s (0.00s)\n    broken\nFAIL\nFAIL\texample.test/pkg\t0.01s\n", script.failing)
		if script.rawLog != "" {
			body = script.rawLog
		}
		if err := os.WriteFile(res.Log, []byte(body), 0o644); err != nil {
			return verifytree.Result{}, err
		}
	}
	return res, nil
}

// runFixture is a run's dependencies over the fakes, with the paths of that run.
type runFixture struct {
	t       *testing.T
	deps    weaverengine.RunDeps
	anchor  string
	git     *fakeGit
	index   *fakeIndex
	runner  *scriptedRunner
	fixer   *fakeFixer
	verify  *scriptedVerify
	reed    *shuttlefake.Reed
	mu      sync.Mutex
	commits []string
	// commitErr makes the commit seam fail when it returns non-nil for the message.
	commitErr func(msg string) error
}

// commitMessages returns every message the commit seam was handed.
func (f *runFixture) commitMessages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commits...)
}

// newRunFixture writes a plan of the given card slugs, numbered from one, and returns a fixture over fakes.
// Its batcher forms batches of chunk cards.
func newRunFixture(t *testing.T, chunk int, slugs ...string) *runFixture {
	t.Helper()
	anchor := t.TempDir()
	geom := weaverengine.Geometry{
		AnchorRoot:   anchor,
		WorktreeRoot: anchor,
		PaneCwd:      anchor,
		RunDir:       weaverengine.Dir(anchor),
		ReportsDir:   weaverengine.ReportsDir(anchor),
		PromptsDir:   weaverengine.PromptsDir(anchor),
		ScratchDir:   weaverengine.ScratchDir(anchor),
		StencilsDir:  stencilkit.Seed(t),
		PlanDir:      planparser.PlanDir(anchor),
		VerifyDir:    filepath.Join(anchor, "verify"),
		GateConfig:   func() (gateslot.Config, error) { return testGateConfig(), nil },

		DecisionRecordPath: filepath.Join(anchor, "decision.md"),
	}
	cards := make([]plankit.Card, len(slugs))
	for i, slug := range slugs {
		cards[i] = plankit.Card{Number: i + 1, Slug: slug, Groups: []plankit.Group{{Label: "Create", Targets: []string{"internal/x/" + slug + ".go"}}}}
	}
	plankit.Write(t, geom.PlanDir, plankit.Plan{Approved: true, Language: "none", Framing: "A test plan.", Cards: cards})

	git := newFakeGit()
	index := &fakeIndex{}
	geom.Git = git
	geom.Index = index

	reed := &shuttlefake.Reed{}
	engine := &shuttlefake.Engine{}
	shuttleCfg := shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, PollIntervalMS: 1000, LivenessEveryNPolls: 1, Agents: shuttlefake.Agents(t)}
	inner := shuttleengine.NewRunner(reed, shuttlefake.EngineSet(engine), anchor, anchor, shuttleCfg)
	inner.SetClock(&fakeClock{now: time.Unix(0, 0)})

	clock := &fakeClock{now: time.Unix(0, 0)}
	fx := &runFixture{
		t: t, anchor: anchor, git: git, index: index, reed: reed,
		runner: &scriptedRunner{inner: inner, reed: reed, git: git},
		fixer:  &fakeFixer{git: git, clock: clock},
		verify: &scriptedVerify{dir: t.TempDir(), clock: clock},
	}
	fx.deps = weaverengine.RunDeps{
		Geom:     geom,
		Config:   weaverengine.Config{Ladder: []string{"a", "b", "c"}, AttemptTimeoutMin: 45, FixerTimeoutMin: 7, VerifyGate: "weave"},
		Ladder:   []shuttleengine.ModelChoice{{Model: "model-a"}, {Model: "model-b"}, {Model: "model-c"}},
		Batcher:  chunkBatcher{size: chunk},
		Runner:   fx.runner,
		Fixer:    fx.fixer,
		Reed:     reed,
		Verify:   fx.verify.run,
		DropPass: fx.verify.drop,
		CommitRecords: func(msg string) error {
			fx.mu.Lock()
			defer fx.mu.Unlock()
			fx.commits = append(fx.commits, msg)
			if fx.commitErr != nil {
				return fx.commitErr(msg)
			}
			return nil
		},
		RecordsHead: func() (string, error) { return "records-head", nil },
		Clock:       clock,
	}
	return fx
}

// loadState returns the state the run left in the fixture's run directory.
func (f *runFixture) loadState() *weaverengine.State {
	f.t.Helper()
	st, err := weaverengine.LoadState(f.deps.Geom.RunDir, f.deps.Geom.ScratchDir)
	if err != nil || st == nil {
		f.t.Fatalf("LoadState() = %v, %v; want the recorded state", st, err)
	}
	return st
}
