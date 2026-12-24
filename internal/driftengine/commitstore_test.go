// commitstore_test.go — the rig of the driftengine tier 0 tests: the in-memory records store, each verb's fixture over it,
// and the tree writers, readers and config seeders those tests share.
// The store fakes the three seams that commit with trailers, find a trailer's commit and read a file at a commit.

package driftengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
)

// fakeRecordsCommit is one commit of a commitStore: the whole tree as of the commit and its trailers.
type fakeRecordsCommit struct {
	sha      string
	codeHead string
	trailers []fabriclayout.Trailer
	files    map[string][]byte
}

// commitStore is a fake records store that keeps each commit's tree in memory.
// A commit takes each path it is told to commit from root, or drops the path when it is absent on disk.
// It starts from the previous commit's tree.
type commitStore struct {
	root string
	// codeHead is the code HEAD the Head seam reports;
	// a test sets it between commits.
	codeHead string

	mu      sync.Mutex
	commits []fakeRecordsCommit
}

// newCommitStore returns an empty store over a fresh anchor root.
func newCommitStore(t *testing.T) *commitStore {
	t.Helper()
	return &commitStore{root: t.TempDir(), codeHead: "code-head-0"}
}

// deps returns a Deps over p whose commit, trailer and file-at seams read and write the store.
// A test sets any other seam on the returned value.
func (s *commitStore) deps(p Paths) Deps {
	return Deps{
		Paths:        p,
		WorktreeRoot: s.root,
		Head:         func() (string, error) { return s.codeHead, nil },
		CommitWithTrailers: func(relPaths []string, trailers []fabriclayout.Trailer) error {
			return s.commit(relPaths, trailers)
		},
		TrailerCommit: s.trailerCommit,
		FileAt:        s.fileAt,
	}
}

// commit adds a commit of relPaths with trailers.
func (s *commitStore) commit(relPaths []string, trailers []fabriclayout.Trailer) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	files := map[string][]byte{}
	if len(s.commits) > 0 {
		for rel, data := range s.commits[len(s.commits)-1].files {
			files[rel] = data
		}
	}
	for _, rel := range relPaths {
		data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(rel)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			delete(files, rel)
		case err != nil:
			return err
		default:
			files[rel] = data
		}
	}
	s.commits = append(s.commits, fakeRecordsCommit{
		sha:      fmt.Sprintf("commit-%d", len(s.commits)+1),
		codeHead: s.codeHead,
		trailers: slices.Clone(trailers),
		files:    files,
	})
	return nil
}

// trailerCommit finds the newest or the oldest commit carrying key, with the key's last value in that commit.
func (s *commitStore) trailerCommit(key string, newest bool) (fabriclayout.TrailerCommit, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order := slices.Clone(s.commits)
	if newest {
		slices.Reverse(order)
	}
	for _, commit := range order {
		for _, trailer := range slices.Backward(commit.trailers) {
			if trailer.Key == key {
				return fabriclayout.TrailerCommit{SHA: commit.sha, Value: trailer.Value, CodeHead: commit.codeHead}, true, nil
			}
		}
	}
	return fabriclayout.TrailerCommit{}, false, nil
}

// fileAt returns relPath as the commit rev holds it.
func (s *commitStore) fileAt(rev, relPath string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, commit := range s.commits {
		if commit.sha == rev {
			data, found := commit.files[relPath]
			return data, found, nil
		}
	}
	return nil, false, fmt.Errorf("commitStore: no commit %q", rev)
}

// requireRecordsCommits checks the store grew by exactly n commits since before, each carrying Drift-Records and no seal.
func requireRecordsCommits(t *testing.T, store *commitStore, before, n int) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.commits) != before+n {
		t.Fatalf("%d commits, %d before; want %d more", len(store.commits), before, n)
	}
	for _, commit := range store.commits[before:] {
		hasKey := func(key string) bool {
			return slices.ContainsFunc(commit.trailers, func(trailer fabriclayout.Trailer) bool { return trailer.Key == key })
		}
		if !hasKey(RecordsTrailerKey) || hasKey(SealTrailerKey) {
			t.Errorf("commit %s trailers = %v; want %s and no %s", commit.sha, commit.trailers, RecordsTrailerKey, SealTrailerKey)
		}
	}
}

// baselineFixture is the fake world one DriftBaseline pass runs in, with counters of what the pass did.
type baselineFixture struct {
	t     *testing.T
	store *commitStore
	paths Paths
	deps  Deps

	// head, branchPoint and dirty are what the git seams read.
	head, branchPoint string
	dirty             []string
	// declared is whether drift.yaml declares a capture command.
	declared bool
	// disabled switches drift off, and configErr fails the config load.
	disabled  bool
	configErr error
	// configScope is the drift config's scope key.
	configScope string
	// startErr is what StartCapture answers, and runRecord what RunCapture answers.
	startErr  error
	runRecord CaptureRecord
	// onSleep runs at each Sleep with the 1-based call number.
	onSleep func(call int)

	// seats must stay untouched, since no row of the baseline spawns an agent.
	seats   *shedfake.SeatRunner
	starts  int
	runs    int
	sleeps  []time.Duration
	commits [][]string
	// endedRoles holds the roles of each call of EndRoles, and scopeAtEnd whether a scope was recorded when it was called.
	endedRoles [][]string
	scopeAtEnd []bool
}

// newBaselineFixture returns a fixture whose HEAD is on the branch point and whose capture is declared.
// It runs over a fresh records store.
func newBaselineFixture(t *testing.T) *baselineFixture {
	t.Helper()
	store := newCommitStore(t)
	f := &baselineFixture{t: t, store: store, paths: NewPaths(store.root), head: "aaa", branchPoint: "aaa", declared: true, seats: &shedfake.SeatRunner{}}
	f.runRecord = CaptureRecord{State: CapturePassed}

	d := store.deps(f.paths)
	d.Config = func() (Config, error) {
		if f.configErr != nil {
			return Config{}, f.configErr
		}
		cfg := Config{Enabled: !f.disabled, Scope: f.configScope, Diff: DiffLines, KeyPatterns: []string{keyValuePattern}, Volatile: Volatile{Keys: []string{"captured_at"}}}
		if f.declared {
			cfg.Capture = CommandStep{Command: "capture {baseline_dir}", Dir: ".", TimeoutMin: 1}
		}
		return cfg, nil
	}
	d.Status = func() (shedengine.Status, error) {
		return shedengine.Status{CurrentProducer: "Drift-Baseline", State: shedengine.StateRunning}, nil
	}
	d.Head = func() (string, error) { return f.head, nil }
	d.BranchPoint = func() (string, error) { return f.branchPoint, nil }
	d.DirtyPaths = func() ([]string, error) { return f.dirty, nil }
	d.Commit = func(rel []string) error {
		f.commits = append(f.commits, slices.Clone(rel))
		return nil
	}
	d.Seats = f.seats
	d.EndRoles = func(roles []string) error {
		f.endedRoles = append(f.endedRoles, slices.Clone(roles))
		_, found, err := ReadScope(f.paths)
		f.scopeAtEnd = append(f.scopeAtEnd, found)
		return err
	}
	d.StartCapture = func() error {
		f.starts++
		return f.startErr
	}
	d.RunCapture = func(context.Context) (CaptureRecord, error) {
		f.runs++
		return f.runRecord, nil
	}
	d.Sleep = func(_ context.Context, delay time.Duration) error {
		f.sleeps = append(f.sleeps, delay)
		if f.onSleep != nil {
			f.onSleep(len(f.sleeps))
		}
		return nil
	}
	f.deps = d
	return f
}

// seedScopeRecord writes rec as the scope record, as a run seeded without the records guard holds it.
func (f *baselineFixture) seedScopeRecord(rec ScopeRecord) {
	f.t.Helper()
	if err := UpdateScope(f.paths, func(ScopeRecord, bool) (ScopeRecord, error) { return rec, nil }); err != nil {
		f.t.Fatal(err)
	}
}

// seedBaseline writes a baseline directory with one file, for a counted capture to digest.
func (f *baselineFixture) seedBaseline() {
	f.t.Helper()
	writeTree(f.t, f.paths.BaselineDir, map[string]string{"a.txt": "x=1\n"})
}

// writeCapture writes rec as the capture record.
func (f *baselineFixture) writeCapture(rec CaptureRecord) {
	f.t.Helper()
	if err := WriteCapture(f.paths, rec); err != nil {
		f.t.Fatal(err)
	}
}

// holdCaptureLock holds the capture lock until the returned release runs.
func (f *baselineFixture) holdCaptureLock() (release func()) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.paths.CaptureLock), 0o755); err != nil {
		f.t.Fatal(err)
	}
	held, taken, err := lock.TryAcquireWriteLock(f.paths.CaptureLock)
	if err != nil || !taken {
		f.t.Fatalf("hold the capture lock: taken %v, err %v", taken, err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			_ = held.Release()
		}
	}
	f.t.Cleanup(release)
	return release
}

// recaptureFixture is the Drift-Baseline fixture with the run at Dependency-Await and HEAD on the merged tip.
// Its detached start writes childRecord as the capture record when set.
type recaptureFixture struct {
	*baselineFixture
	childRecord *CaptureRecord
}

// newRecaptureFixture returns a fixture whose HEAD and branch point are tip and whose run is running at Dependency-Await.
func newRecaptureFixture(t *testing.T, tip string) *recaptureFixture {
	t.Helper()
	f := &recaptureFixture{baselineFixture: newBaselineFixture(t)}
	f.head, f.branchPoint = tip, tip
	f.deps.Status = func() (shedengine.Status, error) {
		return shedengine.Status{CurrentProducer: captureRowDependencyAwait, State: shedengine.StateRunning}, nil
	}
	f.deps.StartCapture = func() error {
		f.starts++
		if f.startErr != nil {
			return f.startErr
		}
		if f.childRecord != nil {
			f.writeCapture(*f.childRecord)
		}
		return nil
	}
	return f
}

// checkFixture is a Check over an in-memory records store whose capture and compare seams are fakes.
type checkFixture struct {
	t     *testing.T
	store *commitStore
	deps  Deps
	// status is the row the Status seam reports.
	status string
	// config is what the Config seam loads.
	config Config
	// current is the files the next current capture writes, and captureFails makes it fail instead.
	current      map[string]string
	captureFails bool
	// compare is what the Compare seam returns.
	compare CompareResult
	// captures and compares count the calls of the two seams.
	captures, compares int
}

// newCheckFixture returns a fixture at Drift-Verify, past Drift-Expect, with the lines mode and the key=value pattern.
func newCheckFixture(t *testing.T) *checkFixture {
	t.Helper()
	store := newCommitStore(t)
	f := &checkFixture{
		t:       t,
		store:   store,
		status:  "Drift-Verify",
		config:  Config{Diff: DiffLines, KeyPatterns: []string{keyValuePattern}},
		compare: CompareResult{Passed: true},
	}
	f.deps = store.deps(NewPaths(store.root))
	f.deps.Rows = []string{"Record-Write", expectRow, "Drift-Verify"}
	f.deps.Config = func() (Config, error) { return f.config, nil }
	f.deps.Status = func() (shedengine.Status, error) { return shedengine.Status{CurrentProducer: f.status}, nil }
	f.deps.CaptureCurrent = func(context.Context) (CurrentCapture, error) {
		f.captures++
		if f.captureFails {
			return CurrentCapture{Log: "/logs/current.log", Reason: "exit 3"}, nil
		}
		dir := t.TempDir()
		writeTree(t, dir, f.current)
		return CurrentCapture{Dir: dir, Log: "/logs/current.log", Passed: true}, nil
	}
	f.deps.Compare = func(context.Context) (CompareResult, error) {
		f.compares++
		return f.compare, nil
	}
	return f
}

// seed writes the baseline files and a passed capture record at the store's code head.
// It commits the scope record with the baseline's digest as one records commit.
func (f *checkFixture) seed(scope ScopeRecord, baseline map[string]string) {
	f.t.Helper()
	p := f.deps.Paths
	writeTree(f.t, p.BaselineDir, baseline)
	digest, err := BaselineDigest(p.BaselineDir)
	if err != nil {
		f.t.Fatalf("BaselineDigest() = _, %v; want nil", err)
	}
	if err := WriteCapture(p, CaptureRecord{State: CapturePassed, Head: f.store.codeHead}); err != nil {
		f.t.Fatalf("WriteCapture() = %v; want nil", err)
	}
	change := func(s *ScopeRecord, _ *JudgedRecord) error { *s = scope; return nil }
	if err := WriteRecords(f.deps, change, fabriclayout.Trailer{Key: BaselineTrailerKey, Value: digest}); err != nil {
		f.t.Fatalf("WriteRecords() = %v; want nil", err)
	}
}

// seal writes expected.yaml and commits it as the seal.
func (f *checkFixture) seal(expected string) {
	f.t.Helper()
	writeTree(f.t, filepath.Dir(f.deps.Paths.Expected), map[string]string{expectedFileName: expected})
	if err := SealExpectation(f.deps); err != nil {
		f.t.Fatalf("SealExpectation() = %v; want nil", err)
	}
}

// edit overwrites a file after it was committed, to give the guards a change to find.
func (f *checkFixture) edit(path, content string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// expectFixture is the fake world one DriftExpect pass runs in.
// It holds a records store, a baseline of two cases and a seat runner whose agent writes expected.yaml.
type expectFixture struct {
	t     *testing.T
	store *commitStore
	paths Paths
	deps  Deps
	seats *shedfake.SeatRunner

	cfg Config
	// commits is what CommitsSince answers, and liveChair whether a probe finds the agent's chair.
	commits   []string
	liveChair bool
	// agentFile is what the scripted agent writes to expected.yaml at each arrival;
	// it writes none when empty.
	agentFile string
	// listings holds the listing file at each agent arrival, and listingPaths the path each ExpectTable call was handed.
	listings     []string
	listingPaths []string
}

// newExpectFixture returns a fixture whose baseline holds a.txt, with a repeated key, and b.txt.
// Its drift config is diff lines with one key pattern.
func newExpectFixture(t *testing.T) *expectFixture {
	t.Helper()
	store := newCommitStore(t)
	f := &expectFixture{t: t, store: store, paths: NewPaths(store.root)}
	f.cfg = Config{Enabled: true, Diff: DiffLines, KeyPatterns: []string{`^(?P<key>[a-z]+)=(?P<value>.*)$`}}
	writeTree(t, f.paths.BaselineDir, map[string]string{"a.txt": "alpha=1\nbeta=2\nfree text\nalpha=3\n", "b.txt": "gamma=4\n"})

	actions := make([]func(), 12)
	for i := range actions {
		actions[i] = f.agentArrives
	}
	f.seats = gateLoopSeats(t, actions)
	f.seats.ProbeFn = func(seatengine.Table) (seatengine.LiveTable, error) {
		if f.liveChair {
			return seatengine.LiveTable{Chair: fakeChair{}}, nil
		}
		return seatengine.LiveTable{}, nil
	}

	f.deps = store.deps(f.paths)
	f.deps.Config = func() (Config, error) { return f.cfg, nil }
	f.deps.CommitsSince = func(string) ([]string, error) { return f.commits, nil }
	f.deps.ExpectTable = func(listing string) (seatengine.Table, error) {
		f.listingPaths = append(f.listingPaths, listing)
		return seatengine.Table{Seats: []seatengine.Seat{{Outputs: []string{f.paths.Expected}}}}, nil
	}
	f.deps.Seats = f.seats
	f.deps.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	return f
}

// agentArrives reads the listing and writes agentFile, as the scripted agent's action at each arrival.
func (f *expectFixture) agentArrives() {
	if listing, err := os.ReadFile(f.paths.Listing); err == nil {
		f.listings = append(f.listings, string(listing))
	}
	if f.agentFile != "" {
		writeFileString(f.t, f.paths.Expected, f.agentFile)
	}
}

// seed records a scope record that counted the baseline at the store's code head, with change applied.
// It writes the record through the records guard.
func (f *expectFixture) seed(change func(*ScopeRecord)) {
	f.t.Helper()
	scope := ScopeRecord{
		Scope:        ScopeFull,
		RecordedAt:   "2026-01-01T00:00:00Z",
		AwaitedAt:    "2026-01-01T00:00:00Z",
		BaselineHead: f.store.codeHead,
		Diff:         f.cfg.Diff,
		KeyPatterns:  f.cfg.KeyPatterns,
	}
	if change != nil {
		change(&scope)
	}
	err := WriteRecords(f.deps, func(recorded *ScopeRecord, _ *JudgedRecord) error {
		*recorded = scope
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

// call runs one DriftExpect pass with an expectation entry of two attempts.
func (f *expectFixture) call() (shedengine.Outcome, shedengine.OutputPointer, error) {
	entry := shuttleengine.GateEntry{Name: "expectation", Attempts: 2, Gate: NewExpectationGate(f.deps)}
	return NewDriftExpect("Drift-Expect", Row{}, entry, f.deps).Call(context.Background())
}

// records reads the two records as the guard returns them.
func (f *expectFixture) records() Records {
	f.t.Helper()
	records, err := ReadRecords(f.deps)
	if err != nil {
		f.t.Fatal(err)
	}
	return records
}

// commitsWith returns the store's commits that carry the trailer key.
func (f *expectFixture) commitsWith(key string) []fakeRecordsCommit {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	var found []fakeRecordsCommit
	for _, commit := range f.store.commits {
		for _, trailer := range commit.trailers {
			if trailer.Key == key {
				found = append(found, commit)
				break
			}
		}
	}
	return found
}

// agentTouched reports whether the seat runner was asked to probe, run or resume anything.
func (f *expectFixture) agentTouched() bool {
	return f.seats.Calls+f.seats.ProbeCalls+f.seats.ResumeCalls > 0
}

// verifyFixture is the fake world one DriftVerify pass runs in.
type verifyFixture struct {
	t     *testing.T
	store *commitStore
	paths Paths
	deps  Deps
	seats *shedfake.SeatRunner

	// head is the code HEAD, which moveHead keeps equal to the store's.
	head string
	// row is the row the Status seam reports.
	row    string
	config Config
	// current holds the next capture's files;
	// captureDir is the last capture's directory, captureFails fails the next.
	current      map[string]string
	captureDir   string
	captureFails bool
	captures     int
	compares     int
	// compare is what the Compare seam returns;
	// caseRulings is the ruling the judge gives each failing case by name.
	compare     CompareResult
	caseRulings map[string]Ruling
	// endedRoles holds the roles of each call of EndRoles.
	endedRoles [][]string
	// liveChair is whether a probe finds the judge's chair.
	liveChair bool
	// codeCheckout and recordsCheckout are the two fake checkouts, and recordsChanged is what RecordsChangedSince answers.
	codeCheckout, recordsCheckout fabriclayout.CheckoutState
	// checkoutsErr, when set, is what the checkouts read fails with, so taking the judge snapshot fails.
	checkoutsErr   error
	recordsChanged []string
	// reviewBase is what the ReviewBase seam answers;
	// changedFiles and commitMessages are what the range's reads answer.
	// addedDiff is the diff of the files the range adds, which the full range diff holds after the changed files' diffs.
	// changedFilesBases, commitMessagesBases and rangeDiffBases hold the base each of those reads was called with.
	reviewBase          string
	changedFiles        []fabriclayout.FileDiff
	addedDiff           string
	commitMessages      []string
	changedFilesBases   []string
	commitMessagesBases []string
	rangeDiffBases      []string
	// fileRulings maps a listed file's path to the loosened checks the judge rules on it;
	// a file with none is ruled none.
	fileRulings map[string][]LoosenedRuling
	// fileCarriedBy maps a listed file's path to the files the judge names as carrying its removed checks.
	fileCarriedBy map[string][]string
	// rulings maps a cell's "<case> <key>" to its ruling, which defaults to matching;
	// rangeChecked is the open-range note.
	rulings      map[string]Ruling
	rangeChecked string
	// onArrival runs at each judge arrival before the judgement is written;
	// badJudgement makes it unparsable.
	onArrival    func()
	badJudgement bool
	// reasonOf, when set, gives the reason the judge writes for each cell;
	// it defaults to a fixed sentence.
	// reverseCells makes the judge write its rulings in the reverse of the request's order.
	reasonOf     func(cell JudgeCell) string
	reverseCells bool
	// requests, judgementPresent, and marksAtArrival record each arrival's request, file presence and session mark.
	requests         []JudgeRequest
	judgementPresent []bool
	marksAtArrival   []SessionMark
}

// newVerifyFixture returns a fixture at Drift-Verify under darn's rows.
// It uses the lines mode, the key=value pattern, and a judge that rules every cell matching.
func newVerifyFixture(t *testing.T) *verifyFixture {
	t.Helper()
	store := newCommitStore(t)
	f := &verifyFixture{
		t:               t,
		store:           store,
		paths:           NewPaths(store.root),
		head:            store.codeHead,
		row:             "Drift-Verify",
		config:          Config{Enabled: true, Diff: DiffLines, KeyPatterns: []string{keyValuePattern}},
		rangeChecked:    "read what the range covers",
		reviewBase:      "review-base",
		compare:         passingCompare,
		codeCheckout:    fabriclayout.CheckoutState{Root: t.TempDir(), Head: "code-1"},
		recordsCheckout: fabriclayout.CheckoutState{Root: t.TempDir(), Head: "records-1"},
	}

	actions := make([]func(), 12)
	for i := range actions {
		actions[i] = f.judgeArrives
	}
	f.seats = gateLoopSeats(t, actions)
	f.seats.ProbeFn = func(seatengine.Table) (seatengine.LiveTable, error) {
		if f.liveChair {
			return seatengine.LiveTable{Chair: fakeChair{}}, nil
		}
		return seatengine.LiveTable{}, nil
	}

	d := store.deps(f.paths)
	d.Rows = darnRows
	d.Head = func() (string, error) { return f.head, nil }
	d.Config = func() (Config, error) { return f.config, nil }
	d.Status = func() (shedengine.Status, error) { return shedengine.Status{CurrentProducer: f.row}, nil }
	d.Seats = f.seats
	d.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 700_000_000, time.UTC) }
	d.GateFindingsFile = filepath.Join(t.TempDir(), "gate-findings.md")
	d.CaptureCurrent = func(context.Context) (CurrentCapture, error) {
		f.captures++
		if f.captureFails {
			return CurrentCapture{Log: "/logs/current.log", Reason: "exit 3"}, nil
		}
		f.captureDir = t.TempDir()
		writeTree(t, f.captureDir, f.current)
		return CurrentCapture{Dir: f.captureDir, Log: "/logs/current.log", Passed: true}, nil
	}
	d.Compare = func(context.Context) (CompareResult, error) {
		f.compares++
		return f.compare, nil
	}
	d.JudgeTable = func(string) (seatengine.Table, error) {
		return seatengine.Table{Seats: []seatengine.Seat{{Outputs: []string{f.paths.Judgement}}}}, nil
	}
	d.JudgeSnapshotDir = filepath.Join(t.TempDir(), "snapshot")
	d.LoomRecordsDirs = []string{testRunDirRel, testFrictionRel, testFrictionPrefix}
	d.Checkouts = func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
		return f.codeCheckout, f.recordsCheckout, f.checkoutsErr
	}
	d.RecordsChangedSince = func(string) ([]string, error) { return f.recordsChanged, nil }
	d.RecordsCommitsSince = func(string) ([]RecordsCommit, error) { return nil, nil }
	d.RecordsFileAt = func(string, string) ([]byte, bool, error) { return nil, false, nil }
	// The fixture's records checkout heads are no commit of the store and hold no file.
	storeFileAt := d.FileAt
	d.FileAt = func(rev, relPath string) ([]byte, bool, error) {
		if strings.HasPrefix(rev, "records-") {
			return nil, false, nil
		}
		return storeFileAt(rev, relPath)
	}
	d.EndRoles = func(roles []string) error {
		f.endedRoles = append(f.endedRoles, slices.Clone(roles))
		return nil
	}
	d.BranchPoint = func() (string, error) { return "branch-point", nil }
	d.ReviewBase = func() (string, error) { return f.reviewBase, nil }
	d.ChangedFiles = func(base string) ([]fabriclayout.FileDiff, error) {
		f.changedFilesBases = append(f.changedFilesBases, base)
		return f.changedFiles, nil
	}
	d.CommitMessages = func(base string) ([]string, error) {
		f.commitMessagesBases = append(f.commitMessagesBases, base)
		return f.commitMessages, nil
	}
	d.RangeDiff = func(base string) (string, error) {
		f.rangeDiffBases = append(f.rangeDiffBases, base)
		var diff strings.Builder
		for _, file := range f.changedFiles {
			diff.WriteString(file.Path + "\n" + file.Diff)
		}
		diff.WriteString(f.addedDiff)
		return diff.String(), nil
	}
	f.deps = d
	return f
}

// moveHead moves the code HEAD of the fixture and of its records store.
func (f *verifyFixture) moveHead(head string) {
	f.head = head
	f.store.codeHead = head
}

// judgeArrives is the scripted judge's action at each arrival.
// It reads the request and writes a judgement that rules every cell by rulings and notes every open range.
func (f *verifyFixture) judgeArrives() {
	_, statErr := os.Stat(f.paths.Judgement)
	f.judgementPresent = append(f.judgementPresent, statErr == nil)
	request, found, err := readJudgeRequest(f.paths)
	if err != nil || !found {
		f.t.Fatalf("the judge arrived with no readable request: found %v, error %v", found, err)
	}
	f.requests = append(f.requests, request)
	f.marksAtArrival = append(f.marksAtArrival, f.records().Scope.JudgeSession)
	if f.onArrival != nil {
		f.onArrival()
	}
	if f.badJudgement {
		writeTree(f.t, filepath.Dir(f.paths.Judgement), map[string]string{judgementFileName: "spawn_id: not-this-spawn\n"})
		return
	}

	if request.Mode == DiffCommand {
		var text strings.Builder
		fmt.Fprintf(&text, "spawn_id: %s\ncases:\n", request.SpawnID)
		for _, name := range slices.Sorted(maps.Keys(f.caseRulings)) {
			fmt.Fprintf(&text, "  - case: %s\n    ruling: %s\n    reason: compared the old and the new value\n", name, f.caseRulings[name])
		}
		text.WriteString(f.filesYAML(request))
		writeTree(f.t, filepath.Dir(f.paths.Judgement), map[string]string{judgementFileName: text.String()})
		return
	}

	var text strings.Builder
	fmt.Fprintf(&text, "spawn_id: %s\ncells:\n", request.SpawnID)
	cells := slices.Clone(request.Cells)
	if f.reverseCells {
		slices.Reverse(cells)
	}
	for _, cell := range cells {
		ruling := RulingMatches
		if set, ok := f.rulings[cell.Case+" "+cell.Identity.Key]; ok {
			ruling = set
		}
		reason := "compared the old and the new value"
		if f.reasonOf != nil {
			reason = f.reasonOf(cell)
		}
		fmt.Fprintf(&text, "  - id: %s\n    ruling: %s\n    reason: %s\n", cell.ID, ruling, reason)
	}
	text.WriteString("open_ranges:\n")
	for _, open := range request.OpenRanges {
		fmt.Fprintf(&text, "  - case: %s\n    range: %q\n    checked: %s\n", open.Case, open.Range, f.rangeChecked)
	}
	text.WriteString(f.filesYAML(request))
	writeTree(f.t, filepath.Dir(f.paths.Judgement), map[string]string{judgementFileName: text.String()})
}

// filesYAML returns the files block of the scripted judgement.
// Each listed file is ruled by fileRulings, and none by default.
// It is empty when the request lists no file.
func (f *verifyFixture) filesYAML(request JudgeRequest) string {
	if len(request.Files) == 0 {
		return ""
	}
	var text strings.Builder
	text.WriteString("files:\n")
	for _, file := range request.Files {
		checks := f.fileRulings[file.Path]
		if len(checks) == 0 {
			fmt.Fprintf(&text, "  - id: %s\n    ruling: %s\n    reason: no assertion was widened\n", file.ID, RulingNone)
			if carriers := f.fileCarriedBy[file.Path]; len(carriers) > 0 {
				fmt.Fprintf(&text, "    carried_by: [%s]\n", strings.Join(carriers, ", "))
			}
			continue
		}
		fmt.Fprintf(&text, "  - id: %s\n    ruling: %s\n    reason: a limit was widened\n    checks:\n", file.ID, RulingLoosened)
		for _, check := range checks {
			fmt.Fprintf(&text, "      - test: %q\n        loosened: %q\n        ruling: %s\n        cause: %q\n        reason: %q\n", check.Test, check.Loosened, check.Ruling, check.Cause, check.Reason)
		}
	}
	return text.String()
}

// seed writes the baseline files and a passed capture record at the code HEAD.
// It then commits the scope record with the baseline's digest in one records commit.
func (f *verifyFixture) seed(scope ScopeRecord, baseline map[string]string) {
	f.t.Helper()
	writeTree(f.t, f.paths.BaselineDir, baseline)
	digest, err := BaselineDigest(f.paths.BaselineDir)
	if err != nil {
		f.t.Fatalf("BaselineDigest() = _, %v; want nil", err)
	}
	if err := WriteCapture(f.paths, CaptureRecord{State: CapturePassed, Head: f.head}); err != nil {
		f.t.Fatalf("WriteCapture() = %v; want nil", err)
	}
	change := func(s *ScopeRecord, _ *JudgedRecord) error { *s = scope; return nil }
	if err := WriteRecords(f.deps, change, fabriclayout.Trailer{Key: BaselineTrailerKey, Value: digest}); err != nil {
		f.t.Fatalf("WriteRecords() = %v; want nil", err)
	}
}

// seal writes expected.yaml and commits it as the seal.
func (f *verifyFixture) seal(expected string) {
	f.t.Helper()
	writeTree(f.t, filepath.Dir(f.paths.Expected), map[string]string{expectedFileName: expected})
	if err := SealExpectation(f.deps); err != nil {
		f.t.Fatalf("SealExpectation() = %v; want nil", err)
	}
}

// seedChanged seeds the baseline and seals expected unless it is empty.
// It also sets a current capture in which y changed from 2 to 3.
func (f *verifyFixture) seedChanged(expected string) {
	f.t.Helper()
	f.seed(countedScope(), verifyBaseline)
	if expected != "" {
		f.seal(expected)
	}
	f.current = verifyChanged
}

// seedCommand seeds the baseline under diff command, the sealed expectation of the case a.txt and a failing compare.
func (f *verifyFixture) seedCommand() {
	f.t.Helper()
	scope := countedScope()
	scope.Diff = DiffCommand
	f.seed(scope, verifyBaseline)
	f.seal(expectsCommandCase)
	f.compare = failingCompare
}

// seedMark opens the judge-session mark under spawnID, and takes the snapshot of the fake checkouts when snapshot is set.
func (f *verifyFixture) seedMark(spawnID string, snapshot bool) {
	f.t.Helper()
	err := WriteRecords(f.deps, func(scope *ScopeRecord, _ *JudgedRecord) error {
		scope.JudgeSession = SessionMark{Open: true, OpenedAt: "2026-01-01T00:00:00Z", SpawnID: spawnID}
		return nil
	})
	if err != nil {
		f.t.Fatalf("WriteRecords() = %v; want nil", err)
	}
	if snapshot {
		if _, err := TakeJudgeSnapshot(f.deps, ""); err != nil {
			f.t.Fatalf("TakeJudgeSnapshot() = _, %v; want nil", err)
		}
	}
}

// storeRuling stores tuple in judged.json through the records guard.
func (f *verifyFixture) storeRuling(tuple JudgedTuple) {
	f.t.Helper()
	err := WriteRecords(f.deps, func(_ *ScopeRecord, judged *JudgedRecord) error {
		judged.Tuples = append(judged.Tuples, tuple)
		return nil
	})
	if err != nil {
		f.t.Fatalf("WriteRecords() = %v; want nil", err)
	}
}

// call runs one DriftVerify pass with a judgement entry of three attempts.
func (f *verifyFixture) call() (shedengine.Outcome, shedengine.OutputPointer, error) {
	entry := shuttleengine.GateEntry{Name: "judgement", Attempts: 3, Gate: NewJudgementGate(f.deps)}
	return NewDriftVerify(f.row, Row{}, entry, f.deps).Call(context.Background())
}

// records reads the two records as the guard returns them.
func (f *verifyFixture) records() Records {
	f.t.Helper()
	records, err := ReadRecords(f.deps)
	if err != nil {
		f.t.Fatalf("ReadRecords() = _, %v; want nil", err)
	}
	return records
}

// scope reads the scope record.
func (f *verifyFixture) scope() ScopeRecord {
	f.t.Helper()
	return f.records().Scope
}

// untouched reports whether the seat runner was never asked to probe, run or resume the judge.
func (f *verifyFixture) untouched() bool {
	return f.seats.Calls+f.seats.ProbeCalls+f.seats.ResumeCalls == 0
}

// judgementGone reports whether judgement.yaml is absent.
func (f *verifyFixture) judgementGone() bool {
	_, err := os.Stat(f.paths.Judgement)
	return os.IsNotExist(err)
}

// commit returns the action of the judge committing on the code side.
func (f *verifyFixture) commit() func() { return func() { f.codeCheckout.Head = "code-2" } }

// judgeFixture holds the fake code and records checkouts and a scratch directory.
// It also holds the records history a test changes between the snapshot and the comparison.
type judgeFixture struct {
	code, records fabriclayout.CheckoutState
	// recordsChanged is what RecordsChangedSince answers.
	recordsChanged []string
	// recordsCommits is what RecordsCommitsSince answers.
	recordsCommits []RecordsCommit
	// sinceRevs records each revision RecordsChangedSince, RecordsCommitsSince and RecordsFileAt were asked about.
	sinceRevs []string
	// recordsAt maps a records path to its content at the snapshot's records head;
	// a path it lacks is absent there.
	recordsAt map[string]string
	// replaced is what ReplacedDecisionRecord answers, and empty answers found false.
	// replacedAt is the records head that replace was committed at, and the seam finds it only when asked since another head.
	// replacedSince records each records head ReplacedDecisionRecord was asked about.
	replaced      string
	replacedAt    string
	replacedSince []string
	// lockHeld says the decision lock is held;
	// unlockedReads counts the checkout reads made without it.
	lockHeld      bool
	unlockedReads int
	scratch       string
	deps          Deps
}

// newJudgeFixture returns a fixture over fresh checkouts, at the heads code-1 and records-1.
// The code checkout's scope record holds an open judge-session mark under spawn-1.
func newJudgeFixture(t *testing.T) *judgeFixture {
	t.Helper()
	f := &judgeFixture{
		code:    fabriclayout.CheckoutState{Root: t.TempDir(), Head: "code-1"},
		records: fabriclayout.CheckoutState{Root: t.TempDir(), Head: "records-1"},
		scratch: t.TempDir(),
	}
	writeTestFile(t, f.code.Root, "_lym/drift/scope.json", `{"judge_session":{"open":true,"spawn_id":"spawn-1"}}`)
	f.deps = Deps{
		Paths:            NewPaths(f.code.Root),
		WorktreeRoot:     f.code.Root,
		JudgeSnapshotDir: filepath.Join(t.TempDir(), "snapshot"),
		LoomRecordsDirs:  []string{testRunDirRel, testFrictionRel, testFrictionPrefix},
		DecisionRecord:   filepath.Join(f.code.Root, filepath.FromSlash(testRecordRel)),
		JudgeParent:      &JudgeParentSeat{Files: burlerengine.ParentReviewFilesOf(f.code.Root)},
		Checkouts: func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
			if f.deps.DecisionRecord != "" && !f.lockHeld {
				f.unlockedReads++
			}
			return f.code, f.records, nil
		},
		RecordsChangedSince: func(rev string) ([]string, error) {
			f.sinceRevs = append(f.sinceRevs, rev)
			return f.recordsChanged, nil
		},
		RecordsCommitsSince: func(rev string) ([]RecordsCommit, error) {
			f.sinceRevs = append(f.sinceRevs, rev)
			return f.recordsCommits, nil
		},
		RecordsFileAt: func(rev, relPath string) ([]byte, bool, error) {
			f.sinceRevs = append(f.sinceRevs, rev)
			content, found := f.recordsAt[relPath]
			return []byte(content), found, nil
		},
		LockDecisionRecord: func() (func() error, error) {
			f.lockHeld = true
			return func() error { f.lockHeld = false; return nil }, nil
		},
		ReplacedDecisionRecord: func(sinceHead string) ([]byte, bool, error) {
			f.replacedSince = append(f.replacedSince, sinceHead)
			return []byte(f.replaced), f.replaced != "" && sinceHead != f.replacedAt, nil
		},
		TrailerCommit: func(string, bool) (fabriclayout.TrailerCommit, bool, error) {
			return fabriclayout.TrailerCommit{}, false, nil
		},
		FileAt: func(string, string) ([]byte, bool, error) { return nil, false, nil },
	}
	return f
}

// recordTestAsk records an open ask under seed in the records checkout through the run's own ask writer.
func recordTestAsk(t *testing.T, f *judgeFixture, seed string) burlerengine.ParentAsk {
	t.Helper()
	ask, err := burlerengine.RecordParentAsk(burlerengine.ParentReviewFilesOf(f.records.Root), burlerengine.ParentAsk{
		Round: 1, Seed: seed, State: burlerengine.ParentAskOpen, AskedAt: testAskedAt, Deadline: testAskedAt.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("RecordParentAsk() = _, %v; want nil error", err)
	}
	return ask
}

// spawnFixture is a StartCapture request over temp directories with a recording fake child.
type spawnFixture struct {
	req    SpawnRequest
	spawns []childSpawn
	// ends counts the calls that ended the run's capture children.
	ends int
}

// newSpawnFixture returns a fixture whose fake child is the test process, so its process record stays alive.
// The onSpawn callback runs inside the seam and returns the child's exit channel.
func newSpawnFixture(t *testing.T, onSpawn func(f *spawnFixture, spec childSpawn) (<-chan struct{}, error)) *spawnFixture {
	t.Helper()
	f := &spawnFixture{}
	root := t.TempDir()
	f.req = SpawnRequest{
		Executable:       "lym",
		AnchorDir:        root,
		Paths:            NewPaths(root),
		RunProcDir:       t.TempDir(),
		Owner:            "slug",
		WaitDir:          filepath.Join(root, "gate-waits"),
		RecordWait:       5 * time.Second,
		Poll:             time.Millisecond,
		queueWaitBase:    time.Millisecond,
		breakawayRefused: func(err error) bool { return strings.Contains(err.Error(), "refused") },
		spawn: func(spec childSpawn) (spawnedChild, error) {
			f.spawns = append(f.spawns, spec)
			exited, err := onSpawn(f, spec)
			return spawnedChild{pid: os.Getpid(), exited: exited}, err
		},
		end: func(int) error {
			f.ends++
			return nil
		},
	}
	return f
}

// writeQueuedWait writes the wait record a child shows while it queues for a gate slot, and returns its path.
func writeQueuedWait(t *testing.T, waitDir string) string {
	t.Helper()
	path, err := gateslot.WriteWait(waitDir, gateslot.Wait{Site: "drift capture", PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		t.Errorf("WriteWait() = %v; want nil", err)
	}
	return path
}

// writeRunning writes the capture record a child writes after its precondition held.
func writeRunning(t *testing.T, p Paths, pid int) {
	t.Helper()
	if err := WriteCapture(p, CaptureRecord{State: CaptureRunning, Pid: pid}); err != nil {
		t.Errorf("WriteCapture() = %v; want nil", err)
	}
}

// sealDeps returns a store and its Deps with the status at row current and a recipe order that holds Drift-Expect.
func sealDeps(t *testing.T, current string) (*commitStore, Deps) {
	t.Helper()
	store := newCommitStore(t)
	store.codeHead = sealHead
	d := store.deps(NewPaths(store.root))
	d.Rows = []string{"Drift-Baseline", "Drift-Await", "Drift-Expect", "Darn-Write", "Drift-Verify"}
	d.Status = func() (shedengine.Status, error) { return shedengine.Status{CurrentProducer: current}, nil }
	return store, d
}

// seedBaseline writes the baseline directory's files.
func seedBaseline(t *testing.T, d Deps) {
	t.Helper()
	writeFileString(t, filepath.Join(d.Paths.BaselineDir, "a.txt"), "one\n")
	writeFileString(t, filepath.Join(d.Paths.BaselineDir, "sub", "b.txt"), "two\n")
}

// writeVerdictRecords commits scope and judged as the records of d, with trailers on the records commit.
func writeVerdictRecords(t *testing.T, d Deps, scope ScopeRecord, judged JudgedRecord, trailers ...fabriclayout.Trailer) {
	t.Helper()
	err := WriteRecords(d, func(s *ScopeRecord, j *JudgedRecord) error {
		*s, *j = scope, judged
		return nil
	}, trailers...)
	if err != nil {
		t.Fatalf("WriteRecords() error = %v; want nil", err)
	}
}

// expectationBaseline returns a baseline with a keyed case holding `Test #3` twice, an unkeyed case
// and a case with no lines.
func expectationBaseline() []CaseListing {
	return []CaseListing{
		{Case: "keyed.txt", Lines: []ListedLine{
			{Identity: Identity{Key: "Test #3", N: 1}},
			{Identity: Identity{Key: "Test #3", N: 2}},
			{Identity: Identity{Key: "other", N: 1}},
		}},
		{Case: "plain.txt", Lines: []ListedLine{{Identity: Identity{Line: 1}}, {Identity: Identity{Line: 2}}}},
		{Case: "gone.txt"},
	}
}

// writeTree writes each file of files, named by a slash path, under dir, creating it.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
	}
	for name, content := range files {
		writeTestFile(t, dir, name, content)
	}
}

// writeCaptureTree writes files under a fresh directory and returns it.
func writeCaptureTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeTree(t, dir, files)
	return dir
}

// writeTestFile writes content to rel under root, creating its directory.
func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	writeFileString(t, filepath.Join(root, filepath.FromSlash(rel)), content)
}

// writeTestFileAt writes content to rel under root, creating its directory, and sets the file's modification time to at.
// The fixture's clock stands before the real one.
// An edit the judge session makes is dated on that clock, so the guard finds it inside the session's window.
func writeTestFileAt(t *testing.T, root, rel, content string, at time.Time) {
	t.Helper()
	writeTestFile(t, root, rel, content)
	if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(rel)), at, at); err != nil {
		t.Fatal(err)
	}
}

// removeTestFile removes rel under root.
func removeTestFile(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

// readFileString returns a file's content as a string.
func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// writeFileString writes content to path, creating its directory.
func writeFileString(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// seedDriftConfig creates <baseDir>/_lym/config/drift.yaml with the given contents.
func seedDriftConfig(t *testing.T, baseDir, contents string) {
	t.Helper()
	configDir := filepath.Join(baseDir, "_lym", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", configDir, err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "drift.yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile drift.yaml = %v; want nil", err)
	}
}

// withKey returns the template with the line of key replaced by line.
func withKey(t *testing.T, key, line string) string {
	t.Helper()
	return withKeys(t, map[string]string{key: line})
}

// withKeys returns the template with the line of each key of lines replaced by its line.
func withKeys(t *testing.T, lines map[string]string) string {
	t.Helper()
	var out []string
	replaced := map[string]bool{}
	for _, templateLine := range strings.Split(ConfigTemplate(), "\n") {
		key, _, _ := strings.Cut(templateLine, ":")
		if line, ok := lines[key]; ok {
			out = append(out, line)
			replaced[key] = true
			continue
		}
		out = append(out, templateLine)
	}
	for key := range lines {
		if !replaced[key] {
			t.Fatalf("template holds no key %q", key)
		}
	}
	return strings.Join(out, "\n")
}

// seedLocalDrift seeds a board holding the template and an anchor whose local drift layer holds local.
// It returns the Dirs of both.
func seedLocalDrift(t *testing.T, local string) configengine.Dirs {
	t.Helper()
	board, anchor := t.TempDir(), t.TempDir()
	seedDriftConfig(t, board, ConfigTemplate())
	for _, dir := range []string{configengine.ConfigDir(anchor), configengine.ScratchDir(anchor)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}
	localPath := configengine.LocalFile(anchor, "drift")
	if err := os.WriteFile(localPath, []byte(local), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
	}
	return configengine.Dirs{Anchor: anchor, Board: board}
}

// templateConfig returns the Config the embedded template loads as, changed by mutate.
func templateConfig(mutate func(*Config)) Config {
	cfg := Config{Diff: DiffLines, KeyPatterns: defaultTestKeyPatterns, Volatile: Volatile{Files: []string{}, Keys: []string{}}, ExpectModel: "sonnet[medium]", JudgeModel: "opus[high]", JudgeAskParent: true, JudgeParentTimeoutMin: 30}
	mutate(&cfg)
	return cfg
}
