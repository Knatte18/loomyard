// bootstrap_test.go tests the bootstrap's spawn, strand and handshake decisions and its success envelope,
// and guards which production code reads a seed's Driver field.

package loomcli

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the spawn predicate over the run lock, the driver lock and the live driver strand, including the mixed rows a lock-only predicate fails; its covering tests run the predicate without asserting its table
func TestMustSpawnDriver(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name             string
		runLockHeld      bool
		driverLockHeld   bool
		driverStrandLive bool
		wantSpawn        bool
	}{
		{"AllFree_Spawn", false, false, false, true},
		{"LockHeld_LiveStrand_NoSpawn", true, false, true, false},
		// The mixed rows from here down catch a predicate that reads only the run lock;
		// the two pure rows above alone would pass it.
		// A driver run by hand holds the lock with no driver strand, and the bootstrap must still not spawn a second one.
		{"LockHeld_NoStrand_NoSpawn", true, false, false, false},
		// A driver between steps takes the run lock only inside each step,
		// so the lock reads free while the strand is live, and the bootstrap must not read that gap as no driver running.
		{"LockFree_LiveStrand_NoSpawn", false, false, true, false},
		{"DriverLockHeld_NoStrand_NoSpawn", false, true, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mustSpawnDriver(tt.runLockHeld, tt.driverLockHeld, tt.driverStrandLive)
			if got != tt.wantSpawn {
				t.Errorf("mustSpawnDriver(%v, %v, %v) = %v; want %v", tt.runLockHeld, tt.driverLockHeld, tt.driverStrandLive, got, tt.wantSpawn)
			}
		})
	}
}

//testtiming:keep pins the driver strand action over every strand shape: none, status-only, live, dead, retiring and full-name; its covering tests resolve it without asserting each arm
func TestResolveDriverStrandAction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		strands  []reedengine.StrandStatus
		want     driverStrandAction
		wantGUID string
	}{
		{
			name:    "NoStrandsAtAll",
			strands: nil,
			want:    driverStrandNone,
		},
		{
			name:    "OnlyOtherStrands",
			strands: []reedengine.StrandStatus{{GUID: "g1", Name: statusStrandDisplayName, PaneID: "%1", Live: true}},
			want:    driverStrandNone,
		},
		{
			name:     "LiveDriverStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: driverStrandDisplayName, PaneID: "%0", Live: true}},
			want:     driverStrandLive,
			wantGUID: "g0",
		},
		{
			name:     "DeadDriverStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: driverStrandDisplayName, PaneID: "", Live: false}},
			want:     driverStrandDead,
			wantGUID: "g0",
		},
		{
			name:     "LiveRetiringDriverStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: driverStrandDisplayName, PaneID: "%0", Live: true, Retiring: true}},
			want:     driverStrandRetiring,
			wantGUID: "g0",
		},
		{
			name:     "DeadRetiringDriverStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: driverStrandDisplayName, PaneID: "", Live: false, Retiring: true}},
			want:     driverStrandDead,
			wantGUID: "g0",
		},
		{
			name:     "LiveFullNameDriverStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: "ly:task:driver", PaneID: "%0", Live: true}},
			want:     driverStrandLive,
			wantGUID: "g0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotGUID := resolveDriverStrandAction(tt.strands)
			if got != tt.want {
				t.Errorf("resolveDriverStrandAction(%+v) action = %v; want %v", tt.strands, got, tt.want)
			}
			if gotGUID != tt.wantGUID {
				t.Errorf("resolveDriverStrandAction(%+v) guid = %q; want %q", tt.strands, gotGUID, tt.wantGUID)
			}
		})
	}
}

func TestStartEnvelopeFields_PinsSuccessEnvelope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// This is the exact key set `lym loom start` prints on success, with no key describing an attach.
	want := map[string]any{
		"driver":      "go",
		"slug":        "slug",
		"run_id":      "slug",
		"status_file": "/s/status.json",
	}
	if diff := cmp.Diff(want, startEnvelopeFields("go", "slug", "slug", "/s/status.json")); diff != "" {
		t.Errorf("startEnvelopeFields mismatch (-want +got):\n%s", diff)
	}
}

// countingWait returns a wait seam that counts its own invocations.
// It stands in for a real sleep.
func countingWait(count *int) func() {
	return func() {
		*count++
	}
}

func TestAwaitRunLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// lockHeldOnCall is the poll on which the lock reads held; zero never.
		lockHeldOnCall int
		lockErr        error
		// aliveTrueCalls is how many alive polls answer true before the child reads gone; negative is always alive.
		aliveTrueCalls int
		halted         bool
		deadline       int
		want           awaitRunLockResult
		// wantRefuse is whether the handshake's disposition of the result refuses the bootstrap.
		wantRefuse bool
		wantErr    bool
		wantWaits  int
	}{
		{name: "ready on a later iteration", lockHeldOnCall: 3, aliveTrueCalls: -1, deadline: 10, want: awaitRunLockReady, wantWaits: 2},
		// Only the deadline refuses: a child that died ran and finished,
		// and a halted machine's live child holds the lock free; neither is a wedged spawn.
		{name: "child died", aliveTrueCalls: 1, deadline: 10, want: awaitRunLockChildDied, wantWaits: 1},
		{name: "deadline", aliveTrueCalls: -1, deadline: 5, want: awaitRunLockDeadline, wantRefuse: true, wantWaits: 5},
		{name: "lock seam errors", lockErr: errors.New("boom"), aliveTrueCalls: -1, deadline: 10, wantErr: true},
		// The order is load-bearing: a child that took the lock and is about to exit must still be reported ready,
		// so `lockHeld` must win even when the alive check would report false.
		{name: "ready before the alive check, child about to exit", lockHeldOnCall: 1, deadline: 10, want: awaitRunLockReady},
		// The regression guard for a finished driver that is still alive with the lock free:
		// the run lock is released when the run returns, and the driver then runs the friction reflection agent,
		// which can take up to `loom.friction.timeout_min`, far longer than the handshake budget.
		// It must report halted, observable on the first poll: post-run bookkeeping is not a wedged spawn,
		// and the deadline would refuse a healthy run as a driver that did not take the run lock.
		{name: "halted while the child is still alive", aliveTrueCalls: -1, halted: true, deadline: 10, want: awaitRunLockHalted},
		// A child that is already gone reports child-died even when the machine is also halted:
		// the more specific signal wins.
		{name: "halted is checked after the alive check", halted: true, deadline: 10, want: awaitRunLockChildDied},
		// An alive child that never takes the lock while the machine stays running is still a wedged spawn.
		// It must still reach the deadline: halted must not make that refusal unreachable.
		{name: "still running with a live child still reaches the deadline", aliveTrueCalls: -1, deadline: 4, want: awaitRunLockDeadline, wantRefuse: true, wantWaits: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lockCalls := 0
			lockHeld := func() (bool, error) {
				lockCalls++
				return tt.lockHeldOnCall > 0 && lockCalls >= tt.lockHeldOnCall, tt.lockErr
			}
			aliveCalls := 0
			alive := func() bool {
				aliveCalls++
				return tt.aliveTrueCalls < 0 || aliveCalls <= tt.aliveTrueCalls
			}
			halted := func() bool { return tt.halted }
			waits := 0

			got, err := awaitRunLock(lockHeld, alive, halted, countingWait(&waits), tt.deadline)

			if tt.wantErr {
				if !errors.Is(err, tt.lockErr) {
					t.Errorf("awaitRunLock() error = %v; want %v", err, tt.lockErr)
				}
			} else if err != nil {
				t.Fatalf("awaitRunLock() unexpected error: %v", err)
			} else if got != tt.want {
				t.Errorf("awaitRunLock() = %v; want %v", got, tt.want)
			} else if refused := dispositionForHandshake(got) == handshakeRefuse; refused != tt.wantRefuse {
				t.Errorf("dispositionForHandshake(%v) refuses = %v; want %v", got, refused, tt.wantRefuse)
			}
			if waits != tt.wantWaits {
				t.Errorf("awaitRunLock() waited %d times; want %d", waits, tt.wantWaits)
			}
		})
	}

	// The refusal's kind is what a caller reads to tell a late driver from a failed spawn.
	if _, fields := driverStartingRefusal("/log"); fields["kind"] != "driver_starting" {
		t.Errorf("driverStartingRefusal(%q) kind = %v; want %q", "/log", fields["kind"], "driver_starting")
	}
}

func TestStatusStrandCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		sh   shell.Shell
		exe  string
		want string
	}{
		{"Posix", shell.Posix(), "/usr/local/bin/lym", `'/usr/local/bin/lym' 'loom' 'checklist'`},
		{"Pwsh", shell.Pwsh(), `C:\lym.exe`, `& 'C:\lym.exe' 'loom' 'checklist'`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statusStrandCmd(tt.sh, tt.exe); got != tt.want {
				t.Errorf("statusStrandCmd(%q) = %q; want %q", tt.exe, got, tt.want)
			}
		})
	}
}

func TestResolveStatusStrandAction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cur := statuspane.BuildIdentity{Path: "/bin/lym", Size: 10, ModTime: 100}
	matching := &statuspane.Sidecar{GUID: "g0", Build: cur}
	tests := []struct {
		name     string
		strands  []reedengine.StrandStatus
		sidecar  *statuspane.Sidecar
		want     statusStrandAction
		wantGUID string
	}{
		{
			name:    "NoStrandsAtAll",
			strands: nil,
			want:    statusStrandAdd,
		},
		{
			name:    "OnlyOtherStrands",
			strands: []reedengine.StrandStatus{{GUID: "g1", Name: "discussion::g1", PaneID: "%2", Live: true}},
			want:    statusStrandAdd,
		},
		{
			name:     "LiveStatusStrand",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			sidecar:  matching,
			want:     statusStrandKeep,
			wantGUID: "g0",
		},
		// The DeadEntry rows cover a strand whose pane is gone while reed still tracks it,
		// as after a server restart, a reboot, a crash, a kill-server or a zombie-boot force-reap.
		// A bootstrap that decides by the entry's presence alone reports the pane as already there,
		// and it never brings the status pane back.
		{
			name:     "DeadEntryWithClearedPaneBinding",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "", Live: false}},
			sidecar:  matching,
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name:     "DeadEntryWithADeadPane",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: false}},
			sidecar:  matching,
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name: "LiveStatusStrandAmongOthers",
			strands: []reedengine.StrandStatus{
				{GUID: "g1", Name: "plan::g1", PaneID: "%3", Live: true},
				{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true},
			},
			sidecar:  matching,
			want:     statusStrandKeep,
			wantGUID: "g0",
		},
		{
			name:     "LiveStrandDifferentBuildReplaces",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			sidecar:  &statuspane.Sidecar{GUID: "g0", Build: statuspane.BuildIdentity{Path: "/bin/lym", Size: 11, ModTime: 100}},
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name:     "LiveStrandNoSidecarReplaces",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
		{
			name:     "LiveStrandSidecarNamesOtherGUIDReplaces",
			strands:  []reedengine.StrandStatus{{GUID: "g0", Name: statusStrandDisplayName, PaneID: "%0", Live: true}},
			sidecar:  &statuspane.Sidecar{GUID: "other", Build: cur},
			want:     statusStrandReplace,
			wantGUID: "g0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotGUID := resolveStatusStrandAction(tt.strands, tt.sidecar, cur)
			if got != tt.want {
				t.Errorf("resolveStatusStrandAction(%+v) action = %v; want %v", tt.strands, got, tt.want)
			}
			if gotGUID != tt.wantGUID {
				t.Errorf("resolveStatusStrandAction(%+v) guid = %q; want %q", tt.strands, gotGUID, tt.wantGUID)
			}
		})
	}
}

// driverFieldRead records one `<seedTypedIdent>.Driver` read.
// It holds the file (repo-root-relative, slash-normalized) and the line of the read.
// Its enclosing top-level function is empty outside any function.
type driverFieldRead struct {
	relPath  string
	function string
	line     int
}

// isShedrunSeedTypeExpr reports whether expr is the type expression "shedrun.Seed".
func isShedrunSeedTypeExpr(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == "shedrun" && sel.Sel.Name == "Seed"
}

// isShedrunReadSeedCall reports whether expr is a call to shedrun.ReadSeed.
func isShedrunReadSeedCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == "shedrun" && sel.Sel.Name == "ReadSeed"
}

// scanFileForDriverFieldReads returns every "<ident>.Driver" selector in the Go source file at path
// whose ident is seed-typed: the file declares it with type shedrun.Seed,
// or assigns it the first result of a shedrun.ReadSeed call with :=.
// It is a tripwire, not a completeness proof:
// it recognizes the patterns of driver-seeding code, not every way a diff could alias a shedrun.Seed value.
// A pattern it cannot see is a gap to close by hand when found.
func scanFileForDriverFieldReads(path string) ([]driverFieldRead, error) {
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		// A file that fails to parse outright is not this scan's concern, since go build already catches it.
		return nil, nil //nolint:nilerr
	}
	return driverFieldReadsIn(fset, astFile), nil
}

// driverFieldReadsIn returns every ".Driver" selector in an already-parsed file whose operand is a shedrun.Seed.
func driverFieldReadsIn(fset *token.FileSet, astFile *ast.File) []driverFieldRead {
	seedTyped := map[string]bool{}
	ast.Inspect(astFile, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			if node.Type.Params != nil {
				for _, field := range node.Type.Params.List {
					if !isShedrunSeedTypeExpr(field.Type) {
						continue
					}
					for _, name := range field.Names {
						seedTyped[name.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			if isShedrunSeedTypeExpr(node.Type) {
				for _, name := range node.Names {
					seedTyped[name.Name] = true
				}
			}
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i >= len(node.Lhs) || !isShedrunReadSeedCall(rhs) {
					continue
				}
				if ident, ok := node.Lhs[i].(*ast.Ident); ok {
					seedTyped[ident.Name] = true
				}
			}
		}
		return true
	})

	// An allowlist entry can name one reading function rather than a whole file,
	// so each hit needs its enclosing top-level declaration's function name.
	var found []driverFieldRead
	for _, decl := range astFile.Decls {
		function := ""
		if fn, ok := decl.(*ast.FuncDecl); ok {
			function = fn.Name.Name
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Driver" {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || !seedTyped[ident.Name] {
				return true
			}
			found = append(found, driverFieldRead{function: function, line: fset.Position(sel.Pos()).Line})
			return true
		})
	}
	return found
}

// driverScanMinFiles is the floor for the number of production .go files the scan reads outside internal/shedrun.
// A scan that reads fewer files than this has walked the wrong tree.
const driverScanMinFiles = 100

// scanRepoForDriverFieldReads returns every driver-field read
// in the module's production (non-test) .go files outside internal/shedrun,
// each with its repo-root-relative, slash-normalized path.
// It also returns the count of files scanned.
func scanRepoForDriverFieldReads(t *testing.T) ([]driverFieldRead, int) {
	t.Helper()
	var all []driverFieldRead

	scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
		if strings.HasPrefix(f.Rel, "internal/shedrun/") {
			return
		}
		astFile := f.AST(t, 0)
		for _, r := range driverFieldReadsIn(f.FileSet(), astFile) {
			r.relPath = f.Rel
			all = append(all, r)
		}
	})
	return all, scanned
}

// driverFieldReadCarveOuts lists the production functions that may read a seed's Driver field.
// Each entry is keyed "<repo-root-relative file>:<function>" and must lie outside internal/loomcli and internal/shedrun.
// The key names a function rather than a file, so a second reader added to the same file still fails the scan.
// Each entry is a deliberate exception, not a widening, and states its justification beside the entry it joins.
var driverFieldReadCarveOuts = []scankit.Entry{
	// Do not drop this read: without it, a --driver the operator typed against a seeded run is silently ignored,
	// where the refusal is a loud failure, visible on the command line.
	// No producer, engine or generic verb reaches it.
	{
		Key: "internal/battencli/arm.go:refuseAdoptedSeed",
		Why: "compares a typed --driver against the run's recorded one and refuses on the envelope; selects no spawn and gates no behaviour",
	},
}

//lym:guard
func TestDriverChoiceSingleSiteInvariant_OnlyLoomcliReadsTheSeedDriverField(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	found, scanned := scanRepoForDriverFieldReads(t)
	scankit.RequireFloor(t, scanned, driverScanMinFiles, "driver-field-read scan")

	carveOuts := scankit.NewAllowlist(driverFieldReadCarveOuts)
	var outside []driverFieldRead
	sawLoomcli := false
	for _, f := range found {
		if strings.HasPrefix(f.relPath, "internal/loomcli/") {
			sawLoomcli = true
			continue
		}
		if carveOuts.Allowed(f.relPath + ":" + f.function) {
			continue
		}
		outside = append(outside, f)
	}
	carveOuts.RequireNoStale(t)

	// internal/shedrun is the field's sole parser and writer.
	// Before allowlisting a reader elsewhere, confirm that it belongs to a recipe's bootstrap verb:
	// not a producer, a generic verb, or an engine gating behaviour on the recorded value.
	if len(outside) > 0 {
		locs := make([]string, 0, len(outside))
		for _, f := range outside {
			locs = append(locs, fmt.Sprintf("%s:%d", f.relPath, f.line))
		}
		sort.Strings(locs)
		t.Errorf("found a production reader of shedrun.Seed's Driver field outside internal/loomcli and internal/shedrun: %s -- per the Driver Choice Single-Site Invariant, a recorded seed driver value is read in exactly one place per recipe, that recipe's own bootstrap verb; review the new site and, if it is legitimately a second recipe's own bootstrap package, extend this scan's allowlist deliberately rather than widen it silently", strings.Join(locs, ", "))
	}
	if !sawLoomcli {
		t.Error("the scan found no driver-field reader inside internal/loomcli at all -- want at least sharedbootstrap.go's seedAndCommitBootstrap to be found; either that site moved or the scan itself has stopped matching real code")
	}
}

//testtiming:keep pins the driver-field scan telling two readers in one file apart by enclosing function, which the carve-out key relies on; the repo-wide scan asserts only that no reader sits outside
func TestScanFileForDriverFieldReads_StampsTheEnclosingFunction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "two_readers.go")
	src := `package fixture

import "github.com/Knatte18/loomyard/internal/shedrun"

func allowedReader(seed shedrun.Seed) string { return seed.Driver }

func plantedGate(seed shedrun.Seed) bool { return seed.Driver == shedrun.DriverLLM }
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err := scanFileForDriverFieldReads(path)
	if err != nil {
		t.Fatalf("scanFileForDriverFieldReads() error = %v; want nil", err)
	}
	var functions []string
	for _, f := range found {
		functions = append(functions, f.function)
	}
	sort.Strings(functions)
	if got, want := strings.Join(functions, ","), "allowedReader,plantedGate"; got != want {
		t.Errorf("scanFileForDriverFieldReads() functions = %q; want %q", got, want)
	}
}

func TestStatusStrandSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// shortname is the hub's recorded shortname; empty records none.
		shortname string
		// entries are the board entries the hub's board holds; none means the hub has no board.
		entries []string
		want    string
	}{
		{"TheRunsHandleOpensTheTitle", "", []string{`{"id":1,"slug":"run","kind":"task","labels":["bug"],"handle":"T4"}`}, "T4 [P0] tapestry"},
		{"TheShortnameAndProjectHandleStandInBrackets", "ly", []string{
			`{"id":1,"slug":"proj","kind":"project","labels":["bug"],"handle":"P3"}`,
			`{"id":2,"slug":"run","kind":"task","labels":["bug"],"project":"proj","handle":"T4"}`,
		}, "T4 [ly:P3] tapestry"},
		{"AnEntryOfAnotherSlugKeepsTheRecipe", "", []string{`{"id":1,"slug":"other","kind":"task","labels":["bug"],"handle":"T4"}`}, "tapestry"},
		{"NoBoardKeepsTheRecipe", "", nil, "tapestry"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := locationkit.Location(t.TempDir(), "run", "")
			if len(tt.entries) > 0 {
				boardkit.WriteBoard(t, fabriclayout.BoardDir(location.HubPath), tt.entries...)
			}
			if tt.shortname != "" {
				if err := fabricengine.WriteShortname(fabriclayout.BoardDir(location.HubPath), tt.shortname); err != nil {
					t.Fatalf("record the shortname: %v", err)
				}
			}
			c := &loomCLI{location: location, recipe: "tapestry"}

			got := c.statusStrandSpec("/fixed/lym")

			// The wanted spec leaves IfAbsent off.
			want := reedengine.AddSpec{
				NameOverride: statusStrandDisplayName,
				Cmd:          statusStrandCmd(shell.ForGOOS(), "/fixed/lym"),
				Display:      render.Display{Anchor: render.AnchorOverview, Order: statusStrandOrder, Title: tt.want},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("statusStrandSpec() = %+v; want %+v", got, want)
			}
			if got.Display.Order <= orchcli.RunsStrandOrder {
				t.Errorf("Display.Order = %d; want it after the runs strand's %d", got.Display.Order, orchcli.RunsStrandOrder)
			}
		})
	}
}
