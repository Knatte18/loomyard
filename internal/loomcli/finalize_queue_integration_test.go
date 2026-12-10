// finalize_queue_integration_test.go holds the shared fixture of the queued-Finalize flows.
// It also holds the flow of a run that lands alone.
// Each flow copies a registered hub template that holds every run its steps land.
// It runs its steps one after another over that copy with the production landing wiring.
// A step replaces the gate command and the two agent session seams, and provokes failures through state.
// A step that lands through a pull request also replaces the GitHub API and the pair's origin.
// The decisions a queued Finalize takes from plain facts are pinned at tier0 in internal/landingshed;
// a step stays here for a git effect, a seam's wiring over real paths or a record's write.

package loomcli

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/prkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// queueRun is a run a queue flow's template holds under the prime, with its work commit of slug.txt.
// A non-empty extra names one more file the run commits after its work, holding extraContent.
type queueRun struct {
	slug                string
	extra, extraContent string
}

// plainRuns returns a run per slug with its work commit alone.
func plainRuns(slugs ...string) []queueRun {
	runs := make([]queueRun, len(slugs))
	for i, slug := range slugs {
		runs[i] = queueRun{slug: slug}
	}
	return runs
}

// queueTemplate is the registered hub template of one queue flow's start state, and the runs its build adds.
type queueTemplate struct {
	registration *hubforge.Registration
	runs         []queueRun
}

// newQueueTemplate returns the template under key whose prime branch is on origin, with a pair per run.
// The pairs branch from the prime as the build starts.
// A step's merge-in then brings its run the landings of earlier steps.
func newQueueTemplate(key string, runs ...queueRun) queueTemplate {
	return queueTemplate{runs: runs, registration: &hubforge.Registration{
		Key:  key,
		Base: hubforge.Shape{Anchor: "."},
		Build: func(tb testing.TB, h *hubforge.Hub) {
			gitkit.Git(tb, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
			for _, run := range runs {
				hubforge.AddPair(tb, h, run.slug)
				pair := h.PairCodeWorktree(run.slug)
				gitkit.CommitFile(tb, pair, run.slug+".txt", run.slug+"\n", "the work of "+run.slug)
				if run.extra != "" {
					gitkit.CommitFile(tb, pair, run.extra, run.extraContent, "more work of "+run.slug)
				}
			}
		},
	}}
}

// queueHub is a parent fixture with the parent branch's real landing queue.
type queueHub struct {
	*parentFixture
	stencils string
	store    *landingqueue.Store
}

// newQueueHub returns a queue hub over a copy of template, with the stencils of the per-binary cache.
func newQueueHub(t *testing.T, template queueTemplate) *queueHub {
	t.Helper()
	slugs := make([]string, len(template.runs))
	for i, run := range template.runs {
		slugs[i] = run.slug
	}
	f := newRegisteredRunsFixture(t, template.registration, slugs...)
	stencils := t.TempDir()
	seedStencilCopies(t, stencils)
	return &queueHub{
		parentFixture: f,
		stencils:      stencils,
		store:         &landingqueue.Store{Dir: landingqueue.Dir(fabriclayout.BoltDir(f.h.Path)), Branch: f.branch},
	}
}

// at returns the hub with its fixture reporting to t, so a step run as a subtest fails itself.
func (q *queueHub) at(t *testing.T) *queueHub {
	t.Helper()
	fixture := *q.parentFixture
	fixture.t = t
	view := *q
	view.parentFixture = &fixture
	return &view
}

// phase runs body as the next step of a flow, a subtest that shares the flow's hub with the others, one after another.
// The step starts with the parent pushed, so origin holds the landings of the steps before it.
func (q *queueHub) phase(t *testing.T, name string, body func(q *queueHub)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		step := q.at(t)
		step.pushParent()
		body(step)
	})
}

// clearQueue removes every queue entry.
func (q *queueHub) clearQueue() {
	q.t.Helper()
	entries, err := q.store.Entries()
	if err != nil {
		q.t.Fatalf("Entries: %v", err)
	}
	for _, entry := range entries {
		if err := q.store.Remove(entry.Slug); err != nil {
			q.t.Fatalf("Remove(%s): %v", entry.Slug, err)
		}
	}
}

// deps returns the production landing deps of the run slug with gate as its gate command and idle session seams.
// Its parent lock wait polls on a short timer.
func (q *queueHub) deps(slug string, squash bool, gate string) landingshed.Deps {
	q.t.Helper()
	_, deps := q.finalize(slug, squash)
	deps.StencilsDir = q.stencils
	deps.Config.Fixer = "claude:test-model"
	deps.Config.FixerTimeoutMin = 1
	deps.Config.FinalizeFixAttempts = 1
	deps.VerifyCommand = func(string) (string, error) { return gate, nil }
	deps.TraceFailure = nil
	deps.Shuttle = &shedfake.MergeShuttle{}
	deps.FixerSeats = &spentFixerSeats{}
	deps.Lock.Sleep = shortLockPoll
	return deps
}

// shortLockPoll waits out a parent lock poll delay on a short timer in its place, or returns ctx's error once ctx ends.
func shortLockPoll(ctx context.Context, _ time.Duration) error {
	timer := time.NewTimer(10 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (q *queueHub) call(deps landingshed.Deps) (shedengine.Outcome, shedengine.OutputPointer, error) {
	q.t.Helper()
	fz, err := landingshed.NewFinalize(deps)
	if err != nil {
		q.t.Fatalf("NewFinalize() error = %v", err)
	}
	return fz.Call(context.Background())
}

func (q *queueHub) requireDone(deps landingshed.Deps) {
	q.t.Helper()
	if outcome, pointer, err := q.call(deps); err != nil || outcome != shedengine.Done {
		q.t.Fatalf("Call() = %q, %+v, %v; want Done", outcome, pointer, err)
	}
}

// requireLandingStop fails unless Finalize over deps ends Stuck with a reason that starts with the landing stop prefix.
func (q *queueHub) requireLandingStop(deps landingshed.Deps) {
	q.t.Helper()
	outcome, pointer, err := q.call(deps)
	if err != nil || outcome != shedengine.Stuck || !strings.HasPrefix(pointer.Reason, landingshed.LandingStopPrefix) {
		q.t.Fatalf("Call() = %q, %+v, %v; want a landing stop", outcome, pointer, err)
	}
}

func (q *queueHub) taskHead(slug string) string {
	q.t.Helper()
	return gitkit.RevParse(q.t, q.h.PairCodeWorktree(slug), "HEAD")
}

// enqueue writes the entry of slug at its task head, with outcome and commit.
func (q *queueHub) enqueue(slug string, outcome landingqueue.Outcome, commit string) {
	q.t.Helper()
	entry := landingqueue.Entry{
		Slug: slug, Pair: q.h.PairCodeWorktree(slug), RunID: "earlier", PID: os.Getpid(),
		TaskHead: q.taskHead(slug), JoinedAt: time.Now().UTC(),
	}
	if err := q.store.Join(entry); err != nil {
		q.t.Fatalf("Join(%s): %v", slug, err)
	}
	if err := q.store.SetOutcome(slug, outcome, commit); err != nil {
		q.t.Fatalf("SetOutcome(%s): %v", slug, err)
	}
}

// join writes the entry of slug at its current heads as its own Finalize would, owned by this process.
func (q *queueHub) join(slug string, squash bool) landingqueue.Entry {
	q.t.Helper()
	q.atFinalize(slug)
	records := q.h.PairRecordsSibling(slug)
	gitkit.Git(q.t, records, "add", "-A")
	gitkit.Git(q.t, records, "commit", "-q", "--allow-empty", "-m", "records of "+slug)
	self := proc.SelfRecord()
	entry := landingqueue.Entry{
		Slug: slug, Pair: q.h.PairCodeWorktree(slug), RunID: "waiting", PID: self.PID, StartTime: self.StartTime,
		TaskHead: q.taskHead(slug), RecordsHead: gitkit.RevParse(q.t, records, "HEAD"),
		Message:   "Land " + slug + "\n\nThe work of " + slug + ".\n\n" + fabriclayout.LandingTrailerKey + ": " + slug,
		TrueMerge: !squash, JoinedAt: time.Now().UTC(),
	}
	if err := q.store.Join(entry); err != nil {
		q.t.Fatalf("Join(%s): %v", slug, err)
	}
	return entry
}

func (q *queueHub) queued(slug string) (landingqueue.Entry, bool) {
	q.t.Helper()
	entry, found, err := q.store.Read(slug)
	if err != nil {
		q.t.Fatalf("Read(%s): %v", slug, err)
	}
	return entry, found
}

func (q *queueHub) requireOutcome(slug string, want landingqueue.Outcome) {
	q.t.Helper()
	if entry, found := q.queued(slug); !found || entry.Outcome != want {
		q.t.Errorf("entry of %s = %+v, %v; want outcome %q", slug, entry, found, want)
	}
}

// leader returns the landing deps of the run slug whose batch takes at most batchMax entries.
func (q *queueHub) leader(slug string, batchMax int, gate string) landingshed.Deps {
	q.t.Helper()
	deps := q.deps(slug, true, gate)
	deps.Config.BatchMax = batchMax
	return deps
}

// commitOnParent commits content to name on the parent's checkout and returns the commit.
func (q *queueHub) commitOnParent(name, content string) string {
	q.t.Helper()
	return gitkit.CommitFile(q.t, q.h.PrimeWorktree(), name, content, "parent: "+name)
}

func (q *queueHub) pushParent() {
	q.t.Helper()
	gitkit.Git(q.t, q.h.PrimeWorktree(), "push", "-q")
}

// pushUpstream commits content to name on the parent branch of origin alone, from another clone.
// It returns the function that pushes that commit.
func (q *queueHub) pushUpstream(name, content string) func() {
	q.t.Helper()
	clone := q.clone(q.h.CodeBare, q.branch)
	gitkit.CommitFile(q.t, clone, name, content, "upstream: "+name)
	return func() { gitkit.Git(q.t, clone, "push", "-q") }
}

func (q *queueHub) rev(ref string) string {
	q.t.Helper()
	return gitkit.RevParse(q.t, q.h.PrimeWorktree(), ref)
}

// parentHolds reports whether the parent's head holds the file name.
func (q *queueHub) parentHolds(name string) bool {
	q.t.Helper()
	return gitkit.Git(q.t, q.h.PrimeWorktree(), "ls-tree", "--name-only", "HEAD", "--", name) != ""
}

// squashOntoParent squash-merges the task branch of slug into the parent's checkout, as an operator does by hand.
// It returns the squash commit.
func (q *queueHub) squashOntoParent(slug string) string {
	q.t.Helper()
	gitkit.Git(q.t, q.h.PrimeWorktree(), "merge", "--squash", q.branches[slug])
	gitkit.Git(q.t, q.h.PrimeWorktree(), "commit", "-q", "-m", "squash "+slug)
	return q.primeHead()
}

// landingsByRun returns the ledger landings of the parent by run.
func (q *queueHub) landingsByRun() map[string]pushledger.Landing {
	q.t.Helper()
	landings := map[string]pushledger.Landing{}
	for _, landing := range q.entry(pushledger.LandingKey).Landings {
		landings[landing.Run] = landing
	}
	return landings
}

// recordingGate returns a gate command that appends the parent lock records of its run to the returned file.
func (q *queueHub) recordingGate() (command, record string) {
	record = filepath.Join(q.t.TempDir(), "gate.log")
	locks := filepath.ToSlash(parentlock.Dir(fabriclayout.BoltDir(q.h.Path)))
	return fmt.Sprintf("{ echo gate; cat '%s'/*.json; echo; } >> '%s'", locks, filepath.ToSlash(record)), record
}

// gateRuns returns what the recording gate wrote, one line "gate" per run.
func gateRuns(t *testing.T, record string) (runs int, log string) {
	t.Helper()
	data, err := os.ReadFile(record)
	if os.IsNotExist(err) {
		return 0, ""
	}
	if err != nil {
		t.Fatalf("read the gate record: %v", err)
	}
	return strings.Count(string(data), "gate\n"), string(data)
}

// headGate returns a gate command that appends to the returned file the commit it ran over.
// Each line also names the branch, or "detached".
// A non-empty before runs ahead of the record.
func (q *queueHub) headGate(before string) (command, record string) {
	record = filepath.Join(q.t.TempDir(), "gate.log")
	command = fmt.Sprintf(`echo "$(git rev-parse HEAD) $(git symbolic-ref -q HEAD || echo detached)" >> '%s'`, filepath.ToSlash(record))
	if before != "" {
		command = before + "; " + command
	}
	return command, record
}

// recordedLines returns the lines of a gate record, none for an absent one.
func recordedLines(t *testing.T, record string) []string {
	t.Helper()
	data, err := os.ReadFile(record)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the gate record: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// detachedRuns counts the gate runs that ran over a detached HEAD.
func detachedRuns(lines []string) int {
	count := 0
	for _, line := range lines {
		if strings.HasSuffix(line, " detached") {
			count++
		}
	}
	return count
}

// lockHeldBy reports whether the parent lock record names slug.
func lockHeldBy(t *testing.T, deps landingshed.Deps, branch, slug string) bool {
	t.Helper()
	record, found, err := deps.Lock.Store.Read(branch)
	if err != nil {
		t.Fatalf("read the parent lock: %v", err)
	}
	return found && record.Owner.Slug == slug
}

// spentFixerSeats is a fixer seat runner that answers each turn as spent: it leaves no report and ends done.
type spentFixerSeats struct {
	runs  int
	onRun func()
}

func (s *spentFixerSeats) Run(seatengine.Table) (seatengine.Result, error) {
	s.runs++
	if s.onRun != nil {
		s.onRun()
	}
	return seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}, nil
}

// setPullRequestMode sets beam.pull_request of the run slug in its worktree's config layer.
func (q *queueHub) setPullRequestMode(slug, mode string) {
	q.t.Helper()
	pairs := []yamlengine.KV{{Key: dobbyengine.PullRequestKey, Value: mode}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(q.location(slug)), dobbyengine.ConfigSpec(), configengine.LayerWorktree, pairs); err != nil {
		q.t.Errorf("configengine.Set(beam): %v", err)
	}
}

// githubOrigin makes the pair of deps read as one with its origin on GitHub, whose API is api.
func githubOrigin(deps *landingshed.Deps, api *prkit.API) {
	deps.PullRequest.API = func(string) (pullrequest.API, error) { return api, nil }
	deps.PullRequest.Origin = func() (landingshed.Origin, error) {
		return landingshed.Origin{URL: "https://github.com/acme/widgets.git", Upstream: true}, nil
	}
}

// landedCommits records the commits handed to the landing seams of deps.
type landedCommits struct {
	recorded, landed []string
}

// recordLandings records each commit handed to the landing seams of deps, passing each call on.
func recordLandings(deps *landingshed.Deps) *landedCommits {
	seen := &landedCommits{}
	record, land := deps.RecordLanding, deps.LandLocally
	deps.RecordLanding = func(commit string, emptyDiff bool) error {
		seen.recorded = append(seen.recorded, commit)
		return record(commit, emptyDiff)
	}
	deps.LandLocally = func(tip string) error {
		seen.landed = append(seen.landed, tip)
		return land(tip)
	}
	return seen
}

// onRestore runs act once, right after the first gate of a batch put the worktree back on its branch.
func onRestore(deps *landingshed.Deps, act func()) {
	restore, done := deps.Detach.Restore, false
	deps.Detach.Restore = func() error {
		err := restore()
		if !done {
			done = true
			act()
		}
		return err
	}
}

// beforeSync runs act before the second fetching read of the parent tips, the one the locked sync makes.
func beforeSync(deps *landingshed.Deps, act func()) {
	read, fetches := deps.ReadParentTips, 0
	deps.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
		if fetch {
			if fetches++; fetches == 2 {
				act()
			}
		}
		return read(fetch)
	}
}

// requireRestored fails unless the pair of slug is back on its branch, clean and with no detach marker.
func (q *queueHub) requireRestored(slug string) {
	q.t.Helper()
	pair := q.location(slug)
	state, err := fabricengine.ReadDetachState(pair)
	if err != nil {
		q.t.Fatalf("ReadDetachState(%s): %v", slug, err)
	}
	if state.Detached || state.Marker || len(state.Dirty) != 0 {
		q.t.Errorf("worktree of %s = %+v; want it on its branch, clean and unmarked", slug, state)
	}
	if got, head := gitkit.RevParse(q.t, pair.WorktreePath(), "refs/heads/"+q.branches[slug]), q.taskHead(slug); got != head {
		q.t.Errorf("task branch of %s = %s; want it at the worktree head %s", slug, got, head)
	}
}

// requireOnBranch fails unless the pair of slug is back on its branch at head, clean and with no detach marker.
func (q *queueHub) requireOnBranch(slug, head string) {
	q.t.Helper()
	q.requireRestored(slug)
	if got := gitkit.RevParse(q.t, q.location(slug).WorktreePath(), "refs/heads/"+q.branches[slug]); got != head {
		q.t.Errorf("task branch of %s = %s; want it unchanged at %s", slug, got, head)
	}
}

// keptRowBytes returns the bytes of the index row in the kept directory of slug.
func (q *queueHub) keptRowBytes(slug string) []byte {
	q.t.Helper()
	data, err := os.ReadFile(filepath.Join(q.location(slug).AnchorPath(), filepath.FromSlash(shedrun.IndexRowRel())))
	if err != nil {
		q.t.Fatalf("read the index row of %s: %v", slug, err)
	}
	return data
}

// commitTime returns the committer time of commit in the RFC 3339 form the index row holds.
func (q *queueHub) commitTime(commit string) string {
	q.t.Helper()
	seconds, err := strconv.ParseInt(gitkit.Git(q.t, q.h.PrimeWorktree(), "log", "-1", "--format=%ct", commit), 10, 64)
	if err != nil {
		q.t.Fatalf("parse the committer time of %s: %v", commit, err)
	}
	return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
}

// wantRow returns the index row of the run slug whose landing commit is commit, with every other landing field empty.
func (q *queueHub) wantRow(slug, commit string) shedrun.IndexRow {
	q.t.Helper()
	task, found, err := q.board().GetTask(slug)
	if err != nil || !found {
		q.t.Fatalf("GetTask(%s) = %+v, %v, %v; want the seeded entry", slug, task, found, err)
	}
	return shedrun.IndexRow{
		Slug: slug, Handle: task.Handle, Title: task.Title, Recipe: shedrun.RecipeTapestry, ParentBranch: q.branch,
		LandingCommit: commit, LandingTime: q.commitTime(commit),
		KeptRecords: []string{"_lym/landing", "_lym/kept/landing.json", "_lym/kept/index-row.json"},
	}
}

// requireRow fails unless the index row of slug is want in its kept directory and in the head of its records branch.
// A batch member's landing holds back the records commit it was marked at,
// and the row's commit follows it on that branch.
func (q *queueHub) requireRow(slug string, want shedrun.IndexRow) {
	q.t.Helper()
	kept, err := shedrun.ParseIndexRow(q.keptRowBytes(slug))
	if err != nil {
		q.t.Fatalf("ParseIndexRow(kept) error = %v", err)
	}
	if diff := cmp.Diff(want, kept); diff != "" {
		q.t.Errorf("kept index row of %s mismatch (-want +got):\n%s", slug, diff)
	}
	records := gitkit.RevParse(q.t, q.h.PairRecordsSibling(slug), "HEAD")
	held, err := shedrun.ParseIndexRow([]byte(gitkit.Git(q.t, q.h.PairRecordsSibling(slug), "show", records+":"+shedrun.IndexRowRel())))
	if err != nil {
		q.t.Fatalf("ParseIndexRow(records commit %s) error = %v", records, err)
	}
	if diff := cmp.Diff(want, held); diff != "" {
		q.t.Errorf("index row of %s in its records commit mismatch (-want +got):\n%s", slug, diff)
	}
}

// loneTemplate holds the runs of TestFinalizeQueue_ARunLandsAlone.
var loneTemplate = newQueueTemplate("loomcli-queue-lone", plainRuns("nonsquashing", "alone", "dropped", "keptentry")...)

// TestFinalizeQueue_ARunLandsAlone lands single queued runs one after another over one hub.
// Its steps cover what a run writes to the queue and how it lands alone under the parent lock with its gate record.
// They also cover a landing the parent lost that lands again, and the entry a failed removal leaves.
// The steps share one hub and run one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_ARunLandsAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t, loneTemplate)

	// The run lands first, while its branch holds every parent commit, so no merge-in moves its task head.
	q.phase(t, "ANonSquashingRunsEntryLandsAsATrailerMergeOfItsTaskHead", func(q *queueHub) {
		t := q.t
		deps := q.deps("nonsquashing", false, "true")
		head := q.taskHead("nonsquashing")
		var entry landingqueue.Entry
		var records string
		record := deps.RecordLanding
		deps.RecordLanding = func(commit string, emptyDiff bool) error {
			entry, _ = q.queued("nonsquashing")
			records = gitkit.RevParse(t, q.h.PairRecordsSibling("nonsquashing"), "HEAD")
			return record(commit, emptyDiff)
		}
		start := time.Now().UTC()

		q.requireDone(deps)

		message := "Land nonsquashing\n\nThe work of nonsquashing.\n\n" + fabriclayout.LandingTrailerKey + ": nonsquashing"
		if entry.Slug != "nonsquashing" || entry.TaskHead != head || entry.RecordsHead != records || entry.Message != message || !entry.TrueMerge {
			t.Errorf("entry = %+v; want nonsquashing at task head %s, records %s, message %q and a true merge", entry, head, records, message)
		}
		if entry.JoinedAt.Before(start) || entry.JoinedAt.After(time.Now().UTC()) {
			t.Errorf("entry joined at %v; want a time during the call", entry.JoinedAt)
		}
		q.requireTrailerMerge("nonsquashing")
		if got := q.rev("HEAD^2"); got != head {
			t.Errorf("landing's second parent = %s; want the task head %s", got, head)
		}
	})

	q.phase(t, "ARunLandsAloneUnderTheLockWithItsGateRecordAndIndexRow", func(q *queueHub) {
		t := q.t
		parent := q.commitOnParent("parent.txt", "parent\n")
		q.pushParent()
		gate, record := q.recordingGate()
		deps := q.deps("alone", true, gate)
		head := q.taskHead("alone")
		probe := deps.MergeState
		var heldAtMerge []bool
		deps.MergeState = func() (fabriclayout.MidMergeState, error) {
			heldAtMerge = append(heldAtMerge, lockHeldBy(t, deps, q.branch, "alone"))
			return probe()
		}

		q.requireDone(deps)

		if !slices.Equal(heldAtMerge, []bool{false, true}) {
			t.Errorf("lock held at each merge-in = %v; want the first unlocked and the second locked", heldAtMerge)
		}
		runs, log := gateRuns(t, record)
		if runs != 1 || !strings.Contains(log, `"alone"`) {
			t.Errorf("gate runs = %d, log %q; want one under the run's parent lock", runs, log)
		}
		if got := q.rev("HEAD^1"); got != parent {
			t.Errorf("landing's first parent = %s; want %s", got, parent)
		}
		if _, found := q.queued("alone"); found {
			t.Error("an entry stands after Done; want none")
		}
		q.requireRow("alone", q.wantRow("alone", q.primeHead()))
		kept, found, err := shedrun.ReadLandingRecord(shedrun.KeptDir(q.location("alone")))
		if err != nil || !found || kept.KeptTip != head {
			t.Errorf("landing record = %+v, %v, %v; want the kept tip %s", kept, found, err, head)
		}
	})

	q.phase(t, "ALandedCommitTheParentDroppedIsLandedAgain", func(q *queueHub) {
		t := q.t
		commit := q.merge("dropped", q.h.PrimeWorktree())
		q.enqueue("dropped", landingqueue.OutcomeLanded, commit)
		gitkit.Git(t, q.h.PrimeWorktree(), "reset", "-q", "--keep", "HEAD~1")
		gate, record := q.recordingGate()

		q.requireDone(q.deps("dropped", true, gate))

		if runs, _ := gateRuns(t, record); runs != 1 || !q.parentHolds("dropped.txt") {
			t.Errorf("gate runs = %d, parent holds dropped = %v; want one gate and the work landed again", runs, q.parentHolds("dropped.txt"))
		}
	})

	// The queue directory of the parent turns read-only, so this step runs last.
	q.phase(t, "AFailedEntryRemovalKeepsDone", func(q *queueHub) {
		deps := q.deps("keptentry", true, "true")
		land := deps.LandLocally
		deps.LandLocally = func(tip string) error {
			permkit.Chmod(q.t, filepath.Join(q.store.Dir, hex.EncodeToString([]byte(q.branch))), 0o500)
			return land(tip)
		}

		q.requireDone(deps)

		if _, found := q.queued("keptentry"); !found {
			q.t.Error("the entry is gone; want it left by the failed removal")
		}
	})
}
