// green.go keeps the green records that `lym gate test` carries a passed tier forward with:
// the per-worktree record and the hub's record, which shares passes run on their tree with every worktree of the hub.
// It also plans which targets of a tier the records already hold green.

package gatecli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// greenFileName is the green record's file name in the worktree's gate directory.
const greenFileName = "green.json"

// hubGreenFileName is the hub green record's file name in the hub's gate directory.
// It differs from the worktree record's file name, since the prime worktree's gate directory is the hub's.
const hubGreenFileName = "green-hub.json"

// hubGreenTreesKept is how many trees the hub green record keeps entries of: those written last.
const hubGreenTreesKept = 50

// greenWholeCommitsKept is how many of a tier fingerprint's newest whole-green commits a write keeps.
// The current tree's entries are kept in addition.
// Only whole entries with empty args count, as only they can serve as a diff base.
const greenWholeCommitsKept = 20

// greenCommandBudget bounds the targets a carried-over remainder renders into one command, in bytes.
// A longer remainder runs whole instead, since a shell refuses an overlong command line.
const greenCommandBudget = 6000

// greenEntry is one tier pass the green record holds, run on its tree or carried to it over inert history or formatting.
// It records the tier's fingerprint, the tree and commit it stands for, and the module directory and args it ran with.
// Whole or the package list says which targets passed.
type greenEntry struct {
	// Fingerprint identifies the tier's declaration that passed.
	Fingerprint string `json:"fingerprint"`
	// Tree and Commit are HEAD's tree and commit when the entry was written.
	Tree   string `json:"tree"`
	Commit string `json:"commit"`
	// ModuleDir is the run directory relative to the worktree root, "." for the root.
	ModuleDir string `json:"module_dir"`
	// Args are the words after `--` the tier ran with, the held tests' skip left out.
	Args []string `json:"args"`
	// Held names the `//lym:only` tests the run skipped because its gate key did not name them, sorted.
	// The entry covers only a request that holds back each of them too.
	Held []string `json:"held,omitempty"`
	// Whole means the tier passed over every target it can run.
	Whole bool `json:"whole"`
	// Packages are the module-relative package arguments that passed, when Whole is not set.
	Packages []string `json:"packages,omitempty"`
	// Runs are the log paths of the runs whose passes the entry stands on, sorted,
	// so a call that reuses the entry names them.
	// "" stands for a run that named no log, and an entry with no Runs names none.
	// An entry carried over inert history keeps the runs of the ancestor's entry.
	Runs []string `json:"runs,omitempty"`
	// RanOnTree means a run passed the entry's targets on Tree, or on a tree that the format step turned into Tree;
	// an entry an inert carry writes leaves it unset.
	// A call that needs a pass of its own tree counts only the entries that set it.
	RanOnTree bool      `json:"ran_on_tree,omitempty"`
	Written   time.Time `json:"written"`
}

// reusedRuns returns the logs a call that reuses e names, "" alone when e names none.
func (e greenEntry) reusedRuns() []string {
	if len(e.Runs) == 0 {
		return []string{""}
	}
	return e.Runs
}

// packagesOf returns the sorted union of the packages the entries passed.
func packagesOf(entries []greenEntry) []string {
	var packages []string
	for _, entry := range entries {
		packages = unionSorted(packages, entry.Packages)
	}
	return packages
}

// runsCovering returns the logs of the runs behind each entry that passed at least one of packages.
// A log that several entries name, as the worktree's and the hub's record both do for one pass, is listed once.
func runsCovering(entries []greenEntry, packages []string) []string {
	var runs []string
	for _, entry := range entries {
		if !slices.ContainsFunc(entry.Packages, func(pkg string) bool { return slices.Contains(packages, pkg) }) {
			continue
		}
		for _, run := range entry.reusedRuns() {
			if !slices.Contains(runs, run) {
				runs = append(runs, run)
			}
		}
	}
	return runs
}

// greenRecord is the content of green.json.
type greenRecord struct {
	Entries []greenEntry `json:"entries"`
}

// tierFingerprint hashes tier's declaration without its parallel, timeouts and slots.
// A changed command, env, targets, counter, results, filter or carry setting therefore never carries a pass over.
// build is hashed only for a tier with shared_build, and inert only when non-empty.
// Optional keys are hashed only at a non-default value, so a tier that sets none of them keeps its fingerprint.
func tierFingerprint(tier gateslot.Tier, build gateslot.BuildStep, inert []string) string {
	declaration := struct {
		About       string
		Command     string
		Dir         string
		Env         map[string]string
		AllTargets  string
		Counter     string
		Covers      []int
		PrebuiltLym bool
		Manual      bool
		Results     string              `json:",omitempty"`
		Filter      string              `json:",omitempty"`
		SharedBuild bool                `json:",omitempty"`
		NoCarry     bool                `json:",omitempty"`
		Build       *gateslot.BuildStep `json:",omitempty"`
		Inert       []string            `json:",omitempty"`
	}{
		About: tier.About, Command: tier.Command, Dir: tier.Dir, Env: tier.Env, AllTargets: tier.AllTargets, Counter: tier.Counter, Covers: tier.Covers, PrebuiltLym: tier.PrebuiltLym, Manual: tier.Manual,
		Results: tier.Results, Filter: tier.Filter, SharedBuild: tier.SharedBuild, NoCarry: tier.NoCarry, Inert: inert,
	}
	if tier.SharedBuild {
		declaration.Build = &build
	}
	data, err := json.Marshal(declaration)
	if err != nil {
		panic(fmt.Sprintf("gate test: encode a tier declaration: %v", err))
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// readGreen reads the green record at path.
// An absent, unreadable or malformed file reads as an empty record, which only costs a re-run,
// and a failure other than an absent file is logged.
func readGreen(path string) greenRecord {
	record, _, err := state.ReadJSON[greenRecord](path, path+".lock")
	if err != nil {
		logger.Warn("gate test: could not read the green record; running as if it held nothing", "path", path, "cause", err)
		return greenRecord{}
	}
	return record
}

// recordGreen adds entry, stamped now, to the green record at path under the record's lock.
// A same-key whole entry replaces the key's entries and a same-key package entry joins the key's packages and runs;
// a package entry run on the tree is kept beside a same-key whole entry that no run on the tree passed.
// A write drops the entries of other trees, except the whole entries with empty args of the newest commits.
// Each fingerprint keeps at most greenWholeCommitsKept of those commits.
// A malformed file is replaced by a record holding entry alone.
func recordGreen(path string, entry greenEntry, now time.Time) error {
	return updateGreen(path, func(current greenRecord) greenRecord { return current.with(entry, now) })
}

// recordHubGreen adds entry, stamped now, to the hub green record at path under the record's lock.
// A same-key whole entry replaces the key's entries and a same-key package entry joins the key's packages and runs;
// a package entry run on the tree is kept beside a same-key whole entry that no run on the tree passed.
// A write keeps only the entries of the trees written last, up to the hub record's limit, entry's own among them.
// A malformed file is replaced by a record holding entry alone.
func recordHubGreen(path string, entry greenEntry, now time.Time) error {
	return updateGreen(path, func(current greenRecord) greenRecord { return current.withOnHub(entry, now) })
}

// updateGreen rewrites the green record at path to what change makes of it, under the record's lock.
// A malformed file is replaced by what change makes of an empty record.
func updateGreen(path string, change func(greenRecord) greenRecord) error {
	update := func(current greenRecord, _ bool) (greenRecord, error) {
		return change(current), nil
	}
	err := state.UpdateJSON(path, path+".lock", update)
	if errors.Is(err, state.ErrDecode) {
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return fmt.Errorf("replace a malformed green record: %w", removeErr)
		}
		err = state.UpdateJSON(path, path+".lock", update)
	}
	return err
}

// joined returns r's entries with entry added.
// A same-key whole entry replaces the key's entries and a same-key package entry joins the key's packages and runs.
// added is false when a same-key whole entry already covers entry, which then changes nothing.
func (r greenRecord) joined(entry greenEntry) (entries []greenEntry, added bool) {
	sameKey := func(other greenEntry) bool {
		return other.Fingerprint == entry.Fingerprint && other.Tree == entry.Tree && other.ModuleDir == entry.ModuleDir && slices.Equal(other.Args, entry.Args) && slices.Equal(other.Held, entry.Held)
	}
	for _, held := range r.Entries {
		switch {
		case !sameKey(held):
			entries = append(entries, held)
		case held.Whole && !held.RanOnTree && entry.RanOnTree && !entry.Whole:
			// A call that needs a pass of this tree skips the held entry, so the packages run here are kept too.
			entries = append(entries, held)
		case held.Whole && !entry.Whole:
			// A whole entry already covers every package the new one names.
			return nil, false
		case !held.Whole && !entry.Whole:
			entry.Packages = unionSorted(entry.Packages, held.Packages)
			entry.Runs = unionSorted(entry.Runs, held.Runs)
		}
	}
	return append(entries, entry), true
}

// withOnHub returns r with entry added, keeping the entries of the trees written last, up to the hub record's limit.
func (r greenRecord) withOnHub(entry greenEntry, now time.Time) greenRecord {
	entry.Written = now
	entries, added := r.joined(entry)
	if !added {
		return r
	}
	newest := slices.Clone(entries)
	sort.SliceStable(newest, func(i, j int) bool { return newest[i].Written.After(newest[j].Written) })
	kept := map[string]bool{}
	for _, held := range newest {
		if len(kept) == hubGreenTreesKept && !kept[held.Tree] {
			break
		}
		kept[held.Tree] = true
	}
	return greenRecord{Entries: slices.DeleteFunc(entries, func(held greenEntry) bool { return !kept[held.Tree] })}
}

// onTree returns the entries of r that stand for tree.
func (r greenRecord) onTree(tree string) []greenEntry {
	return slices.DeleteFunc(slices.Clone(r.Entries), func(held greenEntry) bool { return held.Tree != tree })
}

// with returns r with entry added and the entries pruned.
func (r greenRecord) with(entry greenEntry, now time.Time) greenRecord {
	entry.Written = now
	entries, added := r.joined(entry)
	if !added {
		return r
	}

	type wholeCommit struct{ fingerprint, commit string }
	newest := slices.Clone(entries)
	sort.SliceStable(newest, func(i, j int) bool { return newest[i].Written.After(newest[j].Written) })
	kept := map[wholeCommit]bool{}
	perFingerprint := map[string]int{}
	for _, held := range newest {
		key := wholeCommit{held.Fingerprint, held.Commit}
		if !held.Whole || len(held.Args) > 0 || kept[key] || perFingerprint[held.Fingerprint] >= greenWholeCommitsKept {
			continue
		}
		kept[key] = true
		perFingerprint[held.Fingerprint]++
	}
	pruned := entries[:0]
	for _, held := range entries {
		if held.Tree == entry.Tree || (held.Whole && len(held.Args) == 0 && kept[wholeCommit{held.Fingerprint, held.Commit}]) {
			pruned = append(pruned, held)
		}
	}
	return greenRecord{Entries: pruned}
}

// covered returns what the record holds green for the tier of fingerprint on tree, in moduleDir, under args:
// the entry that passed over every target, else nil and the matching entries that passed some packages.
// An entry with empty args matches a request with empty args, the guard step's own -run filter and the watch skip;
// an entry with any other args matches only exactly.
// An entry matches only when the request's held tests, heldTests, include every test the entry held back.
// With exactTree, only an entry that a run on tree passed counts.
func (r greenRecord) covered(fingerprint, tree, moduleDir string, args, heldTests []string, exactTree bool) (whole *greenEntry, parts []greenEntry) {
	for i, held := range r.Entries {
		if held.Fingerprint != fingerprint || held.Tree != tree || held.ModuleDir != moduleDir || !argsMatch(held.Args, args) || !heldWithin(held.Held, heldTests) {
			continue
		}
		if exactTree && !held.RanOnTree {
			continue
		}
		if held.Whole {
			return &r.Entries[i], nil
		}
		parts = append(parts, held)
	}
	return nil, parts
}

// newestWholeAncestor returns the newest whole-green entry for the tier of fingerprint in moduleDir.
// Its commit must be an ancestor of HEAD; the boolean reports whether there is one.
// isAncestor reports whether its first commit is an ancestor of its second, which may be "HEAD".
// Newest is by history: a commit that another accepted commit descends from loses to it.
// Only commits unrelated by history compare by write time.
// Only an entry that ran with empty args counts:
// a whole pass under `-- -run X` covers less than the tier, and a package entry covers only part of it.
// Nor does an entry that held back a test heldTests does not hold back, which the request runs.
// With ranOnTreeOnly, only an entry that a run passed on its tree counts.
func (r greenRecord) newestWholeAncestor(fingerprint, moduleDir string, heldTests []string, ranOnTreeOnly bool, isAncestor func(commit, of string) bool) (greenEntry, bool) {
	var newest greenEntry
	found := false
	for _, held := range r.Entries {
		if !held.Whole || held.Fingerprint != fingerprint || held.ModuleDir != moduleDir || len(held.Args) > 0 || !heldWithin(held.Held, heldTests) {
			continue
		}
		if ranOnTreeOnly && !held.RanOnTree {
			continue
		}
		if !isAncestor(held.Commit, "HEAD") {
			continue
		}
		switch {
		case !found, isAncestor(newest.Commit, held.Commit):
			newest, found = held, true
		case isAncestor(held.Commit, newest.Commit):
		case !held.Written.Before(newest.Written):
			newest = held
		}
	}
	return newest, found
}

// argsMatch reports whether an entry that ran with entryArgs covers a request with requestArgs.
func argsMatch(entryArgs, requestArgs []string) bool {
	if len(entryArgs) == 0 {
		return len(requestArgs) == 0 || isGuardRunFilter(requestArgs) || isWatchSkip(requestArgs)
	}
	return slices.Equal(entryArgs, requestArgs)
}

// heldWithin reports whether every test of entryHeld is in requestHeld, so the entry skipped no test the request runs.
func heldWithin(entryHeld, requestHeld []string) bool {
	return !slices.ContainsFunc(entryHeld, func(name string) bool { return !slices.Contains(requestHeld, name) })
}

// isGuardRunFilter reports whether args are exactly the -run filter the guard step builds over its guard test names.
func isGuardRunFilter(args []string) bool {
	return len(args) == 2 && args[0] == "-run" && strings.HasPrefix(args[1], "^(") && strings.HasSuffix(args[1], ")$")
}

// isWatchSkip reports whether args are exactly the -skip filter a narrowed tier gets over its unwatched tests.
// A pass with empty args ran those tests too, so it covers such a run.
func isWatchSkip(args []string) bool {
	return len(args) == 2 && args[0] == "-skip" && strings.HasPrefix(args[1], "^(") && strings.HasSuffix(args[1], ")$")
}

// unionSorted returns the sorted union of a and b without repeats.
func unionSorted(a, b []string) []string {
	merged := slices.Concat(a, b)
	sort.Strings(merged)
	return slices.Compact(merged)
}

// greenRun is one call's use of the green records: the clean tree it started on and the record read for it.
// The record read holds the worktree's entries and the hub record's entries for that tree.
// A call on a dirty tree, or one whose HEAD cannot be read, holds none.
type greenRun struct {
	path string
	// hubPath is the hub green record, which every worktree of the hub reads and adds its passes to;
	// empty for a call outside a hub.
	hubPath  string
	root     string
	tree     string
	commit   string
	record   greenRecord
	goBinary string
	// cfg is the call's gate config.
	// A tier's build step and gate.inert_paths join its fingerprint, and gate.inert_paths decide an inert carry.
	cfg gateslot.Config
	// noReuse is set for a call whose gate key sets `gate.gates.<key>.reuse` to false:
	// it carries nothing, yet still records its passes.
	noReuse bool
	// exactTreeOnly is set for a call of Finalize's gate key.
	// On its own tree it reuses only entries marked as run on the tree, or on a tree the format step turned into it.
	// It carries over inert-only history only from an ancestor's entry that a run passed on the ancestor's tree.
	// It takes no green ancestor as its diff base.
	exactTreeOnly bool
	// nested maps a tier's dir to the worktree-relative directories of the modules nested in its module.
	// The tier covers those modules beside its own.
	nested map[string][]string
	// sameTests are the trees whose passes stand for tree:
	// those the format step turned into it, and those a tier of the call was carried from over an inert-only diff.
	sameTests []string
}

// allTargetsOf returns the targets a whole run of tier makes in the module of key.
// The boolean reports whether tier covers that module: its own, or one nested in it.
func (g *greenRun) allTargetsOf(tier gateslot.Tier, key string) ([]string, bool) {
	switch {
	case key == moduleKey(g.root, tier.Dir):
		return strings.Fields(tier.AllTargets), true
	case slices.Contains(g.nestedOf(tier), key):
		return []string{nestedAllTargets}, true
	}
	return nil, false
}

// ranAllTargets reports whether invocations, taken together, run exactly a whole run's targets in the module of key.
// It is false for a module tier does not cover, and when an invocation there is partial.
func (g *greenRun) ranAllTargets(tier gateslot.Tier, invocations []invocation, key string) bool {
	allTargets, covered := g.allTargetsOf(tier, key)
	if !covered {
		return false
	}
	var ran []string
	for _, inv := range invocations {
		if moduleKey(g.root, inv.dir) != key {
			continue
		}
		if inv.partial {
			return false
		}
		ran = append(ran, inv.targets...)
	}
	return slices.Equal(ran, allTargets)
}

// wholeBase returns the newest whole entry of tier's own module that a computed scope may diff from.
// Its commit is an ancestor of HEAD.
// The commit also holds a whole entry for every nested module tier covers.
// Each of those entries has the same fingerprint, empty args and held tests within heldTests.
// A tier whose command takes no targets covers no nested module.
// The boolean reports whether there is such an entry.
func (g *greenRun) wholeBase(tier gateslot.Tier, heldTests []string, isAncestor func(commit, of string) bool) (greenEntry, bool) {
	fingerprint := g.fingerprint(tier)
	var nested []string
	if gateslot.HoldsTargets(tier.Command) {
		nested = g.nestedOf(tier)
	}
	wholeAt := func(commit, key string) bool {
		return slices.ContainsFunc(g.record.Entries, func(held greenEntry) bool {
			return held.Whole && held.Fingerprint == fingerprint && held.Commit == commit && held.ModuleDir == key && len(held.Args) == 0 && heldWithin(held.Held, heldTests)
		})
	}
	covering := greenRecord{Entries: slices.DeleteFunc(slices.Clone(g.record.Entries), func(held greenEntry) bool {
		return slices.ContainsFunc(nested, func(key string) bool { return !wholeAt(held.Commit, key) })
	})}
	return covering.newestWholeAncestor(fingerprint, moduleKey(g.root, tier.Dir), heldTests, false, isAncestor)
}

// fingerprint returns the fingerprint a pass of tier is recorded and looked up under.
func (g *greenRun) fingerprint(tier gateslot.Tier) string {
	return tierFingerprint(tier, g.cfg.BuildOf(tier), g.cfg.InertPaths)
}

// carriesPackages reports whether a package entry of tier carries its packages, which Go's extras decide.
func (g *greenRun) carriesPackages(tier gateslot.Tier) bool {
	return g.cfg.TakesGoExtras(tier)
}

// nestedOf returns the worktree-relative directories of the modules nested in tier's module that it covers.
// A tier Go's extras do not act on covers none.
func (g *greenRun) nestedOf(tier gateslot.Tier) []string {
	if !g.cfg.TakesGoExtras(tier) {
		return nil
	}
	return g.nested[tier.Dir]
}

// reuses reports whether run may be carried on an earlier pass.
// A tier whose `gate.tiers.<tier>.carry` is false never is, nor any tier of a call whose gate key opts out.
// Neither is a manual tier or the billed tier: such a tier runs only when named, so a call that names it wants it run.
func (g *greenRun) reuses(run tierRun) bool {
	return gatecore.Reuses(gatecore.ReuseFacts{NoReuse: g.noReuse, Tier: tierDeclaration(run.number, run.tier)})
}

// openGreen reads the green record for a call that starts on start when its worktree is clean.
// The record is the worktree's own in gateDir, joined by the hub record's entries for start's tree in hubGateDir.
// An empty hubGateDir, for a call outside a hub, reads and writes no hub record.
// It returns nil when the worktree is dirty, so the call runs every tier.
// gate is the call's gate key, empty for a call with manual flags.
// A key that sets `gate.gates.<key>.reuse` to false carries nothing.
// Finalize's gate key carries only a pass that ran on its tree or on a tree the format step turned into it.
// It also carries a pass that ran on an ancestor whose diff to its tree is inert-only.
// An entry of a tree the formatted-trees record in gateDir names as formatted into start's tree is carried to it.
func openGreen(gateDir, hubGateDir string, start startTree, goBinary string, cfg gateslot.Config, gate string) *greenRun {
	opening := gatecore.OpenGreen(gatecore.OpenFacts{
		Dirty: len(start.dirty) > 0, InHub: hubGateDir != "", GateKeySet: gate != "", KeyReuses: cfg.Gates[gate].Reuses(), FinalizeKey: gate == gateslot.FinalizeGateKey,
	})
	if !opening.Open {
		logger.Info("gate test: the worktree is dirty, so the green record is neither read nor written", "paths", len(start.dirty))
		return nil
	}
	recordPath := filepath.Join(gateDir, greenFileName)
	record := readGreen(recordPath)
	formatted := sourceformat.TreesFormattedInto(gateDir, start.tree)
	record.Entries = append(record.Entries, formattedCarries(record, formatted, start)...)
	var hubPath string
	if opening.ReadsHub {
		hubPath = filepath.Join(hubGateDir, hubGreenFileName)
		record.Entries = append(record.Entries, readGreen(hubPath).onTree(start.tree)...)
	}
	return &greenRun{
		path: recordPath, hubPath: hubPath, root: start.root, tree: start.tree, commit: start.commit, record: record, goBinary: goBinary, cfg: cfg,
		noReuse: opening.NoReuse, exactTreeOnly: opening.ExactTreeOnly, sameTests: formatted,
	}
}

// formattedCarries returns a copy, for start's tree and commit, of each entry of record that stands for a tree in from.
// The format step alone made start's tree from each tree in from, and it keeps behaviour, so the pass still holds.
// A copy keeps whether a run passed on the tree it copies from, and none is written to a record.
func formattedCarries(record greenRecord, from []string, start startTree) []greenEntry {
	var carried []greenEntry
	for _, tree := range from {
		for _, held := range record.onTree(tree) {
			held.Tree, held.Commit = start.tree, start.commit
			carried = append(carried, held)
		}
	}
	return carried
}

// hubGateDirOf returns the gate directory of location's hub for a call in a hub, and empty for any other call.
func hubGateDirOf(location *lymcwd.Location, inHub bool) string {
	if !inHub {
		return ""
	}
	return hubgeom.GateDir(location)
}

// headIdentity returns HEAD's tree and commit in root.
func headIdentity(root string) (tree, commit string, err error) {
	out, err := gitexec.Run([]string{"rev-parse", "HEAD^{tree}", "HEAD"}, root)
	if err != nil {
		return "", "", err
	}
	lines := strings.Fields(out)
	if len(lines) != 2 {
		return "", "", fmt.Errorf("git rev-parse HEAD^{tree} HEAD printed %q; want a tree and a commit", out)
	}
	return lines[0], lines[1], nil
}

// moduleKey returns dir, resolved against root, as the slash path relative to root that entries name their module by.
func moduleKey(root, dir string) string {
	absolute := resolveRunDir(root, dir)
	relative, err := filepath.Rel(root, absolute)
	if err != nil {
		return filepath.ToSlash(absolute)
	}
	return filepath.ToSlash(relative)
}

// greenPlan is what a green record leaves a tier run to do.
type greenPlan struct {
	// invocations are the invocations still to run; none means the whole run is carried.
	invocations []invocation
	// carried maps a module key to the packages of its invocation the record held green.
	carried map[string][]string
	// inertCarried lists the modules an ancestor's whole entry carries over an inert-only diff; each needs a whole entry.
	inertCarried []inertCarry
	// carriedRuns maps a module key of carried to the log paths of the passes that held its packages green.
	carriedRuns map[string][]string
	// reusedFrom lists the logs of the earlier passes that carry an invocation whole or in part, in invocation order.
	// A run that named no log adds "".
	reusedFrom []string
}

// inertCarry is a module an ancestor's whole entry carries over an inert-only diff.
// It holds the tree that entry stands for and the log paths of the runs it stands on.
type inertCarry struct {
	key  string
	tree string
	runs []string
}

// subtract returns what run has left to do once what the record holds green for the current tree is taken out.
// A whole entry drops every invocation of its module, and reusedFrom names its runs once.
// A call of Finalize's gate key counts only the entries a run on the current tree passed.
// Under the go scoper, a package entry drops the packages it names from the invocation's targets.
// The whole invocation stays when its remaining targets exceed the command budget in bytes,
// or when its packages cannot be listed.
// A run that may not reuse an earlier pass keeps every invocation.
// Under gate.inert_paths, a whole invocation the record holds nothing for is carried
// when an ancestor's whole entry stands for it over an inert-only diff, and inertCarried then lists its module.
// A call of Finalize's gate key takes such an entry only when a run passed on the ancestor's tree.
func (g *greenRun) subtract(ctx context.Context, run tierRun, env []string) greenPlan {
	plan := greenPlan{carried: map[string][]string{}, carriedRuns: map[string][]string{}}
	if !g.reuses(run) {
		plan.invocations = run.invocations
		return plan
	}
	fingerprint := g.fingerprint(run.tier)
	hasTargets := gateslot.HoldsTargets(run.tier.Command)
	carriedWhole := map[string]bool{}
	for _, inv := range run.invocations {
		key := moduleKey(g.root, inv.dir)
		if carriedWhole[key] {
			continue
		}
		whole, parts := g.record.covered(fingerprint, g.tree, key, run.greenArgs(), run.held, g.exactTreeOnly)
		if whole != nil {
			carriedWhole[key] = true
			plan.reusedFrom = append(plan.reusedFrom, whole.reusedRuns()...)
			continue
		}
		packages := packagesOf(parts)
		if len(packages) == 0 {
			if base, found := g.carriesOverInert(ctx, run, inv, key, fingerprint); found {
				carriedWhole[key] = true
				plan.inertCarried = append(plan.inertCarried, inertCarry{key: key, tree: base.Tree, runs: base.Runs})
				plan.reusedFrom = append(plan.reusedFrom, base.reusedRuns()...)
				continue
			}
		}
		if len(packages) == 0 || !g.carriesPackages(run.tier) || !hasTargets || len(inv.targets) == 0 {
			plan.invocations = append(plan.invocations, inv)
			continue
		}
		listed, err := expandPackages(ctx, g.goBinary, resolveRunDir(g.root, inv.dir), run.tier, inv.targets, env)
		if err != nil {
			logger.Warn("gate test: could not list the packages to subtract the green record from; running the whole invocation", "dir", inv.dir, "cause", err)
			plan.invocations = append(plan.invocations, inv)
			continue
		}
		remainder := subtractPackages(listed, packages)
		switch {
		case len(remainder) == len(listed):
			plan.invocations = append(plan.invocations, inv)
		case len(remainder) == 0:
			plan.reusedFrom = append(plan.reusedFrom, runsCovering(parts, listed)...)
		case len(strings.Join(remainder, " ")) > greenCommandBudget:
			plan.invocations = append(plan.invocations, inv)
		default:
			plan.carried[key] = slices.DeleteFunc(slices.Clone(listed), func(pkg string) bool { return slices.Contains(remainder, pkg) })
			plan.carriedRuns[key] = runsCovering(parts, plan.carried[key])
			plan.reusedFrom = append(plan.reusedFrom, plan.carriedRuns[key]...)
			inv.targets = remainder
			plan.invocations = append(plan.invocations, inv)
		}
	}
	return plan
}

// carriesOverInert returns the ancestor's entry that carries the invocation inv of run over an inert-only diff.
// The boolean reports whether there is one.
// An entry that carries inv carries every invocation of run in inv's module.
// The record must hold a whole entry under the same fingerprint, empty args and module key from an ancestor.
// That ancestor's diff to the working tree must be inert.
// Only a tier's own run qualifies whose invocations in the module together run every target of a whole run there:
// not the guard or vet step, not a run with args, not a partial invocation.
// A hub with no gate.inert_paths carries nothing this way.
// A call of Finalize's gate key never takes an entry a carry wrote.
// It takes only an ancestor's entry that a run passed on the ancestor's tree.
// So the gate that lands a change stands on a run whose tree differs from its own by inert files alone.
func (g *greenRun) carriesOverInert(ctx context.Context, run tierRun, inv invocation, key, fingerprint string) (greenEntry, bool) {
	_, covered := g.allTargetsOf(run.tier, key)
	if !gatecore.CarriesOverInert(gatecore.InertCarryFacts{
		InertConfigured: len(g.cfg.InertPaths) > 0, HasArgs: len(run.greenArgs()) > 0,
		GuardStep: run.guardStep, VetStep: run.vetStep, Partial: inv.partial,
		HoldsTargets: gateslot.HoldsTargets(run.tier.Command), InTierModule: covered,
		RanAllTargets: g.ranAllTargets(run.tier, run.invocations, key),
	}) {
		return greenEntry{}, false
	}
	isAncestor := func(commit, of string) bool {
		held, err := gitrepo.New(g.root).IsAncestor(commit, of)
		return err == nil && held
	}
	base, found := g.record.newestWholeAncestor(fingerprint, key, run.held, g.exactTreeOnly, isAncestor)
	if !found || !allInertSince(ctx, g.cfg, g.root, base.Commit) {
		return greenEntry{}, false
	}
	return base, true
}

// recordInertCarried writes a whole entry for the current tree for each module plan carried over an inert-only diff.
// A later gate then carries each one directly, naming the ancestor's runs.
// No entry is marked as run on the current tree, since no run passed on it.
// It adds the tree each module was carried from to the trees whose passes stand for the current one.
// A failed write is logged and decides nothing.
func (g *greenRun) recordInertCarried(run tierRun, plan greenPlan, now time.Time) {
	fingerprint := g.fingerprint(run.tier)
	for _, carried := range plan.inertCarried {
		g.sameTests = append(g.sameTests, carried.tree)
		entry := greenEntry{Fingerprint: fingerprint, Tree: g.tree, Commit: g.commit, ModuleDir: carried.key, Held: run.held, Whole: true, Runs: carried.runs}
		if err := recordGreen(g.path, entry, now); err != nil {
			logger.Warn("gate test: could not write the green record", "tier", tierName(run.number), "cause", err)
		}
	}
}

// carriedLine returns the stderr line a carried run prints.
// The line says the run ran no test and names the earlier passes it reuses by their logs.
// It names --no-carry as the way to run its tests again.
// A pass whose entry names no log is named as such.
func carriedLine(label string, logs []string) string {
	named := make([]string, 0, len(logs))
	for _, log := range logs {
		if log == "" {
			log = "an earlier run whose log the record does not name"
		}
		if !slices.Contains(named, log) {
			named = append(named, log)
		}
	}
	reused := "the earlier pass of this tree"
	if len(named) > 0 {
		reused += ", run " + strings.Join(named, ", ")
	}
	return fmt.Sprintf("gate test: %s is carried, so it ran no test: it reuses %s; way forward: to run its tests again, re-run the same command with --%s",
		label, reused, gateslot.NoCarryFlag)
}

// subtractPackages returns the packages of listed that green does not name, in listed's order.
func subtractPackages(listed, green []string) []string {
	return slices.DeleteFunc(slices.Clone(listed), func(pkg string) bool { return slices.Contains(green, pkg) })
}

// stillOnTree reports whether the worktree still holds the clean tree the call started on.
// A pass needs this before it is recorded.
// Bound: an uncommitted edit made and undone before this read is not seen.
func (g *greenRun) stillOnTree() bool {
	tree, _, headErr := headIdentity(g.root)
	dirty, dirtyErr := verifytree.DirtyPaths(g.root)
	return gatecore.StillOnTree(g.tree, tree, headErr != nil || dirtyErr != nil, len(dirty) > 0)
}

// recordPass records the invocations of run that just passed, when the worktree still holds the call's start tree.
// Each entry goes to the worktree's record and, for a call in a hub, to the hub's record.
// Each entry names the pass's log path, log, which is "" for a pass that wrote none.
// The carried packages that plan names count toward a whole entry, which then also names the runs that passed them.
// A module is recorded whole when the invocations in it together ran every target a whole run of the tier makes there.
// It is also recorded whole when the packages an invocation ran and the carried ones cover those targets.
// Otherwise, under the go scoper, it records the packages it ran.
// A partial invocation, one narrowed to a selected project and its classes, is never recorded.
// A filtered pass therefore never stands in for a whole run.
// A tier with carry: false records nothing.
// A failed write is logged and decides nothing.
func (g *greenRun) recordPass(ctx context.Context, run tierRun, ran []invocation, plan greenPlan, env []string, log string, now time.Time) {
	if !g.stillOnTree() {
		logger.Info("gate test: the tree changed during the run, so the pass is not recorded", "tier", tierName(run.number))
		return
	}
	fingerprint := g.fingerprint(run.tier)
	for _, inv := range ran {
		key := moduleKey(g.root, inv.dir)
		entry := greenEntry{Fingerprint: fingerprint, Tree: g.tree, Commit: g.commit, ModuleDir: key, Args: run.greenArgs(), Held: run.held, Runs: []string{log}, RanOnTree: true}
		_, covered := g.allTargetsOf(run.tier, key)
		pass := gatecore.EntryForPass(gatecore.EntryFacts{
			NoCarry: run.tier.NoCarry, Partial: inv.partial, GuardStep: run.guardStep, HoldsTargets: gateslot.HoldsTargets(run.tier.Command),
			CarriedPackages: len(plan.carried[key]), RanAllTargets: g.ranAllTargets(run.tier, ran, key),
			InTierModule: covered, ScoperGo: g.carriesPackages(run.tier),
		})
		switch pass.Kind {
		case gatecore.EntrySkipped:
			continue
		case gatecore.EntryGuardPackages:
			entry.Packages = inv.targets
		case gatecore.EntryWhole:
			entry.Whole = true
		case gatecore.EntryListedPackages:
			packages, err := expandPackages(ctx, g.goBinary, resolveRunDir(g.root, inv.dir), run.tier, inv.targets, env)
			if err != nil {
				logger.Warn("gate test: could not list the packages that passed; the pass is not recorded", "tier", tierName(run.number), "cause", err)
				continue
			}
			entry.Packages = packages
			if pass.CheckWhole {
				entry.Whole = g.coversAllTargets(ctx, run.tier, key, unionSorted(packages, plan.carried[key]), env)
			}
		}
		if entry.Whole {
			entry.Packages = nil
			entry.Runs = unionSorted(entry.Runs, plan.carriedRuns[key])
		}
		if err := recordGreen(g.path, entry, now); err != nil {
			logger.Warn("gate test: could not write the green record", "tier", tierName(run.number), "cause", err)
		}
		if g.hubPath == "" {
			continue
		}
		if err := recordHubGreen(g.hubPath, entry, now); err != nil {
			logger.Warn("gate test: could not write the hub green record", "tier", tierName(run.number), "cause", err)
		}
	}
}

// coversAllTargets reports whether packages hold every package that a whole run of tier in the module of key expands to.
// It reports false for a module tier does not cover.
func (g *greenRun) coversAllTargets(ctx context.Context, tier gateslot.Tier, key string, packages []string, env []string) bool {
	targets, covered := g.allTargetsOf(tier, key)
	if !covered {
		return false
	}
	all, err := expandPackages(ctx, g.goBinary, resolveRunDir(g.root, key), tier, targets, env)
	if err != nil || len(all) == 0 {
		return false
	}
	return len(subtractPackages(all, packages)) == 0
}

// buildTagsPattern finds the build tags a tier's command compiles with.
var buildTagsPattern = regexp.MustCompile(`-tags[= ]+"?([A-Za-z0-9_,!.-]+)"?`)

// expandPackages returns the targets as sorted, unique, module-relative package arguments of the module at moduleDir.
// A target with no `...` is only cleaned;
// a pattern is listed with goBinary's `go list`, at a low CPU priority, under the build tags the tier's command names.
// The listing runs under `GOTOOLCHAIN=local` with `-mod=readonly` appended to its GOFLAGS.
func expandPackages(ctx context.Context, goBinary, moduleDir string, tier gateslot.Tier, targets []string, env []string) ([]string, error) {
	if !slices.ContainsFunc(targets, func(target string) bool { return strings.Contains(target, "...") }) {
		packages := make([]string, len(targets))
		for i, target := range targets {
			packages[i] = normalizePackage(target)
		}
		return unionSorted(packages, nil), nil
	}

	args := []string{"list"}
	if match := buildTagsPattern.FindStringSubmatch(tier.Command); match != nil {
		args = append(args, "-tags", match[1])
	}
	args = append(args, "-f", "{{.Dir}}")
	args = append(args, targets...)
	cmd := exec.CommandContext(ctx, goBinary, args...)
	cmd.Dir = moduleDir
	cmd.Env = gocmdenv.LocalReadOnly(slices.Concat(env, renderTierEnv(tier)))
	proc.ConfigureGroupKill(cmd, func(pid int, groupErr error) {
		logger.Info("gate test: killed the process group of go list", "pid", pid, "error", groupErr)
	})
	var out bytes.Buffer
	cmd.Stdout = &out
	logger.Info("gate test: spawning go list", "dir", moduleDir, "targets", strings.Join(targets, " "))
	if err := gaterun.RunAtLowPriority(cmd); err != nil {
		return nil, fmt.Errorf("go list %s in %s: %w", strings.Join(targets, " "), moduleDir, err)
	}
	var packages []string
	for _, listed := range strings.Fields(out.String()) {
		relative, err := filepath.Rel(moduleDir, listed)
		if err != nil {
			return nil, fmt.Errorf("package directory %s outside %s: %w", listed, moduleDir, err)
		}
		packages = append(packages, normalizePackage("./"+filepath.ToSlash(relative)))
	}
	return unionSorted(packages, nil), nil
}

// normalizePackage returns a relative package argument as "./<dir>" cleaned, or "." for the module root;
// any other argument is returned unchanged.
func normalizePackage(target string) string {
	if !strings.HasPrefix(target, ".") {
		return target
	}
	cleaned := path.Clean(target)
	if cleaned == "." {
		return "."
	}
	return "./" + cleaned
}
