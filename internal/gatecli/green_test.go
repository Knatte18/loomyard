// green_test.go covers the green record:
// a tier's fingerprint, what an entry covers and how a call subtracts an entry from a tier run,
// how writes to the worktree and hub records merge and prune, and how a malformed file reads.

package gatecli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// greenTier returns a tier whose command takes targets and args.
func greenTier() gateslot.Tier {
	return gateslot.Tier{Command: "go test {targets} {args}", Dir: ".", AllTargets: "./...", Counter: "go-json", TimeoutMin: 1, Parallel: 1, Slots: 1}
}

// withTier returns tier with change applied.
func withTier(tier gateslot.Tier, change func(*gateslot.Tier)) gateslot.Tier {
	change(&tier)
	return tier
}

func TestGreenRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("the fingerprint ignores parallel, timeouts and slots and nothing else", func(t *testing.T) {
		t.Parallel()
		base := greenTier()
		same := base
		same.Parallel, same.TimeoutMin, same.TestTimeoutMin, same.Slots = 8, 90, 45, 0
		noBuild := gateslot.BuildStep{}
		if gateslot.TierFingerprint(base, noBuild, nil) != gateslot.TierFingerprint(same, noBuild, nil) {
			t.Error("gateslot.TierFingerprint changed with parallel, timeout_min, test_timeout_min and slots; want them ignored")
		}
		// wantBase pins the fingerprint of the base tier, so any change to what the fingerprint hashes fails here.
		const wantBase = "a3839b7915cd21ad432412c4d7cb98e94605df7f6d1beb7f17c0515b7a6dd1af"
		if got := gateslot.TierFingerprint(base, noBuild, nil); got != wantBase {
			t.Errorf("gateslot.TierFingerprint(greenTier(), BuildStep{}, nil) = %s; want %s", got, wantBase)
		}
		sharedBuild := base
		sharedBuild.SharedBuild = true
		build := gateslot.BuildStep{Command: "dotnet build", TimeoutMin: 5}
		otherBuild := gateslot.BuildStep{Command: "dotnet build -m", TimeoutMin: 5}
		for name, changed := range map[string]string{
			"command":      gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.Command = "go test -count=1 {targets} {args}" }), noBuild, nil),
			"env":          gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.Env = map[string]string{"GOFLAGS": "-trimpath"} }), noBuild, nil),
			"all_targets":  gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.AllTargets = "./internal/..." }), noBuild, nil),
			"counter":      gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.Counter = "vstest" }), noBuild, nil),
			"results":      gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.Results = resultsTRX }), noBuild, nil),
			"filter":       gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.Filter = "Category!=Slow" }), noBuild, nil),
			"shared_build": gateslot.TierFingerprint(sharedBuild, noBuild, nil),
			"carry":        gateslot.TierFingerprint(withTier(base, func(tier *gateslot.Tier) { tier.NoCarry = true }), noBuild, nil),
			"build":        gateslot.TierFingerprint(sharedBuild, build, nil),
			"inert_paths":  gateslot.TierFingerprint(base, noBuild, []string{"*.md"}),
		} {
			if changed == wantBase {
				t.Errorf("gateslot.TierFingerprint is unchanged by a changed %s; want it to differ", name)
			}
		}
		if gateslot.TierFingerprint(sharedBuild, build, nil) == gateslot.TierFingerprint(sharedBuild, otherBuild, nil) {
			t.Error("gateslot.TierFingerprint is unchanged by a changed build under shared_build; want it to differ")
		}
		if gateslot.TierFingerprint(base, build, nil) != gateslot.TierFingerprint(base, otherBuild, nil) {
			t.Error("gateslot.TierFingerprint changed with the build of a tier without shared_build; want it ignored")
		}
	})

	t.Run("a pass carries to a tree formatting alone made from its tree, keeping whether a run passed it", func(t *testing.T) {
		t.Parallel()
		gateDir := t.TempDir()
		fingerprint := gateslot.TierFingerprint(greenTier(), gateslot.BuildStep{}, nil)
		passed := greenEntry{Fingerprint: fingerprint, Tree: "unformatted", Commit: "c1", ModuleDir: ".", Whole: true, Runs: []string{"run.log"}, RanOnTree: true}
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		if err := recordGreen(filepath.Join(gateDir, greenFileName), passed, now); err != nil {
			t.Fatalf("recordGreen: %v", err)
		}
		if err := sourceformat.RecordFormatted(gateDir, "unformatted", "formatted", now); err != nil {
			t.Fatalf("RecordFormatted: %v", err)
		}
		inert := greenEntry{Fingerprint: fingerprint, Tree: "inert", Commit: "c3", ModuleDir: ".", Whole: true}
		if err := recordGreen(filepath.Join(gateDir, greenFileName), inert, now); err != nil {
			t.Fatalf("recordGreen: %v", err)
		}
		if err := sourceformat.RecordFormatted(gateDir, "inert", "inert-formatted", now); err != nil {
			t.Fatalf("RecordFormatted: %v", err)
		}
		g := openGreen(gateDir, "", startTree{root: t.TempDir(), tree: "formatted", commit: "c2"}, "go", gateslot.Config{}, "")
		whole, _ := g.record.covered(fingerprint, "formatted", ".", nil, nil, false)
		if whole == nil {
			t.Fatal("covered(formatted tree) = nil; want the unformatted tree's whole entry carried to it")
		}
		if whole.Commit != "c2" || !whole.RanOnTree || !slices.Equal(whole.Runs, []string{"run.log"}) {
			t.Errorf("carried entry = commit %q, ran on tree %v, runs %v; want commit c2, run on the tree, runs [run.log]", whole.Commit, whole.RanOnTree, whole.Runs)
		}
		if exact, _ := g.record.covered(fingerprint, "formatted", ".", nil, nil, true); exact == nil {
			t.Error("covered(formatted tree, exact tree) = nil; want the carried pass that ran on the unformatted tree")
		}
		fromInert := openGreen(gateDir, "", startTree{root: t.TempDir(), tree: "inert-formatted", commit: "c4"}, "go", gateslot.Config{}, "")
		if carried, _ := fromInert.record.covered(fingerprint, "inert-formatted", ".", nil, nil, false); carried == nil {
			t.Fatal("covered(tree formatted from an inert carry) = nil; want the inert carry copied to it")
		}
		if exact, _ := fromInert.record.covered(fingerprint, "inert-formatted", ".", nil, nil, true); exact != nil {
			t.Error("covered(tree formatted from an inert carry, exact tree) found an entry; want nil, since no run passed it")
		}
	})

	t.Run("a whole entry does not carry explicit targets whose counter tells that they selected no test", func(t *testing.T) {
		t.Parallel()
		pytest := withTier(greenTier(), func(tier *gateslot.Tier) { tier.Counter = counterPytest })
		vstest := withTier(greenTier(), func(tier *gateslot.Tier) { tier.Counter = counterVSTest })
		vitest := withTier(greenTier(), func(tier *gateslot.Tier) { tier.Counter = counterVitest })
		tests := []struct {
			name        string
			tier        gateslot.Tier
			scopeForm   string
			args        []string
			wantCarried bool
		}{
			{"ExplicitPytestTargets", pytest, scopeTargets, nil, false},
			{"EveryPytestTarget", pytest, scopeAll, nil, true},
			{"ExplicitGoTargets", greenTier(), scopeTargets, nil, true},
			{"ExplicitVSTestTargetsUnderAFilter", vstest, scopeTargets, []string{"--filter", "Name=X"}, false},
			{"ExplicitVSTestTargetsUnderAnOption", vstest, scopeTargets, []string{"-c", "Release"}, true},
			{"ExplicitVitestTargetsUnderATestName", vitest, scopeTargets, []string{"-t", "x"}, false},
		}
		for _, tt := range tests {
			entry := greenEntry{Fingerprint: gateslot.TierFingerprint(tt.tier, gateslot.BuildStep{}, nil), Tree: "t", ModuleDir: ".", Args: tt.args, Whole: true}
			green := &greenRun{root: t.TempDir(), tree: "t", record: greenRecord{Entries: []greenEntry{entry}}}
			run := tierRun{number: 1, tier: tt.tier, scopeForm: tt.scopeForm, args: tt.args, invocations: []invocation{{dir: "."}}}
			plan := green.subtract(context.Background(), run, nil)
			if carried := len(plan.invocations) == 0; carried != tt.wantCarried {
				t.Errorf("%s: subtract() carried the run = %t; want %t", tt.name, carried, tt.wantCarried)
			}
		}
	})

	t.Run("covered answers by fingerprint, tree, module and args", func(t *testing.T) {
		t.Parallel()
		guardFilter := []string{"-run", "^(TestA|TestB)$"}
		watchSkip := []string{"-skip", "^(TestA)$"}
		record := greenRecord{Entries: []greenEntry{
			{Fingerprint: "f", Tree: "t", ModuleDir: ".", Whole: true},
			{Fingerprint: "f", Tree: "t", ModuleDir: ".", Args: []string{"-count=1"}, Packages: []string{"./b"}},
			{Fingerprint: "g", Tree: "t", ModuleDir: ".", Args: guardFilter, Packages: []string{"./x"}},
			{Fingerprint: "s", Tree: "t", ModuleDir: ".", Args: watchSkip, Packages: []string{"./y"}},
			{Fingerprint: "h", Tree: "t", ModuleDir: ".", Packages: []string{"./b"}},
			{Fingerprint: "h", Tree: "t", ModuleDir: ".", Packages: []string{"./a", "./b"}},
			{Fingerprint: "k", Tree: "t", ModuleDir: ".", Held: []string{"TestH"}, Whole: true},
		}}
		tests := []struct {
			name         string
			fingerprint  string
			tree         string
			moduleDir    string
			args         []string
			held         []string
			wantWhole    bool
			wantPackages []string
		}{
			{name: "an entry that held a test back covers a request that holds it back too", fingerprint: "k", tree: "t", moduleDir: ".", held: []string{"TestH", "TestI"}, wantWhole: true},
			{name: "an entry that held a test back never covers a request that runs it", fingerprint: "k", tree: "t", moduleDir: ".", held: []string{"TestI"}},
			{name: "an entry that held nothing back covers a request that holds tests back", fingerprint: "f", tree: "t", moduleDir: ".", held: []string{"TestH"}, wantWhole: true},
			{name: "a whole entry covers an empty-args request", fingerprint: "f", tree: "t", moduleDir: ".", wantWhole: true},
			{name: "an empty-args entry covers the guard step's own -run filter", fingerprint: "f", tree: "t", moduleDir: ".", args: guardFilter, wantWhole: true},
			{name: "an empty-args entry covers a request under the watch skip", fingerprint: "f", tree: "t", moduleDir: ".", args: watchSkip, wantWhole: true},
			{name: "a watch-skip entry never covers an empty-args request", fingerprint: "s", tree: "t", moduleDir: "."},
			{name: "an empty-args entry covers no other args", fingerprint: "f", tree: "t", moduleDir: ".", args: []string{"-run", "TestA"}},
			{name: "an entry under -count=1 covers an exact repeat of those args", fingerprint: "f", tree: "t", moduleDir: ".", args: []string{"-count=1"}, wantPackages: []string{"./b"}},
			{name: "a guard-filter entry never covers an empty-args request", fingerprint: "g", tree: "t", moduleDir: "."},
			{name: "a guard-filter entry covers an exact repeat of the guard group", fingerprint: "g", tree: "t", moduleDir: ".", args: guardFilter, wantPackages: []string{"./x"}},
			{name: "package entries of one key join", fingerprint: "h", tree: "t", moduleDir: ".", wantPackages: []string{"./a", "./b"}},
			{name: "another tree covers nothing", fingerprint: "f", tree: "u", moduleDir: "."},
			{name: "another module covers nothing", fingerprint: "f", tree: "t", moduleDir: "sub"},
			{name: "another fingerprint covers nothing", fingerprint: "z", tree: "t", moduleDir: "."},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				whole, parts := record.covered(tt.fingerprint, tt.tree, tt.moduleDir, tt.args, tt.held, false)
				packages := packagesOf(parts)
				if (whole != nil) != tt.wantWhole || !slices.Equal(packages, tt.wantPackages) {
					t.Errorf("covered(%q, %q, %q, %q, %q) = %+v, %q; want whole %v, %q", tt.fingerprint, tt.tree, tt.moduleDir, tt.args, tt.held, whole, packages, tt.wantWhole, tt.wantPackages)
				}
			})
		}
	})

	t.Run("the none scoper carries only a whole entry and the go scoper also subtracts packages", func(t *testing.T) {
		t.Parallel()
		tier := greenTier()
		root := t.TempDir()
		bothTargets := [][]string{{"./a", "./b"}}
		const passLog = "/runs/pass.log"
		tests := []struct {
			name  string
			entry greenEntry
			// scoper names the hub's language row; empty for none.
			scoper      string
			noCarry     bool
			manual      bool
			number      int
			noReuse     bool
			wantTargets [][]string
			wantCarried []string
			wantReused  []string
		}{
			{name: "a carry: false tier keeps its invocation despite a whole entry", entry: greenEntry{Whole: true}, noCarry: true, wantTargets: bothTargets},
			{name: "a manual tier keeps its invocation despite a whole entry", entry: greenEntry{Whole: true}, manual: true, number: 4, wantTargets: bothTargets},
			{name: "the billed tier keeps its invocation despite a whole entry", entry: greenEntry{Whole: true}, number: gateslot.BilledTier, wantTargets: bothTargets},
			{name: "a call whose gate key opts out of reuse keeps its invocation despite a whole entry", entry: greenEntry{Whole: true}, noReuse: true, wantTargets: bothTargets},
			{name: "a whole entry carries under the none scoper and names its run", entry: greenEntry{Whole: true, Runs: []string{passLog}}, wantReused: []string{passLog}},
			{name: "a whole entry that names no run carries with an unnamed run", entry: greenEntry{Whole: true}, wantReused: []string{""}},
			{name: "a package entry carries nothing under the none scoper", entry: greenEntry{Packages: []string{"./a"}}, wantTargets: bothTargets},
			{name: "a package entry runs the rest under the go scoper and names its run", entry: greenEntry{Packages: []string{"./a"}, Runs: []string{passLog}}, scoper: "go", wantTargets: [][]string{{"./b"}}, wantCarried: []string{"./a"}, wantReused: []string{passLog}},
			{name: "a package entry naming every target carries under the go scoper and names its run", entry: greenEntry{Packages: []string{"./a", "./b"}, Runs: []string{passLog}}, scoper: "go", wantReused: []string{passLog}},
			{name: "a package entry naming other packages changes nothing", entry: greenEntry{Packages: []string{"./c"}}, scoper: "go", wantTargets: bothTargets},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				runTier := tier
				runTier.NoCarry, runTier.Manual = tt.noCarry, tt.manual
				tt.entry.Fingerprint, tt.entry.Tree, tt.entry.ModuleDir = gateslot.TierFingerprint(runTier, gateslot.BuildStep{}, nil), "t", "."
				run := tierRun{number: tt.number, tier: runTier, invocations: []invocation{{dir: ".", targets: []string{"./a", "./b"}}}}
				cfg := gateslot.Config{Scoper: cmp.Or(tt.scoper, "none"), Languages: langtable.Shipped()}
				green := &greenRun{root: root, tree: "t", record: greenRecord{Entries: []greenEntry{tt.entry}}, cfg: cfg, noReuse: tt.noReuse}
				plan := green.subtract(context.Background(), run, nil)
				var gotTargets [][]string
				for _, inv := range plan.invocations {
					gotTargets = append(gotTargets, inv.targets)
				}
				if !reflect.DeepEqual(gotTargets, tt.wantTargets) || !slices.Equal(plan.carried["."], tt.wantCarried) || !slices.Equal(plan.reusedFrom, tt.wantReused) {
					t.Errorf("subtract() = targets %q, carried %q, reused from %q; want %q, %q, %q", gotTargets, plan.carried["."], plan.reusedFrom, tt.wantTargets, tt.wantCarried, tt.wantReused)
				}
			})
		}
	})

	t.Run("a write keeps the current tree and each fingerprint's 20 newest whole-green commits and drops the rest", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), greenFileName)
		start := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
		const written = greenWholeCommitsKept + 5
		for i := range written {
			entry := greenEntry{Fingerprint: "f", Tree: fmt.Sprintf("tree%02d", i), Commit: fmt.Sprintf("commit%02d", i), ModuleDir: ".", Whole: true}
			if err := recordGreen(path, entry, start.Add(time.Duration(i)*time.Minute)); err != nil {
				t.Fatalf("recordGreen() = %v; want nil", err)
			}
		}
		other := greenEntry{Fingerprint: "g", Tree: "tree00", Commit: "commit00", ModuleDir: ".", Packages: []string{"./x"}}
		if err := recordGreen(path, other, start.Add(time.Hour)); err != nil {
			t.Fatalf("recordGreen() = %v; want nil", err)
		}

		record := readGreen(path)
		var commits []string
		for _, entry := range record.Entries {
			if entry.Fingerprint == "f" {
				commits = append(commits, entry.Commit)
			}
		}
		if len(commits) != greenWholeCommitsKept || !slices.Contains(commits, fmt.Sprintf("commit%02d", written-1)) || slices.Contains(commits, "commit00") {
			t.Errorf("fingerprint f commits after %d writes = %q; want the newest %d", written, commits, greenWholeCommitsKept)
		}
		if len(record.Entries) != greenWholeCommitsKept+1 || record.Entries[len(record.Entries)-1].Fingerprint != "g" {
			t.Errorf("entries = %+v; want the 20 kept whole commits and the package entry of the current tree", record.Entries)
		}
	})

	t.Run("whole entries under args never count against the kept commits and are dropped with their tree", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), greenFileName)
		start := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
		base := greenEntry{Fingerprint: "f", ModuleDir: ".", Whole: true}
		first := base
		first.Tree, first.Commit = "tree-first", "commit-first"
		if err := recordGreen(path, first, start); err != nil {
			t.Fatalf("recordGreen() = %v; want nil", err)
		}
		for i := range greenWholeCommitsKept {
			filtered := base
			filtered.Tree, filtered.Commit, filtered.Args = fmt.Sprintf("tree%02d", i), fmt.Sprintf("commit%02d", i), []string{"-run", "X"}
			if err := recordGreen(path, filtered, start.Add(time.Duration(i+1)*time.Minute)); err != nil {
				t.Fatalf("recordGreen() = %v; want nil", err)
			}
		}

		var commits []string
		for _, entry := range readGreen(path).Entries {
			commits = append(commits, entry.Commit)
		}
		want := []string{"commit-first", fmt.Sprintf("commit%02d", greenWholeCommitsKept-1)}
		if !slices.Equal(commits, want) {
			t.Errorf("commits after %d filtered passes = %q; want %q", greenWholeCommitsKept, commits, want)
		}
	})

	t.Run("a hub write keeps every entry of the trees written last and drops the older trees", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), hubGreenFileName)
		start := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
		const written = hubGreenTreesKept + 5
		for i := range written {
			entry := greenEntry{Fingerprint: "f", Tree: fmt.Sprintf("tree%02d", i), Commit: fmt.Sprintf("commit%02d", i), ModuleDir: ".", Packages: []string{"./a"}, RanOnTree: true}
			if err := recordHubGreen(path, entry, start.Add(time.Duration(i)*time.Minute)); err != nil {
				t.Fatalf("recordHubGreen() = %v; want nil", err)
			}
		}
		newestTree := fmt.Sprintf("tree%02d", written-1)
		second := greenEntry{Fingerprint: "g", Tree: newestTree, Commit: "elsewhere", ModuleDir: ".", Whole: true, RanOnTree: true}
		if err := recordHubGreen(path, second, start.Add(time.Hour)); err != nil {
			t.Fatalf("recordHubGreen() = %v; want nil", err)
		}

		record := readGreen(path)
		trees := map[string]bool{}
		for _, entry := range record.Entries {
			trees[entry.Tree] = true
		}
		if len(trees) != hubGreenTreesKept || !trees[newestTree] || trees["tree00"] || trees[fmt.Sprintf("tree%02d", written-hubGreenTreesKept-1)] {
			t.Errorf("trees after %d writes = %v; want the %d written last", written, trees, hubGreenTreesKept)
		}
		if onTree := record.onTree(newestTree); len(onTree) != 2 {
			t.Errorf("onTree(%s) = %+v; want the package entry and the whole entry of another fingerprint", newestTree, onTree)
		}
	})

	t.Run("a package entry joins the key's packages, and a whole entry replaces them and is never replaced by packages", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), greenFileName)
		now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
		entry := greenEntry{Fingerprint: "f", Tree: "t", Commit: "c", ModuleDir: "."}
		for _, step := range []struct {
			packages []string
			whole    bool
			run      string
			want     greenEntry
		}{
			{packages: []string{"./b"}, run: "1.log", want: greenEntry{Packages: []string{"./b"}, Runs: []string{"1.log"}}},
			{packages: []string{"./a"}, run: "2.log", want: greenEntry{Packages: []string{"./a", "./b"}, Runs: []string{"1.log", "2.log"}}},
			{whole: true, run: "3.log", want: greenEntry{Whole: true, Runs: []string{"3.log"}}},
			{packages: []string{"./c"}, run: "4.log", want: greenEntry{Whole: true, Runs: []string{"3.log"}}},
		} {
			next := entry
			next.Packages, next.Whole, next.Runs = step.packages, step.whole, []string{step.run}
			if err := recordGreen(path, next, now); err != nil {
				t.Fatalf("recordGreen() = %v; want nil", err)
			}
			entries := readGreen(path).Entries
			if len(entries) != 1 || entries[0].Whole != step.want.Whole || !slices.Equal(entries[0].Packages, step.want.Packages) || !slices.Equal(entries[0].Runs, step.want.Runs) {
				t.Fatalf("entries after %+v = %+v; want one entry %+v", step, entries, step.want)
			}
		}
	})

	t.Run("an exact-tree lookup skips an entry no run on the tree passed, and packages run there are kept beside it", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
		carried := greenEntry{Fingerprint: "f", Tree: "t", Commit: "c", ModuleDir: ".", Whole: true}
		ran := greenEntry{Fingerprint: "f", Tree: "t", Commit: "c", ModuleDir: ".", Packages: []string{"./b"}, RanOnTree: true}
		record := greenRecord{}.with(carried, now).with(ran, now)
		whole, parts := record.covered("f", "t", ".", nil, nil, true)
		if packages := packagesOf(parts); whole != nil || !slices.Equal(packages, []string{"./b"}) {
			t.Errorf("covered(exact tree) = %+v, %q; want no whole entry and ./b", whole, packages)
		}
		if whole, _ := record.covered("f", "t", ".", nil, nil, false); whole == nil {
			t.Errorf("covered() over %+v = no whole entry; want the carried one", record.Entries)
		}
	})

	t.Run("entries that held different tests back are kept apart", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
		held := greenEntry{Fingerprint: "f", Tree: "t", Commit: "c", ModuleDir: ".", Held: []string{"TestH"}, Packages: []string{"./a"}}
		unheld := greenEntry{Fingerprint: "f", Tree: "t", Commit: "c", ModuleDir: ".", Packages: []string{"./b"}}
		entries := greenRecord{}.with(held, now).with(unheld, now).Entries
		if len(entries) != 2 || !slices.Equal(entries[0].Packages, []string{"./a"}) || !slices.Equal(entries[1].Packages, []string{"./b"}) {
			t.Errorf("entries = %+v; want the two entries, neither joined into the other", entries)
		}
	})

	t.Run("a malformed file reads as empty and a write replaces it", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), greenFileName)
		if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if record := readGreen(path); len(record.Entries) != 0 {
			t.Errorf("readGreen(malformed) = %+v; want an empty record", record)
		}
		entry := greenEntry{Fingerprint: "f", Tree: "t", Commit: "c", ModuleDir: ".", Whole: true}
		if err := recordGreen(path, entry, time.Now()); err != nil {
			t.Fatalf("recordGreen() over a malformed file = %v; want nil", err)
		}
		if entries := readGreen(path).Entries; len(entries) != 1 || !entries[0].Whole {
			t.Errorf("readGreen() after the write = %+v; want the one whole entry", entries)
		}
		if record := readGreen(filepath.Join(t.TempDir(), greenFileName)); len(record.Entries) != 0 {
			t.Errorf("readGreen(absent) = %+v; want an empty record", record)
		}
	})
}

func TestGreenRun_WholeBase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// A tier with a nested module may diff only from a commit whose pass was whole in every module,
	// since an older base runs more and a newer one skips code.

	fingerprint := gateslot.TierFingerprint(greenTier(), gateslot.BuildStep{}, nil)
	whole := func(commit, module string) greenEntry {
		return greenEntry{Fingerprint: fingerprint, Commit: commit, ModuleDir: module, Whole: true}
	}
	otherFingerprint := whole("new", "nested")
	otherFingerprint.Fingerprint = "other"
	// "old" is an ancestor of "new", and both are ancestors of HEAD.
	isAncestor := func(commit, of string) bool { return of == "HEAD" || commit == "old" || commit == of }
	nested := map[string][]string{".": {"nested"}}

	tests := []struct {
		name    string
		nested  map[string][]string
		entries []greenEntry
		want    string
	}{
		{"with no nested module the root's whole pass is the base", nil, []greenEntry{whole("new", ".")}, "new"},
		{"the root's whole pass alone gives no base", nested, []greenEntry{whole("new", ".")}, ""},
		{"both modules whole at one commit give it", nested, []greenEntry{whole("new", "."), whole("new", "nested")}, "new"},
		{"the newest commit whole in both modules wins over a newer one whole in the root", nested, []greenEntry{whole("old", "."), whole("new", "."), whole("old", "nested")}, "old"},
		{"a nested entry under another fingerprint gives none", nested, []greenEntry{whole("new", "."), otherFingerprint}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := gateslot.Config{Scoper: "go", Languages: langtable.Shipped()}
			green := &greenRun{root: "/repo", cfg: cfg, nested: tt.nested, record: greenRecord{Entries: tt.entries}}
			got, found := green.wholeBase(greenTier(), nil, isAncestor)
			if got.Commit != tt.want || found != (tt.want != "") {
				t.Errorf("wholeBase() = (%q, %v); want (%q, %v)", got.Commit, found, tt.want, tt.want != "")
			}
		})
	}
}

func TestGreenRecord_NewestWholeAncestor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fingerprint := gateslot.TierFingerprint(greenTier(), gateslot.BuildStep{}, nil)
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	whole := func(commit string, age time.Duration) greenEntry {
		return greenEntry{Fingerprint: fingerprint, Commit: commit, ModuleDir: ".", Whole: true, Written: at.Add(age)}
	}
	with := func(entry greenEntry, change func(*greenEntry)) greenEntry {
		change(&entry)
		return entry
	}
	// everyCommit accepts every commit as an ancestor of HEAD and relates no two commits by history.
	everyCommit := func(commit, of string) bool { return of == "HEAD" }
	// linear accepts the commits as a chain, oldest first, each an ancestor of the next and of HEAD.
	linear := func(chain ...string) func(commit, of string) bool {
		return func(commit, of string) bool {
			if of == "HEAD" {
				return slices.Contains(chain, commit)
			}
			return slices.Index(chain, commit) <= slices.Index(chain, of)
		}
	}

	heldBack := func(e *greenEntry) { e.Held = []string{"TestH"} }
	tests := []struct {
		name       string
		entries    []greenEntry
		held       []string
		isAncestor func(commit, of string) bool
		want       string
	}{
		{"the newest whole-green ancestor by write time among unrelated commits", []greenEntry{whole("old", 0), whole("new", time.Hour), whole("mid", time.Minute)}, nil, everyCommit, "new"},
		{"a commit that is not an ancestor is skipped", []greenEntry{whole("old", 0), whole("new", time.Hour)}, nil, func(commit, of string) bool { return of == "HEAD" && commit == "old" }, "old"},
		{"the newest by history wins over a later write of an older commit", []greenEntry{whole("new", 0), whole("old", time.Hour)}, nil, linear("old", "new"), "new"},
		{"the newest by history wins when the older commit was written first", []greenEntry{whole("old", 0), whole("new", time.Hour)}, nil, linear("old", "new"), "new"},
		{"a narrowed entry is never a base", []greenEntry{with(whole("narrow", time.Hour), func(e *greenEntry) { e.Whole, e.Packages = false, []string{"./a"} })}, nil, everyCommit, ""},
		{"a whole entry under args is never a base", []greenEntry{with(whole("run", time.Hour), func(e *greenEntry) { e.Args = []string{"-run", "X"} })}, nil, everyCommit, ""},
		{"a whole entry under another fingerprint is never a base", []greenEntry{with(whole("changed", time.Hour), func(e *greenEntry) { e.Fingerprint = "other" })}, nil, everyCommit, ""},
		{"a whole entry in another module directory is never a base", []greenEntry{with(whole("nested", time.Hour), func(e *greenEntry) { e.ModuleDir = "nested" })}, nil, everyCommit, ""},
		{"a whole entry that held a test back is a base for a request that holds it back too", []greenEntry{with(whole("held", time.Hour), heldBack)}, []string{"TestH"}, everyCommit, "held"},
		{"a whole entry that held a test back is never a base for a request that runs it", []greenEntry{whole("old", 0), with(whole("held", time.Hour), heldBack)}, nil, everyCommit, "old"},
		{"an empty record holds no base", nil, nil, everyCommit, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := greenRecord{Entries: tt.entries}.newestWholeAncestor(fingerprint, ".", nil, tt.held, false, tt.isAncestor)
			if got.Commit != tt.want || found != (tt.want != "") {
				t.Errorf("newestWholeAncestor() = (%q, %v); want (%q, %v)", got.Commit, found, tt.want, tt.want != "")
			}
		})
	}
}
