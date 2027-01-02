// redundancy.go implements the -redundancy mode: which tests cover only what other tests of their package cover,
// written as a report with one section per package.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testcover"
)

const (
	defaultRedundancyTags = "tier0,tier1,tier2"
	defaultRedundancyOut  = "docs/benchmarks/test-redundancy.md"
	defaultRedundancyPkg  = "./..."
)

// The bounds of each test the redundancy mode runs alone, and the wait for the exit and output of one it ended.
// A test past its time or memory bound is ended and counts as failed.
const (
	redundancyTestTimeout = 2 * time.Minute
	redundancyTestMemory  = 2048 << 20
	redundancyGrace       = 10 * time.Second
)

// redundancyRunMemory is the memory cap of the redundancy measurement, in bytes.
// It holds the process tree as one where the host can, and each process alone on a Linux host that cannot cap a scope.
// The tree holds the module's go builds and the one timing `go test` run, which need several GiB on their own.
// Each test the measurement runs alone has a lower limit of its own, outside this cap where it is a scope.
const redundancyRunMemory = 8 << 30

// redundancyCappedEnv names the environment variable that marks a -redundancy process as the one under its memory cap.
const redundancyCappedEnv = "LYM_TESTTIMING_REDUNDANCY_CAPPED"

// verdict is the redundancy classification of one test, judged by the blocks of its own package's files.
type verdict struct {
	name string
	// reason is non-empty for a test listed under "no coverage".
	reason string
	// candidate is set when other tests of the package cover every block of the package the test covers.
	candidate bool
	// removable is set when the test is deletable together with the other removable tests.
	removable bool
	// covering names, for a candidate, the tests that together cover its blocks, most overlap first.
	covering []string
	// moduleContained is set when other tests of the package also cover every block of the module the test covers.
	moduleContained bool
	// keep is the reason of the test's //testtiming:keep directive, non-empty for a test listed under "Kept".
	keep string
}

// pkgReport is one package's section of the report.
type pkgReport struct {
	// pkg is the short import path.
	pkg      string
	tests    int
	wall     float64
	serial   float64
	err      string
	verdicts []verdict
}

// redundancyTags resolves the build tags of the redundancy mode from -full or -tags.
// It falls back to the mode's default tags when neither is set.
func redundancyTags(full bool, tags string) (string, error) {
	resolved, err := resolveTags(full, tags)
	if err != nil {
		return "", err
	}
	if resolved == "" {
		return defaultRedundancyTags, nil
	}
	return resolved, nil
}

// measuredRun is one test run alone under the coverage binary, with the spawn scan's verdict on its function.
type measuredRun struct {
	result testcover.RunResult
	spawn  testcover.SpawnVerdict
}

// judgePackage classifies the runs of one package by the blocks of the package's own files.
// It marks as well which of them are contained over every block of the module the runs cover.
// A test named in keeps carries its keep reason, which changes the report only, never the classification.
func judgePackage(runs []measuredRun, keeps map[string]string) []verdict {
	packageRuns := make([]testcover.Run, len(runs))
	moduleRuns := make([]testcover.Run, len(runs))
	for i, m := range runs {
		moduleRuns[i] = testcover.Run{
			Name:    m.result.Name,
			Elapsed: m.result.Elapsed,
			Action:  m.result.Action,
			Blocks:  m.result.Coverage.Module,
			Spawn:   m.spawn,
		}
		packageRuns[i] = moduleRuns[i]
		packageRuns[i].Blocks = m.result.Coverage.Package
	}
	moduleVerdicts := testcover.Judge(moduleRuns)
	verdicts := make([]verdict, len(runs))
	for i, v := range testcover.Judge(packageRuns) {
		verdicts[i] = verdict{
			name:            v.Name,
			reason:          v.Reason,
			candidate:       v.Contained,
			removable:       v.Removable,
			covering:        v.Covering,
			moduleContained: moduleVerdicts[i].Contained,
			keep:            keeps[v.Name],
		}
	}
	return verdicts
}

// sectionErrorPrefix opens the one line of a section whose package could not be measured.
const sectionErrorPrefix = "Error: "

// renderPackage renders one package's section of the report.
// The section holds a header, a table of the candidates without the kept tests, the Kept list and the no coverage list.
func renderPackage(r pkgReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n\n", r.pkg)
	if r.err != "" {
		fmt.Fprintf(&b, "%s%s\n", sectionErrorPrefix, strings.Join(strings.Fields(r.err), " "))
		return b.String()
	}
	fmt.Fprintf(&b, "%d tests, wall %.2fs, serial %.2fs.\n\n", r.tests, r.wall, r.serial)

	var candidates, kept, uncovered []verdict
	for _, v := range r.verdicts {
		if v.candidate && v.keep == "" {
			candidates = append(candidates, v)
		}
		if v.keep != "" {
			kept = append(kept, v)
		}
		if v.reason != "" {
			uncovered = append(uncovered, v)
		}
	}
	if len(candidates) == 0 {
		b.WriteString("No candidates.\n\n")
	} else {
		b.WriteString("| Test | Covering tests | Removable | Contained module-wide |\n|---|---|---|---|\n")
		for _, v := range candidates {
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", v.name, codeList(v.covering), yesNo(v.removable), yesNo(v.moduleContained))
		}
		b.WriteString("\n")
	}
	if len(kept) > 0 {
		b.WriteString("Kept:\n\n")
		for _, v := range kept {
			fmt.Fprintf(&b, "- `%s`: %s\n", v.name, v.keep)
		}
		b.WriteString("\n")
	}
	if len(uncovered) == 0 {
		b.WriteString("No test lacks coverage.\n")
	} else {
		b.WriteString("No coverage:\n\n")
		for _, v := range uncovered {
			fmt.Fprintf(&b, "- `%s`: %s\n", v.name, v.reason)
		}
	}
	return b.String()
}

// yesNo returns "yes" when set is true, and "no" otherwise.
func yesNo(set bool) string {
	if set {
		return "yes"
	}
	return "no"
}

// codeList returns the names, each in backticks, separated by commas.
func codeList(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "`" + n + "`"
	}
	return strings.Join(quoted, ", ")
}

// renderHeader renders the report's text above its sections, with the packages in missing listed as not measured.
func renderHeader(tags string, missing []string) string {
	var b strings.Builder
	b.WriteString("# Test redundancy\n\n")
	fmt.Fprintf(&b, "Generated by `go run ./cmd/testtiming -redundancy` under the tags `%s`.\n", tags)
	b.WriteString("Each test ran alone under one coverage binary per package, instrumented over the whole module.\n")
	b.WriteString("A candidate has every covered block of its own package's files also covered by another test of its package.\n")
	b.WriteString("The last column says whether that holds over every block of the module too; a cut contained under both is the safer one.\n")
	b.WriteString("A candidate is evidence, not a verdict: coverage blocks do not see assertions.\n")
	b.WriteString("Only the removable set may be deleted together; the reading rules are in the test economy section that `lym heddle get pattern-test-speed` prints.\n")
	if len(missing) > 0 {
		b.WriteString("\n**Not complete.** These packages have test files and no figures here yet:\n\n")
		for _, pkg := range missing {
			fmt.Fprintf(&b, "- `%s`\n", pkg)
		}
	}
	return b.String()
}

// moduleLayout is what the redundancy run needs to know about the module.
type moduleLayout struct {
	// path is the module import path.
	path string
	// dir is the module root.
	dir string
	// dirs maps the import path of every package of the module to its directory.
	dirs map[string]string
	// tested holds the short import path of every package of the module that has test files, sorted.
	tested []string
}

// runRedundancyCapped runs the redundancy measurement in a process capped at redundancyRunMemory.
// The capped process is this program run again with the same arguments, and it writes the report.
// Where the host can cap a scope, the cap holds the whole process tree with no swap,
// so a measurement that grows past it is killed inside it, before it drives the machine into swap.
// On a Linux host that cannot, a headless one included, the cap limits each process's data segment alone.
// On Windows it is the memory limit of a job object.
// SIGINT, SIGTERM and SIGHUP sent to this process are forwarded to the capped one.
// On Linux the capped one is also killed when this process dies.
// A process already under the cap measures in place.
func runRedundancyCapped(tags, pkgFlag, outPath string, startNew bool) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate this program to run it under its memory cap: %w", err)
	}
	cmd := cappedRedundancyCommand(executable, os.Args[1:], os.Environ())
	if cmd == nil {
		return runRedundancy(tags, pkgFlag, outPath, startNew)
	}
	logger.Info("testtiming: spawning the redundancy measurement under its memory cap", "binary", executable, "memory_limit", redundancyRunMemory)
	untie := tieToThisProcess(cmd)
	defer untie()
	signals := make(chan os.Signal, 1)
	for _, forwarded := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		// Catching an ignored signal, as nohup's SIGHUP, would give the capped process its default action.
		if !signal.Ignored(forwarded) {
			signal.Notify(signals, forwarded)
		}
	}
	defer signal.Stop(signals)
	killed, treeKilled, err := proc.RunMemoryCappedVia(cmd, redundancyRunMemory, startForwarding(signals))
	logger.Info("testtiming: the capped redundancy measurement ended", "killed", killed, "tree_killed", treeKilled, "error", err)
	if killed {
		return fmt.Errorf("the redundancy measurement was killed, as at its memory cap of %d MiB, and wrote no report", redundancyRunMemory>>20)
	}
	if treeKilled {
		return fmt.Errorf("a process of the redundancy measurement was killed at its memory cap of %d MiB; do not trust a report it wrote", redundancyRunMemory>>20)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Errorf("the redundancy measurement under its memory cap ended with %s", exitErr.ProcessState)
	}
	if err != nil {
		return fmt.Errorf("run the redundancy measurement under its memory cap: %w", err)
	}
	return nil
}

// startForwarding returns a start of a command that sends it every signal received on signals until its wait returns.
func startForwarding(signals <-chan os.Signal) proc.StartFunc {
	return func(cmd *exec.Cmd) (func() error, error) {
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		ended := make(chan struct{})
		go func() {
			for {
				select {
				case received := <-signals:
					// The send fails only for a process already gone, or on Windows, which delivers no such signal.
					_ = cmd.Process.Signal(received)
				case <-ended:
					return
				}
			}
		}()
		return func() error {
			defer close(ended)
			return cmd.Wait()
		}, nil
	}
}

// cappedRedundancyCommand returns the command that runs this -redundancy invocation again under the memory cap.
// executable is the program's path, args its arguments after the program name, and environ its environment.
// The command carries the cap's mark in its environment, and this process's standard streams.
// It returns nil when environ already carries the mark, since the process is then the capped run itself.
func cappedRedundancyCommand(executable string, args, environ []string) *exec.Cmd {
	mark := redundancyCappedEnv + "=1"
	if slices.Contains(environ, mark) {
		return nil
	}
	cmd := exec.Command(executable, args...)
	cmd.Env = append(slices.Clone(environ), mark)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

// runRedundancy writes the redundancy report for the packages matching pkgFlag.
// pkgFlag is a comma-separated list of package patterns.
// A missing report, startNew, or a run over every package of the module starts a new report at outPath.
// Any other run rewrites the header and its own packages' sections of the existing one.
// It must run from the module root.
func runRedundancy(tags, pkgFlag, outPath string, startNew bool) error {
	layout, err := loadLayout(tags)
	if err != nil {
		return err
	}
	patterns := splitPatterns(pkgFlag)
	if len(patterns) == 0 {
		return errors.New("-pkg names no package pattern")
	}
	targets, err := listPackages(tags, patterns)
	if err != nil {
		return err
	}
	keeps := map[string]map[string]string{}
	for _, importPath := range targets {
		dir, ok := layout.dirs[importPath]
		if !ok {
			continue
		}
		if keeps[importPath], err = testcover.ScanKeeps(dir); err != nil {
			return fmt.Errorf("keep directive: %w", err)
		}
	}
	release, err := holdRedundancyLock()
	if err != nil {
		return err
	}
	defer release()
	existing := ""
	if !startNew && !coversModule(layout, targets) {
		// Read under the lock: a measurement this run waited for may have added its sections to the same report.
		content, err := os.ReadFile(outPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		existing = string(content)
	}
	if existing != "" {
		// Refuse before the minutes of measuring;
		// spliceReport checks again over the text it rewrites.
		if err := requireSameTags(existing, tags); err != nil {
			return err
		}
	}
	return withGateSlot(layout.dir, "testtiming -redundancy", func(slotEnv []string, parallel int) error {
		env, cleanupLym, err := prebuildLym("go", tags, layout.dir, slotEnv, parallel)
		if err != nil {
			return err
		}
		defer cleanupLym()
		pkgs, err := runPackageTimings(tags, patterns, env)
		if err != nil {
			return err
		}

		tmp, err := lymtemp.MkdirTemp("testtiming-redundancy-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)

		coverpkg := make([]string, 0, len(layout.dirs))
		for p := range layout.dirs {
			coverpkg = append(coverpkg, p)
		}
		sort.Strings(coverpkg)

		var measured []measuredPackage
		withTests, failed := 0, 0
		for _, importPath := range targets {
			timing := pkgs[importPath]
			if timing == nil && slices.Contains(layout.tested, shortPkg(importPath)) {
				report := pkgReport{pkg: shortPkg(importPath), err: "go test reported no result for the package"}
				failed++
				measured = append(measured, measuredPackage{pkg: report.pkg, section: renderPackage(report), failed: true})
				continue
			}
			if timing == nil || timing.noTests {
				measured = append(measured, measuredPackage{pkg: shortPkg(importPath), noTests: true})
				continue
			}
			report := pkgReport{pkg: shortPkg(importPath), tests: timing.tests, wall: timing.elapsed, serial: timing.serial}
			// A package whose own run failed is still measured.
			// Each failing test is listed under "no coverage" as failed.
			fmt.Fprintf(os.Stderr, "redundancy: %s (%d tests)\n", report.pkg, timing.tests)
			report.verdicts, err = measurePackage(layout, tags, importPath, strings.Join(coverpkg, ","), tmp, keeps[importPath], env)
			if err != nil {
				report.err = err.Error()
			}
			if report.err != "" {
				failed++
			}
			withTests++
			measured = append(measured, measuredPackage{pkg: report.pkg, section: renderPackage(report), failed: report.err != ""})
		}

		text, err := spliceReport(existing, tags, layout.tested, measured)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		absOut, err := filepath.Abs(outPath)
		if err != nil {
			return err
		}
		// A run stopped during the write must leave the earlier report whole.
		if err := fsx.AtomicWriteInExistingDir(absOut, []byte(text), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "redundancy: wrote %s (%d packages measured)\n", outPath, withTests)
		if failed > 0 {
			return fmt.Errorf("%d package(s) reported an error — see the report", failed)
		}
		return nil
	})
}

// holdRedundancyLock takes the machine-wide lock of the redundancy mode, waiting while another measurement holds it.
// Each measurement runs coverage binaries and holds per-test coverage, so two at once can exhaust the machine's memory.
// Take the lock before the gate slot, so that a waiting measurement holds no slot.
// The returned release frees the lock.
func holdRedundancyLock() (release func(), err error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, fmt.Errorf("locate the per-user state directory: %w", err)
	}
	dir := filepath.Join(stateDir, lymdirs.TestTimingDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(dir, lymdirs.TestTimingRedundancyLockName)
	held, acquired, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil {
		return nil, err
	}
	if !acquired {
		fmt.Fprintf(os.Stderr, "redundancy: waiting for the redundancy measurement already running on this machine (%s)\n", lockPath)
		if held, err = lock.AcquireWriteLock(lockPath); err != nil {
			return nil, err
		}
	}
	held.MarkLasting()
	return func() {
		if err := held.Release(); err != nil {
			fmt.Fprintln(os.Stderr, "redundancy: release the machine-wide lock:", err)
		}
	}, nil
}

// measurePackage returns the verdict on each top-level test of the package, from a coverage run of that test alone.
// Each run is bounded in time and memory, and a test past either bound counts as failed.
// A test the spawn scan does not find counts as unclassifiable.
// A test named in keeps carries its keep reason on its verdict.
// env is the environment every command runs under.
func measurePackage(layout moduleLayout, tags, importPath, coverpkg, tmp string, keeps map[string]string, env []string) ([]verdict, error) {
	dir := layout.dirs[importPath]
	toolchain := testcover.Toolchain{Go: "go", Env: env}
	names, err := toolchain.ListTests(importPath, tags)
	if err != nil {
		return nil, err
	}
	bin := filepath.Join(tmp, "pkg.test")
	if err := toolchain.BuildBinary(importPath, coverpkg, tags, bin); err != nil {
		return nil, err
	}
	defer os.Remove(bin)

	spawns, err := testcover.ScanSpawns(layout.path, filepath.Join(layout.dir, "internal", "testkit"), dir)
	if err != nil {
		return nil, fmt.Errorf("spawn scan: %w", err)
	}

	profile := filepath.Join(tmp, "cover.out")
	runner := testcover.Toolchain{Env: env, TestTimeout: redundancyTestTimeout, MemoryLimit: redundancyTestMemory, Grace: redundancyGrace}
	runs := make([]measuredRun, 0, len(names))
	for _, name := range names {
		result, err := runner.RunAlone(bin, dir, profile, importPath, name)
		if err != nil {
			return nil, err
		}
		spawn, ok := spawns[name]
		if !ok {
			spawn = testcover.SpawnVerdict{Unresolved: true}
		}
		runs = append(runs, measuredRun{result: result, spawn: spawn})
	}
	return judgePackage(runs, keeps), nil
}

// coversModule reports whether targets are every package of the module.
func coversModule(layout moduleLayout, targets []string) bool {
	if len(targets) != len(layout.dirs) {
		return false
	}
	for _, importPath := range targets {
		if _, ok := layout.dirs[importPath]; !ok {
			return false
		}
	}
	return true
}

// runPackageTimings runs the packages matching the patterns once under `go test -json`
// and returns each package's result by import path.
// A failing test is recorded on its package and does not fail this call.
func runPackageTimings(tags string, patterns []string, env []string) (map[string]*pkgResult, error) {
	args := []string{"test"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, "-json", "-count=1")
	args = append(args, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Env = env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr
	var exitErr *exec.ExitError
	// ExitCode is -1 for a process a signal ended.
	if err := cmd.Run(); err != nil && (!errors.As(err, &exitErr) || exitErr.ExitCode() == -1) {
		return nil, fmt.Errorf("go test: %w", err)
	}
	pkgs := map[string]*pkgResult{}
	for _, line := range bytes.Split(stdout.Bytes(), []byte("\n")) {
		if len(line) > 0 {
			parseLine(line, pkgs)
		}
	}
	return pkgs, nil
}

// loadLayout reads the module path, root and every package directory, and which packages have test files under tags.
func loadLayout(tags string) (moduleLayout, error) {
	out, err := goOutput(nil, []string{"list", "-m", "-f", "{{.Path}} {{.Dir}}"}, "")
	if err != nil {
		return moduleLayout{}, err
	}
	path, dir, ok := strings.Cut(strings.TrimSpace(out), " ")
	if !ok {
		return moduleLayout{}, fmt.Errorf("unexpected go list -m output %q", out)
	}
	layout := moduleLayout{path: path, dir: dir, dirs: map[string]string{}}
	args := []string{"list"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, "-f", "{{if or .TestGoFiles .XTestGoFiles}}tested{{else}}untested{{end}} {{.ImportPath}} {{.Dir}}")
	out, err = goOutput(nil, args, "./...")
	if err != nil {
		return moduleLayout{}, err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), " ", 3)
		if len(fields) != 3 {
			continue
		}
		layout.dirs[fields[1]] = fields[2]
		if fields[0] == "tested" {
			layout.tested = append(layout.tested, shortPkg(fields[1]))
		}
	}
	sort.Strings(layout.tested)
	return layout, nil
}

// listPackages returns the import paths matching the patterns, sorted.
func listPackages(tags string, patterns []string) ([]string, error) {
	args := []string{"list"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	out, err := goOutput(nil, append(args, patterns...), "")
	if err != nil {
		return nil, err
	}
	paths := strings.Fields(out)
	sort.Strings(paths)
	return paths, nil
}

// goOutput runs `go args... [target]` with extra environment and returns its stdout.
func goOutput(env, args []string, target string) (string, error) {
	if target != "" {
		args = append(args, target)
	}
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
