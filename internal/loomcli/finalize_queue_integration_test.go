// finalize_queue_integration_test.go holds the shared fixture of the queued-Finalize tests.
// It also holds their single-run and failure flows.
// Each flow runs several behaviours in sequence over one hubforge hub with the production landing wiring.
// A phase replaces the gate command and the two agent session seams, and provokes failures through state.
// A phase that lands through a pull request also replaces the GitHub API and the pair's origin.
// A phase may also wrap a production seam to act as it is read.
// The decisions a queued Finalize takes from plain facts are pinned at tier0 in internal/landingshed.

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

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/modelspec"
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
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// queueHub is a parent fixture with the parent branch's real landing queue.
// A flow adds the runs of each phase as the phase starts, so every run branches from the parent as the phase finds it.
type queueHub struct {
	*parentFixture
	stencils string
	store    *landingqueue.Store
}

func newQueueHub(t *testing.T) *queueHub {
	t.Helper()
	f := newParentFixture(t)
	return &queueHub{
		parentFixture: f,
		stencils:      stencilkit.Seed(t),
		store:         &landingqueue.Store{Dir: landingqueue.Dir(fabriclayout.BoltDir(f.h.Path)), Branch: f.branch},
	}
}

// at returns the hub with its fixture reporting to t, so a phase run as a subtest fails itself.
func (q *queueHub) at(t *testing.T) *queueHub {
	t.Helper()
	fixture := *q.parentFixture
	fixture.t = t
	view := *q
	view.parentFixture = &fixture
	return &view
}

// phase runs body as the next step of a flow, a subtest that shares the flow's hub with the others, one after another.
func (q *queueHub) phase(t *testing.T, name string, body func(q *queueHub)) {
	t.Helper()
	t.Run(name, func(t *testing.T) { body(q.at(t)) })
}

// addWorked adds a run per slug, each with its work commit, branching from the parent as it stands pushed.
func (q *queueHub) addWorked(slugs ...string) {
	q.t.Helper()
	q.pushParent()
	for _, slug := range slugs {
		q.addRun(slug, "", false)
		q.work(slug)
	}
}

// clearQueue removes every queue entry but those of the keep slugs.
func (q *queueHub) clearQueue(keep ...string) {
	q.t.Helper()
	entries, err := q.store.Entries()
	if err != nil {
		q.t.Fatalf("Entries: %v", err)
	}
	for _, entry := range entries {
		if slices.Contains(keep, entry.Slug) {
			continue
		}
		if err := q.store.Remove(entry.Slug); err != nil {
			q.t.Fatalf("Remove(%s): %v", entry.Slug, err)
		}
	}
}

// unsetUpstream gives the parent no upstream, so its tip is read under the parent lock.
func (q *queueHub) unsetUpstream() {
	q.t.Helper()
	gitkit.Git(q.t, q.h.PrimeWorktree(), "branch", "--unset-upstream")
}

// restoreUpstream gives the parent its upstream back.
func (q *queueHub) restoreUpstream() {
	q.t.Helper()
	gitkit.Git(q.t, q.h.PrimeWorktree(), "branch", "-q", "--set-upstream-to=origin/"+q.branch)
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

func (q *queueHub) taskHead(slug string) string {
	q.t.Helper()
	return gitkit.RevParse(q.t, q.h.PairCodeWorktree(slug), "HEAD")
}

// enqueue writes the entry of slug at its task head, with outcome and commit when outcome is set.
func (q *queueHub) enqueue(slug string, outcome landingqueue.Outcome, commit string) {
	q.t.Helper()
	entry := landingqueue.Entry{
		Slug: slug, Pair: q.h.PairCodeWorktree(slug), RunID: "earlier", PID: os.Getpid(),
		TaskHead: q.taskHead(slug), JoinedAt: time.Now().UTC(),
	}
	if err := q.store.Join(entry); err != nil {
		q.t.Fatalf("Join(%s): %v", slug, err)
	}
	if outcome == "" {
		return
	}
	if err := q.store.SetOutcome(slug, outcome, commit); err != nil {
		q.t.Fatalf("SetOutcome(%s): %v", slug, err)
	}
}

func (q *queueHub) queued(slug string) (landingqueue.Entry, bool) {
	q.t.Helper()
	entry, found, err := q.store.Read(slug)
	if err != nil {
		q.t.Fatalf("Read(%s): %v", slug, err)
	}
	return entry, found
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

// lockHeldBy reports whether the parent lock record names slug.
func lockHeldBy(t *testing.T, deps landingshed.Deps, branch, slug string) bool {
	t.Helper()
	record, found, err := deps.Lock.Store.Read(branch)
	if err != nil {
		t.Fatalf("read the parent lock: %v", err)
	}
	return found && record.Owner.Slug == slug
}

// resolvingShuttle stands in for a conflict session that resolves name in the task worktree of slug.
// It records in underLock whether any session ran while the run held the parent lock.
func (q *queueHub) resolvingShuttle(deps landingshed.Deps, slug, name string, underLock *bool) *shedfake.MergeShuttle {
	return &shedfake.MergeShuttle{
		DuringRun: func(int, shuttleengine.Spec) {
			*underLock = *underLock || lockHeldBy(q.t, deps, q.branch, slug)
		},
		RunFn: func(shuttleengine.Spec) (shuttleengine.Result, error) {
			err := os.WriteFile(filepath.Join(q.h.PairCodeWorktree(slug), name), []byte("resolved\n"), 0o644)
			return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, err
		},
	}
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

// fixingSeats is a fixer seat runner whose one turn runs fix, reports it fixed and has the table's gate judge it.
type fixingSeats struct {
	fix    func()
	report string
}

func (s fixingSeats) Run(table seatengine.Table) (seatengine.Result, error) {
	s.fix()
	if err := os.MkdirAll(filepath.Dir(s.report), 0o755); err != nil {
		return seatengine.Result{}, err
	}
	if err := os.WriteFile(s.report, []byte("verdict: fixed\n"), 0o644); err != nil {
		return seatengine.Result{}, err
	}
	_, err := table.Gate[0].Gate()
	return seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}, err
}

// finalizingSeats is the spent fixer seat runner with another run's Finalize called at its first turn.
type finalizingSeats struct {
	spentFixerSeats
	first func()
}

func (s *finalizingSeats) Run(table seatengine.Table) (seatengine.Result, error) {
	if s.runs == 0 {
		s.first()
	}
	return s.spentFixerSeats.Run(table)
}

// setPullRequestMode sets beam.pull_request of the run slug in its worktree's config layer.
func (q *queueHub) setPullRequestMode(slug, mode string) {
	q.t.Helper()
	pairs := []yamlengine.KV{{Key: dobbyengine.PullRequestKey, Value: mode}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(q.location(slug)), dobbyengine.ConfigSpec(), configengine.LayerWorktree, pairs); err != nil {
		q.t.Errorf("configengine.Set(beam): %v", err)
	}
}

// recordFixerChange records the work commit of slug as a fixer's change of its current Finalize entry, not accepted.
// The row's change cap of zero lines puts it over the caps.
func (q *queueHub) recordFixerChange(slug string) {
	q.t.Helper()
	pair := q.location(slug)
	record := landingshed.FixerAttempts{Spent: 1, Baseline: gitkit.RevParse(q.t, pair.WorktreePath(), "HEAD^")}
	path := landingshed.FixerAttemptsPath(loomengine.LoomDurableDir(pair), loomshed.NameFinalize)
	if err := landingshed.WriteFixerAttempts(path, record); err != nil {
		q.t.Fatalf("WriteFixerAttempts(%s): %v", slug, err)
	}
}

// githubOrigin makes the pair of deps read as one with its origin on GitHub, whose API is api.
func githubOrigin(deps *landingshed.Deps, api *prkit.API) {
	deps.PullRequest.API = func(string) (pullrequest.API, error) { return api, nil }
	deps.PullRequest.Origin = func() (landingshed.Origin, error) {
		return landingshed.Origin{URL: "https://github.com/acme/widgets.git", Upstream: true}, nil
	}
}

// landedCommits records the commits handed to the landing seams of deps, passing each call on.
type landedCommits struct {
	recorded, landed []string
	empty            []bool
	sizes            int
}

func recordLandings(deps *landingshed.Deps) *landedCommits {
	seen := &landedCommits{}
	record, land, size := deps.RecordLanding, deps.LandLocally, deps.RecordLandedSize
	deps.RecordLanding = func(commit string, emptyDiff bool) error {
		seen.recorded = append(seen.recorded, commit)
		seen.empty = append(seen.empty, emptyDiff)
		return record(commit, emptyDiff)
	}
	deps.LandLocally = func(tip string) error {
		seen.landed = append(seen.landed, tip)
		return land(tip)
	}
	deps.RecordLandedSize = func(from, to string) error {
		seen.sizes++
		return size(from, to)
	}
	return seen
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

// leader returns the landing deps of the run slug whose batch takes at most batchMax entries.
func (q *queueHub) leader(slug string, batchMax int, gate string) landingshed.Deps {
	q.t.Helper()
	deps := q.deps(slug, true, gate)
	deps.Config.BatchMax = batchMax
	return deps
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

func (q *queueHub) rev(ref string) string {
	q.t.Helper()
	return gitkit.RevParse(q.t, q.h.PrimeWorktree(), ref)
}

// parentHolds reports whether the parent's head holds the file name.
func (q *queueHub) parentHolds(name string) bool {
	q.t.Helper()
	return gitkit.Git(q.t, q.h.PrimeWorktree(), "ls-tree", "--name-only", "HEAD", "--", name) != ""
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

func (q *queueHub) requireOutcome(slug string, want landingqueue.Outcome) {
	q.t.Helper()
	if entry, found := q.queued(slug); !found || entry.Outcome != want {
		q.t.Errorf("entry of %s = %+v, %v; want outcome %q", slug, entry, found, want)
	}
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

// pushUpstream commits content to name on the parent branch of origin alone, from another clone.
// It returns the function that pushes that commit.
func (q *queueHub) pushUpstream(name, content string) func() {
	q.t.Helper()
	clone := q.clone(q.h.CodeBare, q.branch)
	gitkit.CommitFile(q.t, clone, name, content, "upstream: "+name)
	return func() { gitkit.Git(q.t, clone, "push", "-q") }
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

// squashOntoParent squash-merges the task branch of slug into the parent's checkout, as an operator does by hand.
// It returns the squash commit.
func (q *queueHub) squashOntoParent(slug string) string {
	q.t.Helper()
	gitkit.Git(q.t, q.h.PrimeWorktree(), "merge", "--squash", q.branches[slug])
	gitkit.Git(q.t, q.h.PrimeWorktree(), "commit", "-q", "-m", "squash "+slug)
	return q.primeHead()
}

// requireLandingStop fails unless Finalize over deps ends Stuck with a reason that starts with the landing stop prefix.
func (q *queueHub) requireLandingStop(deps landingshed.Deps) {
	q.t.Helper()
	outcome, pointer, err := q.call(deps)
	if err != nil || outcome != shedengine.Stuck || !strings.HasPrefix(pointer.Reason, landingshed.LandingStopPrefix) {
		q.t.Fatalf("Call() = %q, %+v, %v; want a landing stop", outcome, pointer, err)
	}
}

// TestFinalizeQueue_SingleRunFlow lands single queued runs one after another over one hub.
// Its phases cover what a run writes to the queue and how it lands alone under the parent lock.
// They also cover what a pull-request landing writes.
// Its conflict phase uses the standing session fake, shedfake.MergeShuttle.
// That is a stated exception to PATTERN-test-stand-ins, since no recorded session stand-in exists.
// The phases share one hub and run one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_SingleRunFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "ARunWithAPullRequestRecordLandsThroughGitHubWithNoEntryAndOneMerge", func(q *queueHub) {
		t := q.t
		q.addWorked("req")
		member := q.deps("req", true, "true")
		record := pullrequest.Record{Number: 7, URL: "https://github.com/acme/widgets/pull/7"}
		if err := pullrequest.WriteRecord(member.PullRequest.RecordPath, member.PullRequest.RecordLockPath, record); err != nil {
			t.Fatalf("WriteRecord: %v", err)
		}
		if err := member.PullRequest.CommitRecord(); err != nil {
			t.Fatalf("CommitRecord: %v", err)
		}
		api := &prkit.API{}
		api.Script(prkit.MethodStatus, prkit.Answer{Status: pullrequest.Status{State: pullrequest.StateOpen}})
		githubOrigin(&member, api)
		q.setPullRequestMode("req", beamsetting.PullRequestTrail)
		entryWritten := false
		land := member.LandLocally
		member.LandLocally = func(tip string) error {
			_, found := q.queued("req")
			entryWritten = entryWritten || found
			return land(tip)
		}

		q.requireDone(member)

		if len(api.Calls(prkit.MethodMerge)) != 1 || !q.parentHolds("req.txt") || entryWritten {
			t.Errorf("GitHub merges = %v, parent holds req = %v, entry at the landing = %v; want one merge, req landed and no entry",
				api.Calls(prkit.MethodMerge), q.parentHolds("req.txt"), entryWritten)
		}
	})

	for _, tt := range []struct {
		name      string
		slug      string
		squash    bool
		mode      string
		trueMerge bool
	}{
		{name: "ASquashingRunsEntry", slug: "squashing", squash: true},
		{name: "ANonSquashingRunsEntry", slug: "nonsquashing", trueMerge: true},
		{name: "AMergeInRunsEntry", slug: "mergein", squash: true, mode: beamsetting.PullRequestMergeIn, trueMerge: true},
	} {
		q.phase(t, tt.name, func(q *queueHub) {
			t := q.t
			q.addWorked(tt.slug)
			deps := q.deps(tt.slug, tt.squash, "true")
			// No layer takes merge-in, which the lookup answers for a beam's merge task alone, so the row tells it.
			if tt.mode != "" {
				mode := tt.mode
				deps.PullRequest.Mode = func() (string, error) { return mode, nil }
			}
			head := q.taskHead(tt.slug)
			var entry landingqueue.Entry
			var records string
			record := deps.RecordLanding
			deps.RecordLanding = func(commit string, emptyDiff bool) error {
				entry, _ = q.queued(tt.slug)
				records = gitkit.RevParse(t, q.h.PairRecordsSibling(tt.slug), "HEAD")
				return record(commit, emptyDiff)
			}
			start := time.Now().UTC()

			q.requireDone(deps)

			message := "Land " + tt.slug + "\n\nThe work of " + tt.slug + ".\n\n" + fabriclayout.LandingTrailerKey + ": " + tt.slug
			if entry.Slug != tt.slug || entry.TaskHead != head || entry.RecordsHead != records || entry.Message != message || entry.TrueMerge != tt.trueMerge {
				t.Errorf("entry = %+v; want slug %s at task head %s, records %s, message %q, TrueMerge %v", entry, tt.slug, head, records, message, tt.trueMerge)
			}
			if entry.JoinedAt.Before(start) || entry.JoinedAt.After(time.Now().UTC()) {
				t.Errorf("entry joined at %v; want a time during the call", entry.JoinedAt)
			}
			parents := strings.Fields(gitkit.Git(t, q.h.PrimeWorktree(), "log", "-1", "--format=%P"))
			if (len(parents) == 2) != tt.trueMerge {
				t.Errorf("landing parents = %v; want two only for a true merge (%v)", parents, tt.trueMerge)
			}
		})
	}

	q.phase(t, "ARunLandsAloneUnderTheLockWithItsGateRecordAndIndexRow", func(q *queueHub) {
		t := q.t
		q.addWorked("alone")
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
		if got := gitkit.RevParse(t, q.h.PrimeWorktree(), "HEAD^1"); got != parent {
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

	q.phase(t, "AConflictEntryRunsItsSessionUnlockedAndLandsAlone", func(q *queueHub) {
		t := q.t
		q.addWorked("clashing")
		q.commitOnParent("clashing.txt", "parent\n")
		q.pushParent()
		q.enqueue("clashing", landingqueue.OutcomeConflict, "")
		deps := q.deps("clashing", true, "true")
		underLock := false
		shuttle := q.resolvingShuttle(deps, "clashing", "clashing.txt", &underLock)
		deps.Shuttle = shuttle

		q.requireDone(deps)

		if len(shuttle.Specs) != 1 || underLock {
			t.Errorf("sessions = %d, under the lock = %v; want one with no lock held", len(shuttle.Specs), underLock)
		}
		if got := gitkit.Git(t, q.h.PrimeWorktree(), "show", "HEAD:clashing.txt"); got != "resolved" {
			t.Errorf("parent clashing.txt = %q; want the resolved content landed", got)
		}
	})
}

// TestFinalizeQueue_SingleRunLockAndBackstop lands single queued runs one after another over one hub.
// Its phases cover how a run frees and retakes the parent lock around a session or a fixer.
// They also cover what the parent's backstop seams read from the real repository.
// Its session phases use the standing session fakes, shedfake.MergeShuttle and a fixer seat fake.
// That is a stated exception to PATTERN-test-stand-ins, since no recorded session stand-in exists.
// The phases share one hub and run one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_SingleRunLockAndBackstop(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	for _, tt := range []struct {
		name    string
		slug    string
		outcome landingqueue.Outcome
	}{
		{"AMergeUnderTheLockThatNeedsASessionFreesTheLockFirst", "needs", ""},
		{"AFailedEntrysMergeUnderTheLockThatNeedsASessionFreesTheLockFirst", "needsfailed", landingqueue.OutcomeFailed},
	} {
		q.phase(t, tt.name, func(q *queueHub) {
			t := q.t
			q.addWorked(tt.slug)
			if tt.outcome != "" {
				q.enqueue(tt.slug, tt.outcome, q.primeHead())
			}
			deps := q.deps(tt.slug, true, "true")
			file := tt.slug + ".txt"
			// The parent gains a conflicting commit between the unlocked merge and the one under the lock.
			beforeSync(&deps, func() {
				q.commitOnParent(file, "parent\n")
				q.pushParent()
			})
			underLock := false
			shuttle := q.resolvingShuttle(deps, tt.slug, file, &underLock)
			deps.Shuttle = shuttle
			// Another run takes the freed lock during the session, so the run has to wait for it again.
			self := proc.SelfRecord()
			other := parentlock.Owner{Slug: "other", Pair: t.TempDir(), RunID: "other", PID: self.PID, StartTime: self.StartTime}
			during := shuttle.DuringRun
			shuttle.DuringRun = func(call int, spec shuttleengine.Spec) {
				during(call, spec)
				if attempt, err := deps.Lock.Store.TryAcquire(q.branch, other); err != nil || !attempt.Granted {
					t.Errorf("TryAcquire() = %+v, %v; want the freed lock granted", attempt, err)
				}
			}
			var front []bool
			paused := deps.Lock.PauseRequested
			deps.Lock.PauseRequested = func() (bool, error) {
				locks, err := deps.Lock.Store.List()
				if err != nil {
					t.Errorf("List() = %v", err)
				}
				for _, held := range locks {
					for _, ticket := range held.Waiters {
						front = append(front, ticket.Front)
					}
				}
				if _, err := deps.Lock.Store.Release(q.branch, other); err != nil {
					t.Errorf("Release() = %v", err)
				}
				return paused()
			}

			q.requireDone(deps)

			if len(shuttle.Specs) != 1 || underLock {
				t.Errorf("sessions = %d, under the lock = %v; want one with no lock held", len(shuttle.Specs), underLock)
			}
			if len(front) == 0 || slices.Contains(front, false) {
				t.Errorf("front flags of the retake's tickets = %v; want a ticket at the front", front)
			}
		})
	}

	q.phase(t, "AFailedEntryGatesAloneUnderTheLockAndKeepsItsOutcomeWhileTheFixerRuns", func(q *queueHub) {
		t := q.t
		q.addWorked("failing")
		q.enqueue("failing", landingqueue.OutcomeFailed, q.primeHead())
		gate, record := q.recordingGate()
		deps := q.deps("failing", true, gate+"; false")
		var during landingqueue.Outcome
		seats := &spentFixerSeats{onRun: func() {
			entry, _ := q.queued("failing")
			during = entry.Outcome
		}}
		deps.FixerSeats = seats

		q.requireLandingStop(deps)

		runs, log := gateRuns(t, record)
		if runs == 0 || !strings.Contains(log, `"failing"`) {
			t.Errorf("gate runs = %d, log %q; want the gate run under the run's parent lock", runs, log)
		}
		if seats.runs != 1 || during != landingqueue.OutcomeFailed {
			t.Errorf("fixer runs = %d, outcome during it = %q; want one over a failed entry", seats.runs, during)
		}
	})

	// The backstop seams of landingDeps read the real repository: each step marks a commit as moved by a dead leader.
	q.phase(t, "TheBackstopSeamsWriteALandingOnlyForAHeldUnpushedCommit", func(q *queueHub) {
		t := q.t
		q.addWorked("backstop")
		pair := q.location("backstop")
		steps := []struct {
			name string
			// arrange changes what the parent's upstream or the mark's commit reads as.
			arrange      func(commit *string)
			restore      func()
			pushSkipped  bool
			wantLandings int
		}{
			{name: "NoUpstream", arrange: func(*string) { q.unsetUpstream() }, restore: q.restoreUpstream, wantLandings: 1},
			{name: "PrunedTrackingRef", arrange: func(*string) {
				gitkit.Git(t, q.h.PrimeWorktree(), "update-ref", "-d", "refs/remotes/origin/"+q.branch)
			}, restore: func() { gitkit.Git(t, q.h.PrimeWorktree(), "fetch", "-q", "origin") }},
			{name: "CommitTheRepositoryLacks", arrange: func(commit *string) { *commit = strings.Repeat("1", 40) }},
			{name: "PushesSkipped", pushSkipped: true},
		}
		for i, step := range steps {
			slug := "moved" + strconv.Itoa(i)
			commit := q.commitOnParent(slug+".txt", "moved\n")
			if step.arrange != nil {
				step.arrange(&commit)
			}
			mark := landingqueue.MoveMark{Members: []landingqueue.MarkMember{{Slug: slug, Commit: commit, Records: commit}}}
			if err := q.store.WriteMark(mark); err != nil {
				t.Fatalf("%s: WriteMark: %v", step.name, err)
			}
			lock := parentLockDeps(pair, shedrun.SelfRunID, shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID))
			deps := landingDeps(pair, shedrun.RecipeTapestry, websterengine.Geometry{}, q.branches["backstop"], q.branch, step.pushSkipped,
				modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(pair), lock)

			if _, err := deps.Queue.Backstop(deps.Backstop); err != nil {
				t.Fatalf("%s: Backstop() error = %v", step.name, err)
			}

			written := 0
			for _, landing := range q.entry(pushledger.LandingKey).Landings {
				if landing.Run == slug {
					written++
				}
			}
			if written != step.wantLandings {
				t.Errorf("%s: landings of %s = %d; want %d", step.name, slug, written, step.wantLandings)
			}
			if _, found, err := q.store.ReadMark(); err != nil || found {
				t.Errorf("%s: move mark stands = %v, %v; want it removed", step.name, found, err)
			}
			if step.restore != nil {
				step.restore()
			}
		}
		q.pushParent()
	})

	// A parent with no upstream has its tip read under the parent lock, before the unlocked merge.
	q.phase(t, "TheLockedTipReadFinishesAStandingMarkBeforeItReadsTheTip", func(q *queueHub) {
		t := q.t
		q.addWorked("tip")
		q.unsetUpstream()
		t.Cleanup(q.restoreUpstream)
		mark := landingqueue.MoveMark{}
		for _, slug := range []string{"markedone", "markedtwo"} {
			commit := q.commitOnParent(slug+".txt", slug+"\n")
			mark.Members = append(mark.Members, landingqueue.MarkMember{Slug: slug, Commit: commit, Records: commit})
		}
		if err := q.store.WriteMark(mark); err != nil {
			t.Fatalf("WriteMark: %v", err)
		}
		deps := q.deps("tip", true, "true")
		read := deps.ReadParentTips
		var atFirstTip []pushledger.Landing
		reads := 0
		deps.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
			if !fetch {
				if reads++; reads == 1 {
					for _, landing := range q.entry(pushledger.LandingKey).Landings {
						if strings.HasPrefix(landing.Run, "marked") {
							atFirstTip = append(atFirstTip, landing)
						}
					}
				}
			}
			return read(fetch)
		}

		q.requireDone(deps)

		if len(atFirstTip) != 2 || atFirstTip[0].Tip != mark.Members[0].Commit || atFirstTip[1].Tip != mark.Members[1].Commit {
			t.Errorf("landings at the first tip read = %+v; want one per marked commit %+v", atFirstTip, mark.Members)
		}
	})

	q.phase(t, "ABackstopThatMarksTheRunLandedIsFollowedByNoMerge", func(q *queueHub) {
		t := q.t
		q.addWorked("marked")
		q.unsetUpstream()
		t.Cleanup(q.restoreUpstream)
		moved := q.commitOnParent("movedbymark.txt", "moved\n")
		q.enqueue("marked", "", "")
		records := gitkit.RevParse(t, q.h.PairRecordsSibling("marked"), "HEAD")
		mark := landingqueue.MoveMark{Members: []landingqueue.MarkMember{{Slug: "marked", Commit: moved, TaskHead: q.taskHead("marked"), Records: records}}}
		if err := q.store.WriteMark(mark); err != nil {
			t.Fatalf("WriteMark: %v", err)
		}
		deps := q.deps("marked", true, "true")
		head := q.taskHead("marked")

		q.requireDone(deps)

		if q.taskHead("marked") != head || q.primeHead() != moved {
			t.Errorf("task head = %s, prime head = %s; want %s and %s with nothing merged", q.taskHead("marked"), q.primeHead(), head, moved)
		}
	})
}

// TestFinalizeQueue_FailureFlow drives queued Finalize runs into failures one after another over one hub.
// Each phase provokes its failure through state: an unreadable file, a dirtied parent, a read-only directory.
// The phases share one hub and run one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_FailureFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "AFailedModeReadWritesNoEntryAndHalts", func(q *queueHub) {
		q.addWorked("moderead")
		q.setPullRequestMode("moderead", beamsetting.PullRequestTrail)
		deps := q.deps("moderead", true, "true")
		permkit.Chmod(q.t, configengine.ConfigFile(q.location("moderead").AnchorPath(), beamsetting.Module), 0)

		q.requireLandingStop(deps)

		if _, found := q.queued("moderead"); found {
			q.t.Error("an entry stands; want none")
		}
	})

	q.phase(t, "AParentDirtiedDuringTheGateIsStuckAndUnmoved", func(q *queueHub) {
		t := q.t
		q.addWorked("dirtying", "dirtywaiter")
		q.commitOnParent("tracked.txt", "tracked\n")
		q.pushParent()
		t.Cleanup(func() { gitkit.Git(t, q.h.PrimeWorktree(), "checkout", "--", "tracked.txt") })
		q.join("dirtywaiter", true)
		gate := fmt.Sprintf("echo dirt >> '%s/tracked.txt'", filepath.ToSlash(q.h.PrimeWorktree()))
		deps := q.leader("dirtying", 5, gate)
		before := q.primeHead()

		outcome, pointer, err := q.call(deps)

		if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, "tracked.txt") {
			t.Fatalf("Call() = %q, %+v, %v; want Stuck naming tracked.txt", outcome, pointer, err)
		}
		if _, found, err := q.store.ReadMark(); err != nil || found || q.primeHead() != before {
			t.Errorf("move mark stands = %v, %v, prime head = %s; want no mark and %s", found, err, q.primeHead(), before)
		}
		q.requireOutcome("dirtywaiter", "")
	})

	// A landing that stopped during its gate leaves the task worktree detached at a chain commit.
	for _, tt := range []struct {
		name          string
		slug          string
		marked, dirty bool
	}{
		{"ADirtyWorktreeIsStuckNamingItsPaths", "detacheddirty", true, true},
		{"AWorktreeWithNoMarkerIsStuckNamingItsCommit", "detachedbare", false, false},
	} {
		q.phase(t, "ResumedDetached_"+tt.name, func(q *queueHub) {
			t := q.t
			q.addWorked(tt.slug)
			pair := q.location(tt.slug)
			deps := q.deps(tt.slug, true, "true")
			handle, err := fabricengine.Open(pair)
			if err != nil {
				t.Fatalf("fabricengine.Open: %v", err)
			}
			head, parent := q.taskHead(tt.slug), q.primeHead()
			chain, err := handle.BuildLandingChain(parent, []fabricengine.ChainLink{{Slug: tt.slug, TaskHead: head, Message: "land " + tt.slug}})
			if err != nil || len(chain.Commits) != 1 {
				t.Fatalf("BuildLandingChain() = %+v, %v; want one commit", chain, err)
			}
			commit := chain.Commits[0].Commit
			if err := handle.CheckoutDetached(commit); err != nil {
				t.Fatalf("CheckoutDetached: %v", err)
			}
			want := commit
			if tt.marked {
				if err := fabricengine.WriteDetachMarker(pair, q.branches[tt.slug]); err != nil {
					t.Fatalf("WriteDetachMarker: %v", err)
				}
			}
			if tt.dirty {
				if err := os.WriteFile(filepath.Join(pair.WorktreePath(), "stray.txt"), []byte("stray\n"), 0o644); err != nil {
					t.Fatalf("write a stray file: %v", err)
				}
				want = "stray.txt"
			}

			outcome, pointer, err := q.call(deps)

			if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, want) {
				t.Fatalf("Call() = %q, %+v, %v; want Stuck naming %s", outcome, pointer, err, want)
			}
			if got := gitkit.RevParse(t, pair.WorktreePath(), "refs/heads/"+q.branches[tt.slug]); got != head || q.primeHead() != parent {
				t.Errorf("task branch = %s, parent head = %s; want %s and %s unchanged", got, q.primeHead(), head, parent)
			}
		})
	}

	q.phase(t, "ABackstopThatCannotWriteALandingEndsTheCallBeforeAnyMergeUnderTheLock", func(q *queueHub) {
		t := q.t
		q.addWorked("unwritable")
		moved := q.commitOnParent("other.txt", "other\n")
		mark := landingqueue.MoveMark{Members: []landingqueue.MarkMember{{Slug: "other", Commit: moved, Records: moved}}}
		if err := q.store.WriteMark(mark); err != nil {
			t.Fatalf("WriteMark: %v", err)
		}
		t.Cleanup(func() { _ = q.store.RemoveMark() })
		gate, record := q.recordingGate()
		deps := q.deps("unwritable", true, gate)
		entry := pushledger.EntryPath(q.h.Path, pushledger.LandingKey)
		ledger := filepath.Dir(entry)
		if err := os.MkdirAll(ledger, 0o755); err != nil {
			t.Fatalf("create the ledger: %v", err)
		}
		// With its lock files present the ledger still reads, and no entry can be written into it.
		for _, lockFile := range []string{entry + ".lock", filepath.Join(ledger, "ledger.lock")} {
			if err := os.WriteFile(lockFile, nil, 0o644); err != nil {
				t.Fatalf("create the ledger lock: %v", err)
			}
		}
		permkit.Chmod(t, ledger, 0o500)
		head := q.taskHead("unwritable")

		outcome, _, err := q.call(deps)

		if outcome != "" || err == nil || !strings.Contains(err.Error(), "write the landing of other") {
			t.Fatalf("Call() = %q, %v; want the backstop's write error", outcome, err)
		}
		runs, _ := gateRuns(t, record)
		if q.primeHead() != moved || q.taskHead("unwritable") != head || runs != 0 {
			t.Errorf("prime head = %s, task head = %s, gate runs = %d; want %s, %s and no gate", q.primeHead(), q.taskHead("unwritable"), runs, moved, head)
		}
	})

	q.phase(t, "AFailedEntryRemovalKeepsDone", func(q *queueHub) {
		q.addWorked("keptentry")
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

	q.phase(t, "AQueueDirectoryThatIsAFileFailsTheCallBeforeAnyMerge", func(q *queueHub) {
		t := q.t
		q.addWorked("nodir")
		deps := q.deps("nodir", true, "true")
		if err := os.RemoveAll(q.store.Dir); err != nil {
			t.Fatalf("remove the queue directory: %v", err)
		}
		if err := os.WriteFile(q.store.Dir, []byte("not a directory\n"), 0o644); err != nil {
			t.Fatalf("write the queue directory as a file: %v", err)
		}
		t.Cleanup(func() { _ = os.Remove(q.store.Dir) })
		before := q.primeHead()

		outcome, _, err := q.call(deps)

		if outcome != "" || err == nil || !strings.Contains(err.Error(), "landing queue") {
			t.Fatalf("Call() = %q, %v; want an error naming the landing queue", outcome, err)
		}
		if q.primeHead() != before {
			t.Errorf("prime head = %s; want it unmoved at %s", q.primeHead(), before)
		}
	})
}

// TestFinalizeQueue_AFlakyBatchGateLandsTheBatchWithNoFlakySection pins a batch gate whose failed test passes alone.
// The rerun runs that test alone, never the whole gate again,
// and the batch lands with no flaky section in the leader's landing message.
// It is not parallel: t.Setenv puts a stand-in `lym` first on PATH, which is process-global state.
func TestFinalizeQueue_AFlakyBatchGateLandsTheBatchWithNoFlakySection(t *testing.T) {
	tiergate.Require(t, 1)

	bin := t.TempDir()
	calls := filepath.Join(bin, "calls.log")
	if err := os.WriteFile(filepath.Join(bin, "lym"), []byte("#!/bin/sh\necho \"$*\" >> '"+filepath.ToSlash(calls)+"'\n"), 0o755); err != nil {
		t.Fatalf("write the stand-in lym: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	q := newQueueHub(t)
	q.addWorked("one", "two")
	q.join("two", true)
	flag := filepath.ToSlash(filepath.Join(t.TempDir(), "failed"))
	gate, record := q.headGate("")
	failFirst := fmt.Sprintf("; if [ ! -e '%[1]s' ]; then touch '%[1]s'; printf '%%s\\n' '%[2]s' 'tier0 (exit 1), log /runs/a.log:' '  example.com/m/a TestA:'; exit 1; fi", flag, gateslot.FailureReportHeader)

	q.requireDone(q.leader("one", 5, gate+failFirst))

	if got := detachedRuns(recordedLines(t, record)); got != 1 {
		t.Errorf("whole batch gate runs = %d; want the one that failed", got)
	}
	wantAlone := "gate test --wait --stop-on-fail --tier 0 example.com/m/a -- -run ^(TestA)$"
	if got := recordedLines(t, calls); len(got) != 1 || got[0] != wantAlone {
		t.Errorf("lym calls = %q; want the one rerun %q", got, wantAlone)
	}
	if message := gitkit.Git(t, q.h.PrimeWorktree(), "log", "-1", "--format=%B", "HEAD~1"); strings.Contains(message, "Flaky") || !q.parentHolds("two.txt") {
		t.Errorf("leader's landing message = %q, parent holds two = %v; want no flaky section and the batch landed", message, q.parentHolds("two.txt"))
	}
}
