// receivers_helper_test.go holds the receivers, fakes and file writers the package's verb tests share:
// the decision, halt, card verb, raddle and driver receivers, and the writers of a run's status file and config files.
// It carries no build tag, so it compiles into every tag set.

package loomcli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"gopkg.in/yaml.v3"
)

// writeStatusFixture writes st at path under lockPath, creating their directories:
// a shedengine.Status as the state writer records it, and a string verbatim.
func writeStatusFixture[S shedengine.Status | string](t *testing.T, path, lockPath string, st S) {
	t.Helper()
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(lockPath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}
	var err error
	switch written := any(st).(type) {
	case string:
		err = os.WriteFile(path, []byte(written), 0o644)
	case shedengine.Status:
		err = state.WriteJSON(path, lockPath, written)
	}
	if err != nil {
		t.Fatalf("write status file: %v", err)
	}
}

// seedRunStatus seeds the status file at path as production does, for the run of slug under main.
// A non-nil edit then changes the seeded status.
func seedRunStatus(t *testing.T, path, lockPath, slug string, edit func(*shedengine.Status)) {
	t.Helper()
	if err := loomshed.Seed(path, lockPath, slug, "main"); err != nil {
		t.Fatalf("loomshed.Seed: %v", err)
	}
	if edit == nil {
		return
	}
	err := state.UpdateJSON[shedengine.Status](path, lockPath, func(cur shedengine.Status, _ bool) (shedengine.Status, error) {
		edit(&cur)
		return cur, nil
	})
	if err != nil {
		t.Fatalf("UpdateJSON() = %v; want nil", err)
	}
}

// writeConfigFile writes content to path, creating its directory.
func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// boardConfigFile returns the path of module's hub-wide config file in hub's board directory.
func boardConfigFile(hub, module string) string {
	return configengine.ConfigFile(fabriclayout.BoardDir(hub), module)
}

// darnConfig returns the darn.yaml template with verifyAttempts substituted into it.
// Each old, new pair of replacements is applied after the substitution.
func darnConfig(verifyAttempts string, replacements ...string) string {
	contents := strings.Replace(darnengine.ConfigTemplate(), "verify_attempts: 3", "verify_attempts: "+verifyAttempts, 1)
	return strings.NewReplacer(replacements...).Replace(contents)
}

// seedLoomConfig writes the loom.yaml, motif.yaml and arras.yaml of <anchorPath>/_lym/config/.
// Each file comes from its embedded template.
// The value at each dotted path of values is replaced by the YAML text its entry gives.
func seedLoomConfig(t *testing.T, anchorPath string, values map[string]string) {
	t.Helper()
	replaced := map[string]bool{}
	for _, file := range []struct{ module, template string }{
		{"loom", loomengine.ConfigTemplate()},
		{"motif", loomengine.MotifConfigTemplate()},
		{"arras", loomengine.TapestryConfigTemplate()},
	} {
		contents := file.template
		if len(values) > 0 {
			var document yaml.Node
			if err := yaml.Unmarshal([]byte(file.template), &document); err != nil {
				t.Fatalf("parse the %s template: %v", file.module, err)
			}
			for path, value := range values {
				node := document.Content[0]
				for _, step := range strings.Split(path, ".") {
					var next *yaml.Node
					for i := 0; i+1 < len(node.Content); i += 2 {
						if node.Content[i].Value == step {
							next = node.Content[i+1]
						}
					}
					if node = next; node == nil {
						break
					}
				}
				if node == nil {
					continue
				}
				var replacement yaml.Node
				if err := yaml.Unmarshal([]byte("key: "+value), &replacement); err != nil {
					t.Fatalf("parse the value %q of %q: %v", value, path, err)
				}
				*node = *replacement.Content[0].Content[1]
				replaced[path] = true
			}
			marshalled, err := yaml.Marshal(&document)
			if err != nil {
				t.Fatalf("marshal the %s template: %v", file.module, err)
			}
			contents = string(marshalled)
		}
		writeConfigFile(t, configengine.ConfigFile(anchorPath, file.module), contents)
	}
	for path := range values {
		if !replaced[path] {
			t.Fatalf("path %q not present in the loom, motif or arras template; the fixture would silently test nothing", path)
		}
	}
}

// stubDriverHandle is a minimal driverHandle with a fixed GUID and run directory.
type stubDriverHandle struct {
	guid   string
	runDir string
}

func (h stubDriverHandle) StrandGUID() string { return h.guid }
func (h stubDriverHandle) RunDir() string     { return h.runDir }

// fakeDriverStarter records the spec it was started with and returns a canned handle or error.
type fakeDriverStarter struct {
	gotSpec  shuttleengine.Spec
	called   bool
	handle   driverHandle
	startErr error
}

// EngineName names the choice's own engine, and claude for a choice naming none.
func (f *fakeDriverStarter) EngineName(choice shuttleengine.ModelChoice) string {
	if choice.Engine == "" {
		return "claude"
	}
	return choice.Engine
}

func (f *fakeDriverStarter) StartDriver(spec shuttleengine.Spec) (driverHandle, error) {
	f.called = true
	f.gotSpec = spec
	if f.startErr != nil {
		return nil, f.startErr
	}
	return f.handle, nil
}

// orderingStarter wraps a fakeDriverStarter and additionally appends to a shared order slice.
// A test can then assert relative ordering against a second seam's own recorded calls.
type orderingStarter struct {
	starter *fakeDriverStarter
	order   *[]string
}

func (o orderingStarter) EngineName(choice shuttleengine.ModelChoice) string {
	return o.starter.EngineName(choice)
}

// StartDriver appends "start" to the order slice and returns what the wrapped starter answers.
func (o orderingStarter) StartDriver(spec shuttleengine.Spec) (driverHandle, error) {
	*o.order = append(*o.order, "start")
	return o.starter.StartDriver(spec)
}

// fakeDriverSender records SendDriver calls and answers from errs in order;
// once errs is exhausted it answers nil, unless repeatErr is set, which it then answers forever.
// A non-nil events takes a "wake" per send.
type fakeDriverSender struct {
	texts     []string
	errs      []error
	repeatErr error
	events    *[]string
}

func (f *fakeDriverSender) SendDriver(guid, text string) error {
	if f.events != nil {
		*f.events = append(*f.events, "wake")
	}
	f.texts = append(f.texts, text)
	n := len(f.texts) - 1
	if n < len(f.errs) {
		return f.errs[n]
	}
	return f.repeatErr
}

// fakeDriverPaneProbe is a configurable driverPaneProbe that records its removals.
// A nil strandsFn answers no strand.
type fakeDriverPaneProbe struct {
	strandsFn    func() ([]reedengine.StrandStatus, error)
	removeErr    error
	removeCalled bool
	removeGUID   string
	order        *[]string
}

func (f *fakeDriverPaneProbe) Strands() ([]reedengine.StrandStatus, error) {
	if f.strandsFn == nil {
		return nil, nil
	}
	return f.strandsFn()
}

// RemoveDriverStrand records guid, appends "remove" to a non-nil order slice and returns removeErr.
func (f *fakeDriverPaneProbe) RemoveDriverStrand(guid string) error {
	f.removeCalled = true
	f.removeGUID = guid
	if f.order != nil {
		*f.order = append(*f.order, "remove")
	}
	return f.removeErr
}

// noStrands returns an empty, error-free slice, the common "nothing tracked yet" answer.
func noStrands() ([]reedengine.StrandStatus, error) { return nil, nil }

// fakeDriverDirectory answers DriverRow with a canned row.
type fakeDriverDirectory struct {
	row   reedengine.DirectoryRow
	found bool
}

func (f fakeDriverDirectory) DriverRow() (reedengine.DirectoryRow, bool, error) {
	return f.row, f.found, nil
}

// newDriverReceiver returns a receiver for the driver start, arm and resume paths of the pair worktree's self run,
// and the bootstrap lock path to spawn and wait for its driver with.
// Its hub is a temp directory holding the seeded stencils, its merge probe is clean and its resume wait returns at once.
// c.reed stays nil, so a call into reed panics.
func newDriverReceiver(t *testing.T, starter driverStarter, probe driverPaneProbe) (*loomCLI, string) {
	t.Helper()
	dir := t.TempDir()
	// Not shedrun.ScratchDir(loc, "self"): the mkdir-failure case occupies that exact path with a blocker file.
	runLockDir := filepath.Join(dir, "pair", ".lym", "run-lock-dir")
	if err := os.MkdirAll(runLockDir, 0o755); err != nil {
		t.Fatalf("mkdir run lock dir: %v", err)
	}
	stencilsDir := filepath.Join(dir, "stencils")
	seedStencilCopies(t, stencilsDir)
	stencilkit.SeedEngineBlockCopies(t, stencilsDir, "fake")
	c := &loomCLI{
		location:         &lymcwd.Location{HubPath: dir, WorktreeName: "pair", AnchorRel: "."},
		runDeps:          weaverengine.RunDeps{Geom: weaverengine.Geometry{StencilsDir: stencilsDir}},
		runID:            "self",
		parentName:       "hub:orch",
		cfg:              loomengine.Config{},
		registry:         modelspec.Registry{},
		driverStarter:    starter,
		driverPaneProbe:  probe,
		driverResumeWait: func() {},
		midMerge: func(*lymcwd.Location) (fabriclayout.MidMergeState, error) {
			return fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone}, nil
		},
		shedPaths: shedbuild.ShedPaths{
			LockPath:       filepath.Join(runLockDir, "run.lock"),
			StatusPath:     filepath.Join(runLockDir, "status.json"),
			StatusLockPath: filepath.Join(runLockDir, "status.json.lock"),
		},
	}
	return c, filepath.Join(dir, "bootstrap.lock")
}

// putParkMarker writes the park marker of the receiver's run and returns its path.
func putParkMarker(t *testing.T, c *loomCLI) string {
	t.Helper()
	marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
	writeConfigFile(t, marker, "")
	return marker
}

// newCardVerbReceiver returns a receiver for the card and parts verbs over anchor and the code tree at worktreeRoot.
func newCardVerbReceiver(t *testing.T, anchor, worktreeRoot string) *loomCLI {
	t.Helper()
	c := &loomCLI{location: hubLocationAt(t, anchor, ""), env: shedrecipe.Env{
		PlanIndex:    planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
		AnchorPath:   anchor,
		WorktreeRoot: worktreeRoot,
	}}
	c.env.RunState.AnchorRoot = anchor
	return c
}

// haltFixture holds a loomCLI with Tier 2 on and seeded stencils.
type haltFixture struct {
	c           *loomCLI
	frictionDir string
	// commitStatus is the shed's CommitStatus seam;
	// nil leaves it unset.
	commitStatus func(producer, state string) error
}

// newHaltFixture returns a haltFixture over a temp directory, with an empty friction directory and no status file.
func newHaltFixture(t *testing.T) *haltFixture {
	t.Helper()

	root := t.TempDir()
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	frictionDir := filepath.Join(root, "friction")
	if err := os.MkdirAll(frictionDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", frictionDir, err)
	}

	loc := locationkit.Location(root, "pair", ".")
	voucherDir := filepath.Dir(loomengine.LoomHandoffVoucherLock(loc))
	if err := os.MkdirAll(voucherDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", voucherDir, err)
	}

	c := &loomCLI{
		location:    loc,
		frictionDir: frictionDir,
		runDeps:     weaverengine.RunDeps{Geom: weaverengine.Geometry{StencilsDir: stencilsDir}},
		shedPaths: shedbuild.ShedPaths{
			LockPath:       filepath.Join(root, "run.lock"),
			StatusPath:     filepath.Join(root, "status.json"),
			StatusLockPath: filepath.Join(root, "status.json.lock"),
		},
	}
	return &haltFixture{c: c, frictionDir: frictionDir}
}

// seedStatus seeds the status file and sets its producer, state and error.
func (f *haltFixture) seedStatus(t *testing.T, producer string, st shedengine.State, errText string) {
	t.Helper()
	seedRunStatus(t, f.c.shedPaths.StatusPath, f.c.shedPaths.StatusLockPath, "pair", func(cur *shedengine.Status) {
		cur.CurrentProducer, cur.State, cur.Error = producer, st, errText
	})
}

// notes returns the markdown files in the friction directory.
func (f *haltFixture) notes(t *testing.T) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(f.frictionDir, "*.md"))
	if err != nil {
		t.Fatalf("Glob() = %v; want nil", err)
	}
	return matches
}

// requireNoNotes fails the test when the friction directory holds a markdown file.
func (f *haltFixture) requireNoNotes(t *testing.T) {
	t.Helper()

	if got := f.notes(t); len(got) != 0 {
		t.Errorf("friction directory holds %v; want no notes", got)
	}
}

// holdDriverLock takes the run's driver lock and holds it until the test ends.
func (f *haltFixture) holdDriverLock(t *testing.T) {
	t.Helper()

	lockPath := shedrun.DriverLock(f.c.location, f.c.runID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(lockPath), err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%q) acquired %t, error %v; want the lock taken", lockPath, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

const (
	// raddleTestRow is the name the injected row seam answers for the recipe's RaddleWrite row.
	raddleTestRow = "Raddle-Write"
	// raddleTestRecord is a decision record with one decision and one criterion, matching the one-part tapestry proposal.
	raddleTestRecord = "## Decisions\n\n### D1 — First\n\nThe first decision.\n\n## Acceptance criteria\n\n- D1: first holds.\n"
)

// raddleTestProposal returns the bytes of a tapestry proposal that passes every check.
// The checks run against raddleTestRecord and raddleTestBoard.
// checked lists the board entries the proposal weighed, each with the revised stamp it read.
// costLine changes the file without changing its validity.
func raddleTestProposal(t *testing.T, costLine string, checked ...raddleparser.BoardCheck) []byte {
	t.Helper()
	data, err := json.Marshal(raddleparser.Proposal{
		Sketch:       "the-sketch",
		Shape:        raddleparser.ShapeTapestry,
		BoardChecked: checked,
		Parts: []raddleparser.Part{{
			Slug: "part-a", Title: "Part A", Type: "enhancement", Labels: []string{"mod-a"}, Recipe: raddleparser.RecipeArras, Profile: "light",
			Decisions: []string{"D1"}, Packages: []raddleparser.Package{{Path: "internal/a", Size: 10}},
			Criteria: []string{"D1: first holds."}, CostLine: "10 changed lines; not four darns: one record shape",
		}},
		Cost: raddleparser.Cost{Line: "1 run: " + costLine, NextBest: raddleparser.NextBest{Split: "two parts", Line: "two tapestry parts"}},
	})
	if err != nil {
		t.Fatalf("marshal the proposal: %v", err)
	}
	return data
}

// raddleTestBoard returns the board context that raddleTestProposal passes under.
// The Sketch is the run's own entry, and "other" is one open entry.
func raddleTestBoard() raddleparser.BoardContext {
	return raddleparser.BoardContext{
		Sketch: "the-sketch",
		Entry:  "the-sketch",
		Entries: []raddleparser.BoardEntry{
			{Slug: "the-sketch", Kind: raddleparser.KindTask, Labels: []string{"sketch"}, Open: true},
			{Slug: "other", Kind: raddleparser.KindTask, Labels: []string{"bug"}, Open: true, Revised: "2026-11-01T10:00:00Z"},
		},
		TypeLabels:      []string{"bug", "enhancement", "sketch"},
		LabelVocabulary: []string{"mod-a"},
		Profiles:        map[string][]string{raddleparser.RecipeArras: {"light"}},
		SketchProfile:   "light",
		BoundaryProfile: "solid",
	}
}

// raddleVerbFixture is a raddle run's files in a temp directory with recording seams.
type raddleVerbFixture struct {
	deps      raddleVerbDeps
	hasRow    bool
	current   string
	board     raddleparser.BoardContext
	notices   []string
	notifyErr error
}

// newRaddleVerbFixture writes proposal and the decision record into a temp directory.
// It returns the fixture whose run stands at the Raddle-Write row.
func newRaddleVerbFixture(t *testing.T, proposal []byte) *raddleVerbFixture {
	t.Helper()
	dir := t.TempDir()
	f := &raddleVerbFixture{hasRow: true, current: raddleTestRow, board: raddleTestBoard()}
	f.deps = raddleVerbDeps{
		row:        func() (string, bool, error) { return raddleTestRow, f.hasRow, nil },
		currentRow: func() (string, error) { return f.current, nil },
		check: loomshed.RaddleCheck{
			ProposalPath: filepath.Join(dir, "proposal.yaml"),
			RecordPath:   filepath.Join(dir, "decision.md"),
			Board:        func(bool) (raddleparser.BoardContext, error) { return f.board, nil },
		},
		statePath:     filepath.Join(dir, "state.json"),
		stateLockPath: filepath.Join(dir, "state.json.lock"),
		coldPath:      filepath.Join(dir, "cold-proposal.yaml"),
		approvalPath:  filepath.Join(dir, "approval.json"),
		sketch:        "the-sketch",
		notify: func(line string) error {
			if f.notifyErr != nil {
				return f.notifyErr
			}
			f.notices = append(f.notices, line)
			return nil
		},
	}
	f.writeProposal(t, proposal)
	if err := os.WriteFile(f.deps.check.RecordPath, []byte(raddleTestRecord), 0o644); err != nil {
		t.Fatalf("write the record: %v", err)
	}
	return f
}

// writeProposal writes proposal as the run's proposal file.
func (f *raddleVerbFixture) writeProposal(t *testing.T, proposal []byte) {
	t.Helper()
	if err := os.WriteFile(f.deps.check.ProposalPath, proposal, 0o644); err != nil {
		t.Fatalf("write the proposal: %v", err)
	}
}

// updateState applies mutate to the run's state record.
func (f *raddleVerbFixture) updateState(t *testing.T, mutate func(*loomshed.RaddleState)) {
	t.Helper()
	if _, err := loomshed.UpdateRaddleState(f.deps.statePath, f.deps.stateLockPath, mutate); err != nil {
		t.Fatalf("UpdateRaddleState() = %v; want nil", err)
	}
}

// readState returns the run's state record.
func (f *raddleVerbFixture) readState(t *testing.T) loomshed.RaddleState {
	t.Helper()
	got, err := loomshed.ReadRaddleState(f.deps.statePath, f.deps.stateLockPath)
	if err != nil {
		t.Fatalf("ReadRaddleState() = %v; want nil", err)
	}
	return got
}

// run calls verb over the fixture's deps and returns its exit code and output.
func (f *raddleVerbFixture) run(verb func(io.Writer, raddleVerbDeps) int) (int, string) {
	var out bytes.Buffer
	code := verb(&out, f.deps)
	return code, out.String()
}

// decisionFake is a decisionDeps over a temp record.
// Its append writes the entry at the end of the file, and the test sets its outcomes.
type decisionFake struct {
	path      string
	status    shedengine.Status
	found     bool
	statusErr error
	findings  []discussionparser.Finding
	appendErr error
	commitErr error
	// programNameErr is what the LOOM program name resolver returns.
	programNameErr error
	// strandName is the caller's exported strand name, empty for an unnamed shell.
	strandName string
	parent     hubgeom.Parent
	// parentErr is returned by both the parent and the orch chain resolvers.
	parentErr error
	// chainErr, when set, fails the orch chain resolver alone.
	chainErr error
	// orchChain, when set, is the run's beam chain.
	// Otherwise the chain holds the parent alone, or nothing for a nameless one.
	orchChain []hubgeom.Parent
	// arbiterName is the one strand name the run's arbiter check accepts.
	arbiterName string
	// samplerName is the one strand name the sampler session check accepts; samplerErr is returned instead of its answer.
	samplerName string
	samplerErr  error
	appends     int
	commits     int
	// lastBatch is every entry of the last append, and lastAdded its last entry.
	lastBatch []discussionparser.AddedDecision
	lastAdded discussionparser.AddedDecision
	clock     time.Time

	// noPlan makes the has-a-Plan-Write-row seam answer false; recordRow makes the record-written seam answer true.
	noPlan    bool
	recordRow bool
	// recordRowName is the row the record-written seam names, Record-Write when empty.
	recordRowName string
	// recipeErr is the error both recipe seams return.
	recipeErr error
	// readRecordErr, when set, is what the record's working-copy read returns in place of the file.
	readRecordErr error
	// workingOverride, when set, is what the record's working-copy read returns in place of the file's bytes.
	workingOverride []byte
	// committedCopy and committedFound are the record as committed at HEAD before the commit.
	committedCopy  []byte
	committedFound bool
	// committedAfterErr is the committed read's error once a commit or a replace commit has run.
	committedAfterErr error
	// historyVersions and historyErr are the record's committed versions.
	historyVersions [][]byte
	historyErr      error
	// darnCalls counts every call of a seam that reads the recipe or the Record-Write record.
	darnCalls int
	// dropEntryOnCommit makes the commit leave the committed copy without the appended entry.
	dropEntryOnCommit bool
	// commitLeaves, when set, are the bytes the commit leaves as the committed copy.
	commitLeaves []byte
	// liveStrands and liveErr are the answer of the live-run listing.
	liveStrands []string
	liveErr     error
	// notifyErrs maps a receiver to the error its post returns.
	notifyErrs map[string]error
	// posts records every post the verb made, receiver and line.
	posts []decisionPost
	// notifyFailAt, when positive, makes the notify call with that 1-based number fail, and notifyCalls counts every call.
	notifyFailAt int
	notifyCalls  int
	// deliveries records every delivery the verb recorded for a Weaver strand, and deliveryErr is what each returns.
	deliveries  []decisionDelivery
	deliveryErr error

	// amendmentPath is the plan amendment record the fake's seams write, in a temp dir.
	amendmentPath string
	// planApproved and planErr are the answer of the approved-plan seam.
	planApproved bool
	planErr      error
	// amendErr makes the amendment append fail before it writes.
	amendErr error
	// amendErrTitle, when set, makes the amendment append fail before it writes for that title alone.
	amendErrTitle string
	// appendClobbers makes a failing record append leave the decision record overwritten, as a dying append would.
	appendClobbers bool
	// amendWrote is the amendment record's bytes the last append wrote.
	amendWrote []byte
	// amendCommittedCopy, amendCommittedFound and amendCommittedErr are the amendment record as committed at HEAD.
	amendCommittedCopy  []byte
	amendCommittedFound bool
	amendCommittedErr   error
	// statusCommitLanded makes HEAD hold the bytes the call wrote, as a status commit that landed them would.
	statusCommitLanded bool
	// amendCommitErr is what the amendment-only commit returns, and amendCommits counts its calls.
	amendCommitErr error
	amendCommits   int

	// pastRows reports, per row, whether the run is past its Discussion approval; askedRows lists the rows asked about.
	pastRows  map[string]bool
	askedRows []string
	// storeErr is what the board copy returns, and stored records every record it was given.
	storeErr error
	stored   [][]byte
	// hasApprovalRow is whether the fake's recipe has a Discussion approval row.
	hasApprovalRow bool
	// raddleFileRow names the recipe's RaddleFile row, empty for a recipe with none.
	raddleFileRow string
	// raddleFiled holds the slugs the run's filing put on the board.
	raddleFiled []string
	// raddleFiledErr makes the raddle filing read fail.
	raddleFiledErr error
	// boardFilingParts and boardFilingHeld are the proposal's part slugs and whether the board holds them as filed.
	boardFilingParts []string
	boardFilingHeld  bool

	// lockCalls counts the decision lock's successful takes and lockReleases its releases; lockErr makes a take fail.
	lockCalls, lockReleases int
	lockErr                 error
	// lockOverride, when set, replaces the fake's lock seam.
	lockOverride func() (func() error, error)
	// implementerRows reports, per row, whether the run stands in its Weave span; implementerErr makes the read fail.
	implementerRows map[string]bool
	implementerErr  error
	// closedRows reports, per row, whether the run's scope is closed there; closedErr makes the read fail.
	closedRows map[string]bool
	closedErr  error
	// labels are the labels of the run's board entry, and labelsErr makes their read fail.
	labels    []string
	labelsErr error
	// boardStored is whether the run's board entry carries a stored record; boardStoredErr makes the read fail.
	boardStored    bool
	boardStoredErr error
	// replaceUnstaged makes the replace commit stage nothing, as when HEAD already holds the bytes.
	replaceUnstaged bool
	// replaceCommitErr makes the replace commit fail.
	// HEAD then holds the written bytes when replaceErrLands is set.
	// It holds the call's trailer too when replaceErrTrailer is set.
	replaceCommitErr  error
	replaceErrLands   bool
	replaceErrTrailer bool
	// replaceCommits counts the replace commits.
	// commitEntered, when set, is closed as a replace commit starts, which then waits on commitGate.
	replaceCommits int
	commitEntered  chan struct{}
	commitGate     chan struct{}
	// onReplaceCommit, when set, runs as a replace commit returns.
	onReplaceCommit func()
	// emptyErr makes the empty trailer commit fail, and emptyCommits counts its calls.
	emptyErr     error
	emptyCommits int
	// headTrailer is the replace trailer value the commit at HEAD carries, empty when it carries none.
	headTrailer string
	// headCarriesErr makes the read of HEAD's replace trailer fail.
	headCarriesErr error
	// restoreErr makes every record write after the first fail, and recordWrites counts the writes.
	restoreErr   error
	recordWrites int
	// writeFirstErr makes only the first record write fail; writeAllErr makes every record write fail.
	writeFirstErr, writeAllErr error
	// judgeOpen makes the drift judge session read as open, and judgeOpenErr makes the read fail.
	judgeOpen    bool
	judgeOpenErr error
	// createTargets are the Create targets of the run's plan, and noPlanFile makes the run have no plan.
	createTargets []runplan.CreateTarget
	noPlanFile    bool
	// createTargetsErr makes the read of the Create targets fail.
	createTargetsErr error
}

// decisionPost is one notice the verb posted.
type decisionPost struct {
	receiver, line string
}

// decisionDelivery is one delivery the verb recorded for a Weaver strand.
type decisionDelivery struct {
	strand   string
	headings []string
}

// decisionShape is a run state a decision fake starts in, beside the plain run of a record and no recipe row.
type decisionShape int

const (
	// recordWrittenRun is a run whose Record-Write row wrote the record.
	// The record is committed and unchanged since, and its history holds only that version.
	recordWrittenRun decisionShape = iota + 1
	// replaceRun is a run past its Discussion approval whose record, working and committed, is replaceBaseRecord.
	// One live agent of the run takes notices.
	replaceRun
)

// newDecisionFake returns a decision fake over a temp record, in each of the given shapes.
func newDecisionFake(t *testing.T, shapes ...decisionShape) *decisionFake {
	t.Helper()
	path := filepath.Join(t.TempDir(), "decision-record.md")
	if err := os.WriteFile(path, []byte(decisionPriorRecord), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &decisionFake{
		path:          path,
		clock:         time.Date(2026, 3, 3, 23, 30, 0, 0, time.FixedZone("late", -5*3600)),
		amendmentPath: filepath.Join(t.TempDir(), "amendment.yaml"),
	}
	for _, shape := range shapes {
		switch shape {
		case recordWrittenRun:
			f.recordRow = true
			f.committedCopy = []byte(decisionPriorRecord)
			f.committedFound = true
			f.historyVersions = [][]byte{[]byte(decisionPriorRecord)}
		case replaceRun:
			if err := os.WriteFile(f.path, []byte(replaceBaseRecord), 0o644); err != nil {
				t.Fatal(err)
			}
			f.committedCopy, f.committedFound = []byte(replaceBaseRecord), true
			f.hasApprovalRow = true
			f.liveStrands = []string{replaceStrand}
			f.atPastRow("Drift-Baseline")
		}
	}
	return f
}

// deps returns the verb's dependencies, which answer from the fake's fields and record their calls on it.
func (f *decisionFake) deps() decisionDeps {
	return decisionDeps{
		strandName:  f.strandName,
		programName: func() (string, error) { return "hub:LOOM", f.programNameErr },
		parent:      func() (hubgeom.Parent, error) { return f.parent, f.parentErr },
		orchChain: func() ([]hubgeom.Parent, error) {
			if f.chainErr != nil {
				return nil, f.chainErr
			}
			if f.orchChain != nil || f.parent.Name == "" {
				return f.orchChain, f.parentErr
			}
			return []hubgeom.Parent{f.parent}, f.parentErr
		},
		arbiterStrand:  func(name string) bool { return name == f.arbiterName },
		samplerStrand:  func(name string) (bool, error) { return f.samplerName != "" && name == f.samplerName, f.samplerErr },
		readStatus:     func() (shedengine.Status, bool, error) { return f.status, f.found, f.statusErr },
		recordPath:     f.path,
		recordUnderLym: "discussion/decision-record.md",
		append: func(ds []discussionparser.AddedDecision) ([]discussionparser.Finding, error) {
			f.appends++
			f.lastBatch = ds
			f.lastAdded = ds[len(ds)-1]
			if f.appendErr != nil {
				if f.appendClobbers {
					if err := os.WriteFile(f.path, []byte("clobbered"), 0o644); err != nil {
						return nil, err
					}
				}
				return nil, f.appendErr
			}
			if f.findings != nil {
				return f.findings, nil
			}
			record, err := os.ReadFile(f.path)
			if err != nil {
				return nil, err
			}
			for _, d := range ds {
				record = fmt.Appendf(record, "\n### %s\n\nDecision: %s\n", addedDecisionHeading(d), d.Decision)
			}
			return nil, os.WriteFile(f.path, record, 0o644)
		},
		commit: func() error {
			f.commits++
			if f.commitErr != nil {
				return f.commitErr
			}
			switch {
			case f.commitLeaves != nil:
				f.committedCopy = f.commitLeaves
			case f.dropEntryOnCommit:
			default:
				data, err := os.ReadFile(f.path)
				if err != nil {
					return err
				}
				f.committedCopy = data
			}
			f.committedFound = true
			return nil
		},
		now: func() time.Time { return f.clock },
		hasPlan: func() (bool, error) {
			f.darnCalls++
			return !f.noPlan, f.recipeErr
		},
		recordRow: func() (string, bool, error) {
			f.darnCalls++
			return cmp.Or(f.recordRowName, loomshed.NameRecordWrite), f.recordRow, f.recipeErr
		},
		readRecord: func() ([]byte, error) {
			f.darnCalls++
			if f.readRecordErr != nil {
				return nil, f.readRecordErr
			}
			if f.workingOverride != nil {
				return f.workingOverride, nil
			}
			return os.ReadFile(f.path)
		},
		committed: func() ([]byte, bool, error) {
			f.darnCalls++
			if (f.commits > 0 || f.replaceCommits > 0) && f.committedAfterErr != nil {
				return nil, false, f.committedAfterErr
			}
			return f.committedCopy, f.committedFound, nil
		},
		history: func() ([][]byte, error) {
			f.darnCalls++
			return f.historyVersions, f.historyErr
		},
		liveStrands: func() ([]string, error) { return f.liveStrands, f.liveErr },
		notify: func(receiver, line string) error {
			f.notifyCalls++
			if f.notifyFailAt == f.notifyCalls {
				return fmt.Errorf("creel down on post %d", f.notifyCalls)
			}
			if err := f.notifyErrs[receiver]; err != nil {
				return err
			}
			f.posts = append(f.posts, decisionPost{receiver: receiver, line: line})
			return nil
		},
		recordDelivery: func(strandName string, headings []string) error {
			f.deliveries = append(f.deliveries, decisionDelivery{strand: strandName, headings: headings})
			return f.deliveryErr
		},
		amendmentPath: f.amendmentPath,
		approvedPlan:  func() (bool, error) { return f.planApproved, f.planErr },
		createTargets: func() ([]runplan.CreateTarget, bool, error) {
			return f.createTargets, !f.noPlanFile, f.createTargetsErr
		},
		appendAmendment: func(title string, at time.Time) error {
			if f.amendErr != nil {
				return f.amendErr
			}
			if f.amendErrTitle != "" && title == f.amendErrTitle {
				return errors.New("disk boom")
			}
			if err := loomshed.AppendAmendment(f.amendmentPath, title, at); err != nil {
				return err
			}
			var err error
			f.amendWrote, err = os.ReadFile(f.amendmentPath)
			return err
		},
		committedAmendment: func() ([]byte, bool, error) {
			if f.statusCommitLanded {
				return f.amendWrote, true, nil
			}
			return f.amendCommittedCopy, f.amendCommittedFound, f.amendCommittedErr
		},
		commitAmendment: func() error {
			f.amendCommits++
			return f.amendCommitErr
		},
		pastApproval: func(currentRow string) bool {
			f.askedRows = append(f.askedRows, currentRow)
			return f.pastRows[currentRow]
		},
		storeRecord: func(record []byte) error {
			if f.storeErr != nil {
				return f.storeErr
			}
			f.stored = append(f.stored, record)
			return nil
		},
		approvalRow: func() bool { return f.hasApprovalRow },
		raddleFileRow: func() (string, bool, error) {
			return f.raddleFileRow, f.raddleFileRow != "", nil
		},
		raddleFiled: func() ([]string, bool, error) { return f.raddleFiled, f.raddleFiled != nil, f.raddleFiledErr },
		raddleBoardFiling: func() ([]string, bool, error) {
			return f.boardFilingParts, f.boardFilingHeld, nil
		},
		judgeSessionOpen: func() (bool, error) { return f.judgeOpen, f.judgeOpenErr },
		recordRel:        "_lym/discussion/decision-record.md",
		lockRecord: func() (func() error, error) {
			if f.lockOverride != nil {
				return f.lockOverride()
			}
			if f.lockErr != nil {
				return nil, f.lockErr
			}
			f.lockCalls++
			return func() error { f.lockReleases++; return nil }, nil
		},
		writeRecord: func(data []byte) error {
			f.recordWrites++
			if f.writeAllErr != nil || (f.writeFirstErr != nil && f.recordWrites == 1) {
				return cmp.Or(f.writeAllErr, f.writeFirstErr)
			}
			if f.restoreErr != nil && f.recordWrites > 1 {
				return f.restoreErr
			}
			return os.WriteFile(f.path, data, 0o644)
		},
		commitReplace: func(_ string, trailers []fabriclayout.Trailer) (bool, error) {
			f.replaceCommits++
			if f.commitEntered != nil {
				close(f.commitEntered)
				<-f.commitGate
			}
			if f.onReplaceCommit != nil {
				defer f.onReplaceCommit()
			}
			data, err := os.ReadFile(f.path)
			if err != nil {
				return false, err
			}
			if f.replaceCommitErr != nil {
				if f.replaceErrLands {
					f.committedCopy, f.committedFound = data, true
				}
				if f.replaceErrTrailer {
					f.headTrailer = trailers[0].Value
				}
				return false, f.replaceCommitErr
			}
			if f.replaceUnstaged {
				return false, nil
			}
			f.committedCopy, f.committedFound, f.headTrailer = data, true, trailers[0].Value
			return true, nil
		},
		commitEmpty: func(_ string, trailers []fabriclayout.Trailer) error {
			f.emptyCommits++
			if f.emptyErr != nil {
				return f.emptyErr
			}
			f.headTrailer = trailers[0].Value
			return nil
		},
		headCarries: func(value string) (bool, error) {
			if f.headCarriesErr != nil {
				return false, f.headCarriesErr
			}
			return f.headTrailer == value, nil
		},
		implementerSpan:   func(row string) (bool, error) { return f.implementerRows[row], f.implementerErr },
		scopeClosed:       func(row string) (bool, error) { return f.closedRows[row], f.closedErr },
		entryLabels:       func() ([]string, error) { return f.labels, f.labelsErr },
		boardRecordStored: func() (bool, error) { return f.boardStored, f.boardStoredErr },
	}
}

// atRaddleFile puts the fake's run at its RaddleFile row and returns the fake.
func (f *decisionFake) atRaddleFile() *decisionFake {
	f.raddleFileRow = loomshed.NameRaddleFile
	f.status.CurrentProducer, f.found = loomshed.NameRaddleFile, true
	return f
}

// atPastRow puts the fake's run at row, which the fake judges past the Discussion approval, and returns the fake.
func (f *decisionFake) atPastRow(row string) *decisionFake {
	f.status.CurrentProducer, f.found = row, true
	f.pastRows = map[string]bool{row: true}
	return f
}
