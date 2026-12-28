// Package main measures the repo's Go test packages in one of two modes, and a call names exactly one:
// -resources prints what each package costs, and -redundancy reports the tests whose coverage other tests repeat.
//
// Both modes set LYM_TEST_TIER from the tags: tier1 alone runs none of tier0's tests,
// and a run that wants several tiers names every tag.
// The tags must name one range of tiers, such as tier0,tier1,tier2, and tags that name no tier are refused.
// -full means -tags tier1.
//
// The -resources mode prints a per-package resource table:
//
//	go run ./cmd/testtiming -resources [-pkg ./internal/x,./internal/y] [-tags t | -full]
//
// It runs the selected packages one at a time, each as its own `go test -json -count=1` child over one package.
// In a hub, each child runs inside the one gate slot the run holds; elsewhere it runs under the CPU count.
// Each mode holds one slot for its whole run in a hub.
// It measures outside `lym gate test`, since its modes measure what a tier run hides.
// -pkg takes comma-separated package patterns and defaults to every package;
// -tags and -full pick the tier, tier0 when neither is given.
// The columns are PACKAGE, WALL (child start to exit), CPU, PEAK_MEM, PROCS and LEFTOVER, plus a FAIL mark.
// CPU and PEAK_MEM come from the child's cgroup when `systemd-run --user --scope` works.
// Otherwise they come from the child's rusage.
// There PEAK_MEM is the largest single process's max RSS, and the row carries a rusage mark.
// PROCS is the delta of the `processes` line of /proc/stat across the child,
// so it is system-wide and blank where /proc/stat is unreadable.
// LEFTOVER counts the processes still carrying the package's marker after the child exited;
// the marker is an environment variable every descendant of the child inherits.
// A trailing list names each as `pid argv`.
// GIT_FIXTURE and GIT_CODE count the git processes the package ran, split on the fixture marker `LYM_FIXTURE_GIT`:
// git that a fixture spawn or a hub build started carries it, and all other git is code under test.
// A second table after the first lists the processes by subcommand with total, fixture and code counts.
// The split is exact for a serial package and approximate where a hub build overlaps other tests of the same package,
// so a before-to-after comparison reads the total.
// The table ends with the one-minute load average at start and at end,
// so a report reads "quiet machine" as a precondition.
// The measurements are Linux-first.
// Elsewhere the cgroup and /proc readings are absent, and the columns that need them stay blank.
//
// The -redundancy mode writes a coverage report:
//
//	go run ./cmd/testtiming -redundancy [-new] [-pkg ./internal/x,./internal/y] [-out report.md] [-tags t]
//
// -pkg takes comma-separated package patterns.
// -tags defaults to tier0,tier1,tier2 in this mode, every tier but tier3.
// A run with -new, over every package of the module, or with no report at -out yet, starts a new report.
// The new report holds only the packages the run measured, and replaces the one at -out.
// Any other run splices into the existing report, and is refused when that report was made under other tags.
// The measured packages' sections change, and the header is rewritten to the current one.
// A package with no section yet is inserted in import-path order, and a package with no test files loses its section.
// Every unmeasured section stays byte-identical.
// The header lists each package of the module that has test files and no figures in the report.
// A package whose section is an error counts as one without figures.
// A report made group by group so says what it still lacks.
// In a run that splices, a package that cannot be measured keeps its old figures,
// and the run exits 1 after writing the others.
// One -redundancy run at a time measures on a machine:
// a second waits on a machine-wide file lock before it takes a gate slot.
// The measurement runs under a memory cap.
// Where the host's user manager can cap a scope, the process tree runs under one cap with no swap,
// so a runaway is killed inside it instead of pushing the machine into swap.
// On a Linux host that cannot, a headless farm host included, each process's data segment is limited to the cap:
// an allocation past it fails in that process, and the tree as a whole and its swap use stay unbounded.
// On Windows the cap is the memory limit of a job object.
// For each package it runs every top-level test alone.
// Each such run is bounded in time and memory, and a test past either bound is listed as failed.
// It judges each test by the blocks of its package's own files:
// per package it writes the tests whose covered blocks other tests of the package already cover.
// It also writes the removable set among them, and the tests whose coverage cannot be judged.
// Each candidate's row also says whether it is contained over every block of the module, the safer cut.
// Coverage cannot be judged for a test that is skipped, failed or covers nothing of its package.
// The same holds for a test that a static spawn scan marks in one of two ways.
// Either it may run this module's code in another process, or it makes a call the scan cannot resolve.
// Reading each candidate before deleting it is the backstop.
// A test the prune keeps carries `//testtiming:keep <reason>` on the line directly above its `func Test…` line.
// A test that also carries `//lym:guard` stacks both directives above its `func Test…` line.
// They are contiguous lines in either order.
// The keep may sit above `//lym:` lines but never above another keep.
// The report lists it under "Kept" with the reason and leaves it out of the candidates table.
// It stays in the covering pool and the removable computation.
// A keep directive needs a non-empty reason and stands directly above a top-level test, past any `//lym:` lines.
// It exits 1 after writing the report if any package reported an error.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// testEvent is one line of `go test -json` output (decoded fields only).
type testEvent struct {
	// "start" | "run" | "pass" | "fail" | "skip" | "output" | ...
	Action string
	// import path, e.g. "github.com/Knatte18/loomyard/internal/boardengine"
	Package string
	// empty for package-level events; "TestX" / "TestX/sub" for tests
	Test string
	// seconds; meaningful on the terminal pass/fail/skip event
	Elapsed float64
	// raw test output (only on Action == "output")
	Output string
}

// pkgResult is the rolled-up outcome for one package.
type pkgResult struct {
	elapsed float64
	// terminal action: "pass" | "fail" | "skip"
	action string
	// package had no test files (absent from this tier)
	noTests bool
	// top-level tests that reached a terminal action
	tests int
	// sum of those tests' elapsed seconds
	serial float64
}

// main runs the mode the command-line flags select: the resource table or the coverage report.
func main() {
	full := flag.Bool("full", false, "run the tier1 tier (same as -tags tier1): real git")
	tagFlag := flag.String("tags", "", "build tags to run under, comma-separated (e.g. tier1,tier2); excludes -full")
	redundancy := flag.Bool("redundancy", false, "per-test coverage redundancy mode: write a markdown report")
	out := flag.String("out", defaultRedundancyOut, "with -redundancy: the markdown report to write")
	startNew := flag.Bool("new", false, "with -redundancy: start a new report from the packages of this run, replacing the one at -out")
	pkg := flag.String("pkg", defaultRedundancyPkg, "with -redundancy or -resources: the package patterns to measure, comma-separated")
	resources := flag.Bool("resources", false, "per-package resource mode: measure wall, CPU, peak memory, processes and leftovers, one package at a time in a gate slot")
	flag.Parse()

	err := requireOneMode(*redundancy, *resources)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testtiming:", err)
		lymtemp.Remove()
		os.Exit(1)
	}
	var tags string
	if *redundancy {
		tags, err = redundancyTags(*full, *tagFlag)
	} else {
		tags, err = resolveTags(*full, *tagFlag)
	}
	if err == nil {
		err = exportTierSelection(tags)
	}
	if err == nil {
		if *redundancy {
			err = runRedundancyCapped(tags, *pkg, *out, *startNew)
		} else {
			err = runResources(tags, *pkg)
		}
	}
	if removeErr := lymtemp.Remove(); removeErr != nil {
		fmt.Fprintln(os.Stderr, "testtiming:", removeErr)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testtiming:", err)
		os.Exit(1)
	}
}

// requireOneMode returns an error naming the modes unless exactly one of them is set.
func requireOneMode(redundancy, resources bool) error {
	if redundancy == resources {
		return errors.New("name one mode: -redundancy writes the report of tests whose coverage other tests repeat, -resources prints what each package costs")
	}
	return nil
}

// offlineTier is the tag of the offline tier, which runs no git subprocesses;
// a run with no tags of its own measures that tier.
const offlineTier = "tier0"

// resolveTags turns the -full and -tags flags into the build-tag string, empty for a run with no tags of its own.
func resolveTags(full bool, tags string) (string, error) {
	if full && tags != "" {
		return "", errors.New("-full and -tags are mutually exclusive: -full means -tags tier1")
	}
	if full {
		return "tier1", nil
	}
	return tags, nil
}

// isOfflineRun reports whether tags select the offline tier: none, or tier0 alone.
func isOfflineRun(tags string) bool {
	return tags == "" || tags == offlineTier
}

// tierSelectorEnv names the environment variable a test binary reads its tier selection from.
const tierSelectorEnv = "LYM_TEST_TIER"

// tierSelection returns the LYM_TEST_TIER value that selects the tiers tags name: one tier number, or `<low>-<high>` for several.
// At least one tag must name a tier; a tag that names none, such as a platform's, is ignored beside one that does.
func tierSelection(tags string) (string, error) {
	var tiers []int
	for _, tag := range strings.Split(tags, ",") {
		number, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(tag), "tier"))
		if err != nil || !strings.HasPrefix(strings.TrimSpace(tag), "tier") || slices.Contains(tiers, number) {
			continue
		}
		tiers = append(tiers, number)
	}
	if len(tiers) == 0 {
		return "", fmt.Errorf("-tags %s names no tier; name the tiers to run, such as tier1 or tier1,tier2", tags)
	}
	low, high := slices.Min(tiers), slices.Max(tiers)
	if high-low+1 != len(tiers) {
		return "", fmt.Errorf("-tags %s names tiers that do not form one range, and %s selects one range; name every tier from tier%d to tier%d", tags, tierSelectorEnv, low, high)
	}
	if low == high {
		return strconv.Itoa(low), nil
	}
	return fmt.Sprintf("%d-%d", low, high), nil
}

// goTestTags returns the tags a `go` command runs under: tags, or the offline tier when a run has none of its own.
func goTestTags(tags string) string {
	if tags == "" {
		return offlineTier
	}
	return tags
}

// exportTierSelection sets LYM_TEST_TIER in this process to the selection that tags name,
// so every go command the run starts inherits it.
func exportTierSelection(tags string) error {
	selection, err := tierSelection(goTestTags(tags))
	if err != nil {
		return err
	}
	return os.Setenv(tierSelectorEnv, selection)
}

// parseLine decodes one JSON event and folds it into its package's entry of pkgs.
func parseLine(line []byte, pkgs map[string]*pkgResult) {
	var ev testEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		return
	}
	if ev.Package == "" {
		return
	}

	p := pkgs[ev.Package]
	if p == nil {
		p = &pkgResult{}
		pkgs[ev.Package] = p
	}

	if ev.Action == "output" && strings.Contains(ev.Output, "[no test files]") {
		p.noTests = true
		return
	}

	terminal := ev.Action == "pass" || ev.Action == "fail" || ev.Action == "skip"
	if !terminal {
		return
	}

	if ev.Test == "" {
		p.elapsed = ev.Elapsed
		p.action = ev.Action
		return
	}

	// Subtest names contain a slash, so a name without one is a top-level test.
	if strings.Contains(ev.Test, "/") {
		return
	}
	p.tests++
	p.serial += ev.Elapsed
}

// shortPkg trims the module prefix from pkg for display.
func shortPkg(pkg string) string {
	const prefix = "github.com/Knatte18/loomyard/"
	return strings.TrimPrefix(pkg, prefix)
}
