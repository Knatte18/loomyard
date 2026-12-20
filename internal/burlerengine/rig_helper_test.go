// rig_helper_test.go holds the standing fakes and fixtures of the package's in-package tests.
// Its fakeShuttle is a seatengine.Shuttle double whose handles block until released or stopped.
// It also holds the review texts, the profile and lens-config builders, the stencil seeders and the text assertions.
// Every Geometry built here points WorktreeRoot at a test temp dir, so materialization stays out of the source tree.

package burlerengine

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
)

// newTestStencilsDir seeds a hermetic stencils directory through stencilkit and returns its path.
func newTestStencilsDir(t *testing.T) string {
	t.Helper()
	dir := stencilkit.Seed(t)
	stencilkit.SeedEngineBlockCopies(t, dir, "b")
	return dir
}

// seedEngineWords adds an include of the test-words engine block to each stencil in shipped, under stencilsDir.
// It also writes the claude and codex copies of that block.
func seedEngineWords(t *testing.T, stencilsDir string, shipped map[string][]byte) {
	t.Helper()
	for name, body := range shipped {
		edited := append(append([]byte{}, body...), []byte("\n{{template \"engine-test-words\"}}\n")...)
		if err := os.WriteFile(stencilstore.Path(stencilsDir, name), edited, 0o644); err != nil {
			t.Fatalf("WriteFile(%s) = %v; want nil", name, err)
		}
	}
	for engine, text := range map[string]string{"claude": "Claude words.\n", "codex": "Codex words.\n"} {
		path := stencilstore.Path(stencilsDir, stencilstore.EngineBlockName(engine, "test-words"))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) = %v; want nil", path, err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
		}
	}
}

// requireContains fails the test, naming the missing needle, if text does not contain it.
func requireContains(t *testing.T, text, needle string) {
	t.Helper()
	if !strings.Contains(text, needle) {
		t.Errorf("output does not contain %q", needle)
	}
}

// requireNotContains fails the test if text contains needle.
func requireNotContains(t *testing.T, text, needle string) {
	t.Helper()
	if strings.Contains(text, needle) {
		t.Errorf("output unexpectedly contains %q", needle)
	}
}

// findLineContaining returns the first line of text that contains needle.
// It returns an empty string if no line matches.
func findLineContaining(text, needle string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

// fixStepIncludes returns the fragments the fix step includes by name, keyed by include name.
func fixStepIncludes() map[string][]byte {
	return map[string][]byte{
		"fan-fragment-dispositions":    stencils.FanFragmentDispositions,
		"loom-fragment-loosened-check": stencils.LoomFragmentLoosenedCheck,
		"loom-fragment-tooling-names":  stencils.LoomFragmentToolingNames,
		"loom-fragment-test-economy":   stencils.LoomFragmentTestEconomy,
	}
}

// halfScript scripts one seat of a fake half.
type halfScript struct {
	// result is what Wait returns once it is let through.
	result shuttleengine.Result
	// err, when set, is what Wait returns instead of result.
	err error
	// startErr, when set, makes StartGated fail with it and return no handle.
	startErr error
	// onStart runs inside StartGated, after the seat is registered and before it returns.
	onStart func()
	// hold, when non-nil, blocks Wait until it is closed or the seat is stopped.
	hold chan struct{}
	// writes is the content Wait writes to the seat's one output file before it reports done.
	writes string
	// beforeReturn runs after writes, before Wait reports done.
	beforeReturn func()
	// rewrites holds the review file content the reviewer writes at each gate re-prompt, in order.
	rewrites []string
	// pendingPrompt makes the handle report a delivered pending task prompt, and deliverErr makes that delivery fail.
	pendingPrompt bool
	deliverErr    error
}

// fakeStrandPrefix is the shortname and slug every fake strand name is formed under.
const fakeStrandPrefix = "tst:slug:"

// fakeShuttle is a test double for seatengine.Shuttle: it starts each seat under the role its spec names.
// It records the spec and gate it was given, and hands back a fakeHandle scripted from that seat's halfScript.
// review scripts the review half's chair and fix the fix half's chair.
type fakeShuttle struct {
	review, fix halfScript
	// assist scripts the review half's assistant seat, the one whose role ends in the assistant seat's name.
	assist halfScript

	mu sync.Mutex
	// started holds the roles of the seats that were started, in start order.
	started []string
	specs   map[string]shuttleengine.Spec
	gates   map[string]shuttleengine.GateSpec
	handles map[string]*fakeHandle
	// gateFindings collects the findings of every failed gate evaluation.
	gateFindings []string

	// live holds the roles of the seats ProbeGated finds live; a role absent from it is found nowhere.
	live map[string]bool
	// probeErr holds, per role, the error ProbeGated answers instead of a result.
	probeErr map[string]error
	// probeSpecs holds, per role, the spec ProbeGated was last asked about.
	probeSpecs map[string]shuttleengine.Spec

	// stopErr makes a handle's Stop fail, for every handle or only the one named by stopErrGuid when that is set.
	stopErr     error
	stopErrGuid string
}

// fakeHandle is one started fake seat.
type fakeHandle struct {
	shuttle  *fakeShuttle
	role     string
	guid     string
	runDir   string
	spec     shuttleengine.Spec
	gate     shuttleengine.GateSpec
	script   halfScript
	stopped  chan struct{}
	stopOnce sync.Once
	returned atomic.Bool
	// deliveries counts the DeliverPendingPrompt calls.
	deliveries atomic.Int32
}

// DeliverPendingPrompt counts the call and answers from the seat's script.
func (h *fakeHandle) DeliverPendingPrompt() (bool, error) {
	h.deliveries.Add(1)
	return h.script.pendingPrompt, h.script.deliverErr
}

func (h *fakeHandle) StrandGUID() string { return h.guid }

func (h *fakeHandle) StrandName() string { return fakeStrandPrefix + h.role }

func (h *fakeHandle) RunDir() string { return h.runDir }

// SessionState answers an idle zero reading.
func (h *fakeHandle) SessionState() (shuttleengine.RunSessionState, error) {
	return shuttleengine.RunSessionState{}, nil
}

// Send lands every line.
func (h *fakeHandle) Send(string) error { return nil }

// stop ends the handle's blocked Wait as died.
func (h *fakeHandle) stop() {
	h.stopOnce.Do(func() { close(h.stopped) })
}

// Stop ends the handle's Wait as died, unless the shuttle was told to fail it.
func (h *fakeHandle) Stop() error {
	h.shuttle.mu.Lock()
	failed := h.shuttle.stopErr != nil && (h.shuttle.stopErrGuid == "" || h.shuttle.stopErrGuid == h.guid)
	err := h.shuttle.stopErr
	h.shuttle.mu.Unlock()
	if failed {
		return err
	}
	h.stop()
	return nil
}

// diedResult is what a stopped handle's Wait reports.
func (h *fakeHandle) diedResult() shuttleengine.Result {
	return shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, StrandGUID: h.guid, SessionID: h.role + "-session", RunDir: h.runDir}
}

// Wait blocks as its script says, then reports the scripted result.
// For a done outcome it first writes the seat's output file.
// It then evaluates the seat's gate as the shuttle wait loop does.
func (h *fakeHandle) Wait() (shuttleengine.Result, error) {
	defer h.returned.Store(true)

	if h.script.hold != nil {
		select {
		case <-h.script.hold:
		case <-h.stopped:
			return h.diedResult(), nil
		}
	}
	if h.script.err != nil {
		return shuttleengine.Result{}, h.script.err
	}

	result := h.script.result
	if result.StrandGUID == "" {
		result.StrandGUID = h.guid
	}
	if result.SessionID == "" {
		result.SessionID = h.role + "-session"
	}
	if result.RunDir == "" {
		result.RunDir = h.runDir
	}
	if result.Outcome != shuttleengine.OutcomeDone {
		return result, nil
	}

	if h.script.writes != "" {
		if err := os.MkdirAll(filepath.Dir(h.spec.OutputFiles[0]), 0o755); err != nil {
			return shuttleengine.Result{}, err
		}
		if err := os.WriteFile(h.spec.OutputFiles[0], []byte(h.script.writes), 0o644); err != nil {
			return shuttleengine.Result{}, err
		}
	}
	if h.script.beforeReturn != nil {
		h.script.beforeReturn()
	}
	// A scripted gate outcome stands in for the evaluation.
	// The real entry passes on cap, so a row that needs a failed review gate cannot get one from it.
	if len(h.gate) > 0 && result.Gate == nil {
		gate, err := h.evaluateGate()
		if err != nil {
			return result, err
		}
		result.Gate = gate
	}
	return result, nil
}

// evaluateGate runs the handle's gate spec like the shuttle wait loop:
// each entry's closure runs in list order, skipping off entries.
// A failing entry is re-prompted up to its Attempts.
// Each re-prompt first writes the next rewrites content to the output file, as the seat would.
// A PassOnCap entry that spent its budget is let through.
// Any other entry that spent its budget fails the gate and stops the evaluation.
// A closure's error is returned.
func (h *fakeHandle) evaluateGate() (*shuttleengine.GateOutcome, error) {
	outcome := &shuttleengine.GateOutcome{Passed: true}
	for _, entry := range h.gate {
		if entry.Attempts <= 0 {
			continue
		}
		for reprompts := 0; ; reprompts++ {
			gateResult, err := entry.Gate()
			if err != nil {
				return nil, err
			}
			if gateResult.Passed {
				break
			}
			h.shuttle.mu.Lock()
			h.shuttle.gateFindings = append(h.shuttle.gateFindings, gateResult.Findings)
			h.shuttle.mu.Unlock()
			if reprompts == entry.Attempts {
				if !entry.PassOnCap {
					outcome.Passed = false
				}
				break
			}
			if reprompts < len(h.script.rewrites) {
				if err := os.WriteFile(h.spec.OutputFiles[0], []byte(h.script.rewrites[reprompts]), 0o644); err != nil {
					return nil, err
				}
			}
		}
		if !outcome.Passed {
			break
		}
	}
	return outcome, nil
}

// scriptFor returns the halfScript of the seat spec's role.
// The assist script serves the review half's assistant.
// The review script serves its chair under any role prefix.
// Every other seat gets the fix script.
func (f *fakeShuttle) scriptFor(spec shuttleengine.Spec) halfScript {
	if strings.HasSuffix(spec.Role, reviewHalfRole+"-"+AssistSeatName) {
		return f.assist
	}
	if strings.HasSuffix(spec.Role, reviewHalfRole) {
		return f.review
	}
	return f.fix
}

// initLocked allocates the recording maps on first use; the caller holds f.mu.
func (f *fakeShuttle) initLocked() {
	if f.specs != nil {
		return
	}
	f.specs = map[string]shuttleengine.Spec{}
	f.gates = map[string]shuttleengine.GateSpec{}
	f.handles = map[string]*fakeHandle{}
	f.probeSpecs = map[string]shuttleengine.Spec{}
}

// registerLocked builds the handle of spec's seat from script and records it; the caller holds f.mu.
func (f *fakeShuttle) registerLocked(spec shuttleengine.Spec, gate shuttleengine.GateSpec, script halfScript) *fakeHandle {
	handle := &fakeHandle{
		shuttle: f,
		role:    spec.Role,
		guid:    spec.Role + "-guid",
		runDir:  "/kept/" + spec.Role,
		spec:    spec,
		gate:    gate,
		script:  script,
		stopped: make(chan struct{}),
	}
	f.handles[spec.Role] = handle
	return handle
}

// StartGated registers the seat its spec's role names.
// It returns a handle scripted from that seat's halfScript, or the start error.
func (f *fakeShuttle) StartGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (seatengine.Handle, error) {
	script := f.scriptFor(spec)

	f.mu.Lock()
	f.initLocked()
	var handle *fakeHandle
	if script.startErr == nil {
		handle = f.registerLocked(spec, gate, script)
	}
	f.started = append(f.started, spec.Role)
	f.specs[spec.Role] = spec
	f.gates[spec.Role] = gate
	f.mu.Unlock()

	if script.onStart != nil {
		script.onStart()
	}
	if handle == nil {
		return nil, script.startErr
	}
	return handle, nil
}

// ProbeGated records spec, then answers for the seat its role names.
// It returns the scripted probe error if there is one.
// A live role gets a handle scripted like a started seat; any other role is reported as not found.
func (f *fakeShuttle) ProbeGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (seatengine.Handle, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initLocked()
	f.probeSpecs[spec.Role] = spec
	if err := f.probeErr[spec.Role]; err != nil {
		return nil, false, err
	}
	if !f.live[spec.Role] {
		return nil, false, nil
	}
	return f.registerLocked(spec, gate, f.scriptFor(spec)), true, nil
}

// profileOptions selects how newTestProfile spells its profile.
type profileOptions struct {
	// absolute spells every path of the profile absolute, as validation leaves one, and names targetdir as a second target.
	// Otherwise the paths are relative to the root.
	absolute bool
	// rubric replaces the default rubric when set.
	rubric string
}

// newTestProfile builds a minimal valid Profile over a fresh temp root and returns both.
// The root holds the target and fasit files, an empty targetdir directory and a pair of prior-round files.
// A caller names them in the profile to use them.
func newTestProfile(t *testing.T, opts profileOptions) (root string, p Profile) {
	t.Helper()
	root = t.TempDir()

	writeFixtureFile(t, root, "target.txt", "target")
	writeFixtureFile(t, root, "fasit.txt", "fasit")
	writeFixtureFile(t, root, "prior-review.md", "prior review content")
	writeFixtureFile(t, root, "prior-fixer.md", "prior fixer content")
	if err := os.Mkdir(filepath.Join(root, "targetdir"), 0o755); err != nil {
		t.Fatalf("Mkdir(targetdir) = %v; want nil", err)
	}

	path := func(name string) string {
		if opts.absolute {
			return filepath.Join(root, name)
		}
		return name
	}
	p = Profile{
		Target:          FileSet{Paths: []string{path("target.txt")}},
		Fasit:           FileSet{Paths: []string{path("fasit.txt")}},
		Rubric:          cmp.Or(opts.rubric, "the widget's color must match the housing's color"),
		FixScope:        FixScopeSource,
		ReviewPath:      path("review.md"),
		FixerReportPath: path("fixer-report.md"),
	}
	if opts.absolute {
		p.Target.Paths = append(p.Target.Paths, path("targetdir"))
	}
	return root, p
}

// writeFixtureFile writes content to name under root, failing the test on any I/O error.
func writeFixtureFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) = %v; want nil", name, err)
	}
}

// testFanConfig returns a lenses.Config whose "standard" fan holds the given lenses, out of "style" and "security".
// Its "badlens" fan names an undefined lens, and "huge" is longer than lenses.MaxFanLenses.
func testFanConfig(standard ...string) lenses.Config {
	huge := make([]string, lenses.MaxFanLenses+1)
	for i := range huge {
		huge[i] = "style"
	}
	return lenses.Config{
		Lenses: map[string]string{
			"style":    "style prose",
			"security": "security prose",
		},
		Fans: map[string][]string{
			"standard": standard,
			"badlens":  {"style", "ghost"},
			"huge":     huge,
		},
	}
}

// newEngineForTest wires an Engine to shuttle over a Geometry rooted at root.
func newEngineForTest(t *testing.T, root string, shuttle *fakeShuttle) *Engine {
	t.Helper()
	return newEngineWith(t, Geometry{WorktreeRoot: root, AnchorPath: root}, lenses.Config{}, shuttle)
}

// newEngineWith wires an Engine to shuttle over geom and cfg.
// A geometry without a shortname is given the fake strand prefix as its shortname.
// A geometry without a default engine is given "claude":
// every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
func newEngineWith(t *testing.T, geom Geometry, cfg lenses.Config, shuttle *fakeShuttle) *Engine {
	t.Helper()
	if geom.DefaultEngine == "" {
		geom.DefaultEngine = "claude"
	}
	if geom.Shortname == "" {
		geom.Shortname, geom.Slug = "tst", "slug"
	}
	return New(shuttle, geom, cfg, newTestStencilsDir(t), "", nil)
}

const (
	approvedReview = "---\nverdict: APPROVED\n---\nlooks good\n"
	blockingReview = "---\nverdict: BLOCKING\nfindings:\n" +
		"  - id: F1\n    severity: BLOCKING\n    class: design\n    location: target.txt:1\n    summary: colors do not match\n    fix: change the color in target.txt:1\n" +
		"---\n### [BLOCKING] colors do not match\n**Location:** target.txt:1\n**Issue:** found a mismatch\n"
	malformedReview = "not frontmatter at all\n"

	// nitReview holds one NIT finding, so a fixer is spawned although the review is approved.
	nitReview = "---\nverdict: APPROVED\nfindings:\n" +
		"  - id: N1\n    severity: NIT\n    class: consistency\n    location: target.txt:1\n    summary: naming\n    fix: rename x to y in target.txt:1\n" +
		"---\n### [NIT] naming\n**Location:** target.txt:1\n**Issue:** naming\n"
	// decisionReview holds one decision-class finding and nothing else.
	decisionReview = "---\nverdict: APPROVED\nfindings:\n" +
		"  - id: D1\n    severity: LOW\n    class: decision\n    location: target.txt:1\n    summary: cache scope left open\n    fix: ask the parent to record the cache scope\n" +
		"---\n### [LOW] cache scope left open\n"
	// mixedReview holds one decision-class finding beside one NIT.
	mixedReview = "---\nverdict: APPROVED\nfindings:\n" +
		"  - id: D1\n    severity: LOW\n    class: decision\n    location: target.txt:1\n    summary: cache scope left open\n    fix: ask the parent to record the cache scope\n" +
		"  - id: N1\n    severity: NIT\n    class: consistency\n    location: target.txt:1\n    summary: naming\n    fix: rename x to y in target.txt:1\n" +
		"---\n### [LOW] cache scope left open\n### [NIT] naming\n"

	reviewHalfRole = ReviewRolePrefix
	fixHalfRole    = fixRolePrefix
)

// doneReview scripts a review half whose reviewer writes review and is done.
func doneReview(review string) *fakeShuttle {
	return &fakeShuttle{review: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: review}}
}

// writeDeclaredPatternRecord writes an active PATTERN.md and a decision record under root.
// It returns the record's path.
// The record's `## PATTERN changes` section holds body.
func writeDeclaredPatternRecord(t *testing.T, root, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "PATTERN.md"), []byte("# PATTERN\n\n- `PATTERN-existing-entry` — a rule.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(PATTERN.md) = %v; want nil", err)
	}
	record := filepath.Join(root, "decision-record.md")
	if err := os.WriteFile(record, []byte("# Record\n\n## PATTERN changes\n\n"+body+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(decision record) = %v; want nil", err)
	}
	return record
}

// newFixCase writes review as the profile's review file.
// It returns the engine root, the profile and the digest the review half would hand over.
func newFixCase(t *testing.T, review string) (root string, p Profile, digest string) {
	t.Helper()
	root, p = newTestProfile(t, profileOptions{})
	if err := os.WriteFile(filepath.Join(root, "review.md"), []byte(review), 0o644); err != nil {
		t.Fatalf("WriteFile(review) = %v; want nil", err)
	}
	return root, p, reviewDigest([]byte(review))
}

// gateOf returns a one-entry gate spec named name.
// Its closure returns result and err, and counts each call in calls.
func gateOf(name string, result shuttleengine.GateResult, err error, calls *int) shuttleengine.GateSpec {
	return shuttleengine.GateSpec{{Name: name, Attempts: 1, Gate: func() (shuttleengine.GateResult, error) {
		*calls++
		return result, err
	}}}
}

// fixInstructionFiles returns the content of the fix half's instruction files under the engine root, keyed by file name.
func fixInstructionFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(root, ".lym", "burler", "fix-*"))
	if err != nil || len(dirs) != 1 {
		t.Fatalf("fix instruction dirs = %v, %v; want exactly one", dirs, err)
	}
	entries, err := os.ReadDir(dirs[0])
	if err != nil {
		t.Fatalf("ReadDir(%s) = %v; want nil", dirs[0], err)
	}
	files := map[string]string{}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(dirs[0], entry.Name()))
		if err != nil {
			t.Fatalf("ReadFile(%s) = %v; want nil", entry.Name(), err)
		}
		files[entry.Name()] = string(content)
	}
	return files
}
