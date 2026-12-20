//go:build !windows

// forkaudit_integration_test.go runs forkaudit.sh against temporary directories.
// It checks the script's exit codes, refusals and report.

package forkaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// workMarker is the file that marks a directory as a forkaudit work directory.
const workMarker = ".forkaudit-work"

// noForksSentence is the report line for a run that matched no fork.
const noForksSentence = "No Webster implementer forks matched."

// runForkaudit runs forkaudit.sh with the given extra environment and arguments from a fresh working directory.
// It points the script at a records directory that does not exist, unless the arguments carry --records.
// No run therefore reads the live records repository.
// It returns what the script printed and its exit code.
func runForkaudit(t *testing.T, env []string, args ...string) (stdout, stderr string, exit int) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatalf("forkaudit tests need jq on PATH: %v", err)
	}
	script, err := filepath.Abs("forkaudit.sh")
	if err != nil {
		t.Fatalf("resolve forkaudit.sh: %v", err)
	}
	if !slices.Contains(args, "--records") {
		args = append([]string{"--records", filepath.Join(tempDir(t), "absent-records")}, args...)
	}
	cmd := execkit.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), env...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	err = cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		exit = exitErr.ExitCode()
	default:
		t.Fatalf("run forkaudit.sh: %v", err)
	}
	return outBuf.String(), errBuf.String(), exit
}

// tempDir returns a fresh temporary directory with its symlinks resolved,
// so it equals the path the script canonicalizes it to.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	return dir
}

// repoRoot returns the canonical path of the repository root, two levels above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

// auditDirs is the set of directories one script run is pointed at, all below one temporary base.
type auditDirs struct {
	repoRoot, base, hub, projects, outDir, out, work string
}

// newAuditDirs creates the hub, projects and --out directories; --work is left absent.
func newAuditDirs(t *testing.T) auditDirs {
	t.Helper()
	base := tempDir(t)
	d := auditDirs{
		repoRoot: repoRoot(t),
		base:     base,
		hub:      filepath.Join(base, "hub"),
		projects: filepath.Join(base, "projects"),
		outDir:   filepath.Join(base, "out"),
		work:     filepath.Join(base, "work"),
	}
	d.out = filepath.Join(d.outDir, "report.md")
	for _, dir := range []string{d.hub, d.projects, d.outDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	return d
}

// args returns the flags that point a run at d, followed by extra.
func (d auditDirs) args(extra ...string) []string {
	return append([]string{"--out", d.out, "--work", d.work, "--projects", d.projects, "--hub", d.hub}, extra...)
}

// snapshot maps every path below root to its content, a directory to the empty string and a symlink to its target.
// A root that does not exist yields an empty map.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	info, err := os.Lstat(root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return files
	case err != nil:
		t.Fatalf("lstat %s: %v", root, err)
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(root)
		if err != nil {
			t.Fatalf("readlink %s: %v", root, err)
		}
		files["."] = "-> " + target
		return files
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[rel+"/"] = ""
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = string(content)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return files
}

// writeFile creates a file with its parent directories.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// markedDir creates dir holding only the work marker.
func markedDir(t *testing.T, dir string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, workMarker), "")
	return dir
}

// commandPath builds a directory of symlinks to the commands the script requires, leaving out omit.
// With dateStub, date is a script that always fails instead of a link.
func commandPath(t *testing.T, omit string, dateStub bool) string {
	t.Helper()
	dir := tempDir(t)
	for _, name := range []string{"bash", "git", "find", "awk", "mktemp", "realpath", "date", "jq"} {
		switch {
		case name == omit:
		case name == "date" && dateStub:
			writeFile(t, filepath.Join(dir, name), "#!/bin/sh\nexit 1\n")
			if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
				t.Fatalf("chmod date stub: %v", err)
			}
		default:
			source, err := exec.LookPath(name)
			if err != nil {
				t.Fatalf("find %s: %v", name, err)
			}
			if err := os.Symlink(source, filepath.Join(dir, name)); err != nil {
				t.Fatalf("link %s: %v", name, err)
			}
		}
	}
	return dir
}

// forkFixture is one transcript fixture to place under a run's project directory.
type forkFixture struct {
	// fixture names the file under testdata, without its extension.
	fixture string
	run     string
	session string
	// agent is the agent id; the transcript is named agent-<agent>.jsonl.
	agent string
	// topLevel places the transcript as a top-level session, <session>.jsonl, instead of a subagent transcript.
	topLevel bool
	// modTime is the transcript's modification time; zero means two minutes after the fixture's first line.
	modTime time.Time
	// truncate appends a half-written JSON line.
	truncate bool
}

var (
	firstTimestamp  = regexp.MustCompile(`"timestamp":"([^"]+)"`)
	nonAlphanumeric = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// placeForks copies each fixture under its run's project directory in projects.
// The worktree placeholder becomes <hub>/<run> and the modification time is set.
func placeForks(t *testing.T, projects, hub string, forks []forkFixture) {
	t.Helper()
	encodedHub := nonAlphanumeric.ReplaceAllString(hub, "-")
	for _, fork := range forks {
		raw, err := os.ReadFile(filepath.Join("testdata", fork.fixture+".jsonl"))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		text := strings.ReplaceAll(string(raw), "@WORKTREE@", filepath.Join(hub, fork.run))
		if fork.truncate {
			text += `{"type":"assistant","message":{"id":"m`
		}
		path := filepath.Join(projects, encodedHub+"-"+fork.run, fork.session, "subagents", "agent-"+fork.agent+".jsonl")
		if fork.topLevel {
			path = filepath.Join(projects, encodedHub+"-"+fork.run, fork.session+".jsonl")
		}
		writeFile(t, path, text)
		modTime := fork.modTime
		if modTime.IsZero() {
			start, err := time.Parse(time.RFC3339, firstTimestamp.FindStringSubmatch(text)[1])
			if err != nil {
				t.Fatalf("parse the first timestamp of %s: %v", fork.fixture, err)
			}
			modTime = start.Add(2 * time.Minute)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatalf("set the modification time of %s: %v", path, err)
		}
	}
}

// mainForks is the placement the report steps read.
// Run alpha holds forks and non-forks, and run alpha-two holds only forks.
// Together they hold one fixture of every arm.
func mainForks() []forkFixture {
	return []forkFixture{
		{fixture: "fork-file", run: "alpha", session: "s-alpha", agent: "ffile"},
		{fixture: "fork-file-noedit", run: "alpha", session: "s-alpha", agent: "fnoedit"},
		{fixture: "fork-raf", run: "alpha", session: "s-alpha", agent: "fraf"},
		{fixture: "not-webster", run: "alpha", session: "s-alpha", agent: "notweb"},
		{fixture: "no-prompt-read", run: "alpha", session: "s-alpha", agent: "noprompt"},
		{fixture: "other-prompt", run: "alpha", session: "s-alpha", agent: "otherprompt"},
		{fixture: "fork-inline", run: "alpha-two", session: "s-two", agent: "finline"},
		{fixture: "fork-none", run: "alpha-two", session: "s-two", agent: "fnone"},
		{fixture: "fork-unknown", run: "alpha-two", session: "s-two", agent: "funknown"},
		{fixture: "fork-card", run: "alpha-two", session: "s-two", agent: "fcard"},
		{fixture: "fork-raf", run: "alpha-two", session: "s-two", agent: "rafcut", truncate: true, modTime: time.Date(2026, 10, 14, 9, 20, 0, 0, time.UTC)},
	}
}

// tableCells returns the lines of the markdown table under heading as rows of cells, header row first.
func tableCells(t *testing.T, report, heading string) [][]string {
	t.Helper()
	_, after, found := strings.Cut(report, "\n"+heading+"\n")
	if !found {
		t.Fatalf("report has no %q section:\n%s", heading, report)
	}
	var rows [][]string
	for _, line := range strings.Split(after, "\n") {
		switch {
		case strings.HasPrefix(line, "| ---"):
		case strings.HasPrefix(line, "|"):
			rows = append(rows, strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "| "), " |"), " | "))
		case len(rows) > 0:
			return rows
		}
	}
	return rows
}

// tableRows returns the table under heading as one map per data row, keyed by header.
func tableRows(t *testing.T, report, heading string) []map[string]string {
	t.Helper()
	cells := tableCells(t, report, heading)
	var rows []map[string]string
	for _, line := range cells[1:] {
		row := map[string]string{}
		for i, header := range cells[0] {
			row[header] = line[i]
		}
		rows = append(rows, row)
	}
	return rows
}

// rowWhere returns the table row whose key column equals value.
func rowWhere(t *testing.T, rows []map[string]string, key, value string) map[string]string {
	t.Helper()
	for _, row := range rows {
		if row[key] == value {
			return row
		}
	}
	t.Fatalf("no row with %s = %q in %v", key, value, rows)
	return nil
}

// cell returns the cell of a table whose rows are metrics and whose columns are arms.
func cell(t *testing.T, report, heading, metric, arm string) string {
	t.Helper()
	return rowWhere(t, tableRows(t, report, heading), "metric", metric)[arm]
}

// withoutGenerated drops the generation-time line.
// Two runs over the same input differ only on that line.
func withoutGenerated(report string) string {
	var kept []string
	for _, line := range strings.Split(report, "\n") {
		if !strings.HasPrefix(line, "Generated: ") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// refusalRow is one invocation the script must refuse without touching --out's directory or --work.
type refusalRow struct {
	name string
	// prepare builds the row's directories and returns its arguments and extra environment.
	prepare func(t *testing.T, d *auditDirs) (args []string, env []string)
	// denial marks a row that needs permission denial, which root does not get.
	denial bool
	// failsAfterWork marks a row whose failure comes after --work is adopted, so --work legitimately changes.
	failsAfterWork bool
	wantExit       int
	wantStderr     []string
}

func TestForkauditRefusals(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	since := []string{"--since", "2026-10-14"}
	rows := []refusalRow{
		{name: "neither selector", wantExit: 2, wantStderr: []string{"--since", "--runs"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) { return d.args(), nil }},
		{name: "both selectors", wantExit: 2, wantStderr: []string{"--since", "--runs"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args("--since", "2026-10-14", "--runs", "a"), nil
			}},
		{name: "until alone", wantExit: 2, wantStderr: []string{"--until"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args("--runs", "a", "--until", "2026-10-14"), nil
			}},
		{name: "unparsable since", wantExit: 2, wantStderr: []string{"--since"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args("--since", "not a date"), nil
			}},
		{name: "unparsable until", wantExit: 2, wantStderr: []string{"--until"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args("--since", "2026-10-14", "--until", "not a date"), nil
			}},
		{name: "until before since", wantExit: 2, wantStderr: []string{"--until", "--since"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args("--since", "2026-10-14", "--until", "2026-10-13"), nil
			}},
		{name: "empty run list", wantExit: 2, wantStderr: []string{"--runs"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) { return d.args("--runs", ""), nil }},
		{name: "empty run name", wantExit: 2, wantStderr: []string{"--runs"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) { return d.args("--runs", "a,,b"), nil }},
		{name: "uppercase run name", wantExit: 2, wantStderr: []string{"--runs", "Alpha"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) { return d.args("--runs", "Alpha"), nil }},
		{name: "run name with a space", wantExit: 2, wantStderr: []string{"--runs"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) { return d.args("--runs", "a b"), nil }},
		{name: "unknown flag", wantExit: 2, wantStderr: []string{"--bogus"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) { return d.args("--bogus"), nil }},
		{name: "out without a value", wantExit: 2, wantStderr: []string{"--out"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return []string{"--since", "2026-10-14", "--work", d.work, "--out"}, nil
			}},
		{name: "jq missing", wantExit: 1, wantStderr: []string{"missing command", "jq"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args(since...), []string{"PATH=" + commandPath(t, "jq", false)}
			}},
		{name: "date is not GNU date", wantExit: 1, wantStderr: []string{"missing command", "GNU date"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args(since...), []string{"PATH=" + commandPath(t, "", true)}
			}},
		{name: "out directory read-only", denial: true, wantExit: 1, wantStderr: []string{"--out"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				permkit.Chmod(t, d.outDir, 0o555)
				return d.args(since...), nil
			}},
		{name: "out directory missing", wantExit: 1, wantStderr: []string{"--out"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				d.out = filepath.Join(d.base, "absent", "report.md")
				return d.args(since...), nil
			}},
		{name: "out names a directory", wantExit: 1, wantStderr: []string{"--out"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				d.out = d.outDir
				return d.args(since...), nil
			}},
		{name: "work is a symlink to the repo root", wantExit: 1, wantStderr: []string{"--work", "overlaps the repo root"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				if err := os.Symlink(d.repoRoot, d.work); err != nil {
					t.Fatalf("link work: %v", err)
				}
				return d.args(since...), nil
			}},
		{name: "work is a symlink to a marked hub", wantExit: 1, wantStderr: []string{"--work", "overlaps the hub"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				markedDir(t, d.hub)
				if err := os.Symlink(d.hub, d.work); err != nil {
					t.Fatalf("link work: %v", err)
				}
				return d.args(since...), nil
			}},
		{name: "work is an ancestor of out spelled with dotdot", wantExit: 1, wantStderr: []string{"--work", "overlaps --out's directory"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				ancestor := markedDir(t, filepath.Join(d.base, "ancestor"))
				d.outDir = filepath.Join(ancestor, "inner")
				d.out = filepath.Join(d.outDir, "report.md")
				writeFile(t, filepath.Join(d.outDir, "keep.txt"), "kept")
				d.work = filepath.Join(ancestor, "inner", "..")
				return d.args(since...), nil
			}},
		{name: "work is the out directory", wantExit: 1, wantStderr: []string{"--work", "overlaps --out's directory"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				markedDir(t, d.outDir)
				d.work = d.outDir
				return d.args(since...), nil
			}},
		{name: "work holds out in a subdirectory", wantExit: 1, wantStderr: []string{"--work", "overlaps --out's directory"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				markedDir(t, d.work)
				d.outDir = filepath.Join(d.work, "sub")
				d.out = filepath.Join(d.outDir, "report.md")
				writeFile(t, d.out, "previous report")
				return d.args(since...), nil
			}},
		{name: "work non-empty without the marker", wantExit: 1, wantStderr: []string{"--work", "not a forkaudit work directory"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				writeFile(t, filepath.Join(d.work, "foreign.txt"), "foreign")
				return d.args(since...), nil
			}},
		{name: "marked work read-only", denial: true, wantExit: 1, wantStderr: []string{"--work", "not writable"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				markedDir(t, d.work)
				permkit.Chmod(t, d.work, 0o555)
				return d.args(since...), nil
			}},
		{name: "unreadable candidate transcript", denial: true, failsAfterWork: true, wantExit: 1, wantStderr: []string{"agent-ffile"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				placeForks(t, d.projects, d.hub, mainForks()[:1])
				encodedHub := nonAlphanumeric.ReplaceAllString(d.hub, "-")
				transcript := filepath.Join(d.projects, encodedHub+"-alpha", "s-alpha", "subagents", "agent-ffile.jsonl")
				if err := os.Chmod(transcript, 0); err != nil {
					t.Fatalf("chmod transcript: %v", err)
				}
				return d.args("--since", "2026-10-13"), nil
			}},
		{name: "plan with a missing records directory", wantExit: 1, wantStderr: []string{"--records"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				return d.args("--since", "2026-10-14", "--plan", "--records", filepath.Join(d.base, "absent-records")), nil
			}},
		{name: "work under a read-only parent", denial: true, wantExit: 1, wantStderr: []string{"--work", "not writable"},
			prepare: func(t *testing.T, d *auditDirs) ([]string, []string) {
				parent := filepath.Join(d.base, "parent")
				if err := os.Mkdir(parent, 0o755); err != nil {
					t.Fatalf("create parent: %v", err)
				}
				permkit.Chmod(t, parent, 0o555)
				d.work = filepath.Join(parent, "work")
				return d.args(since...), nil
			}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if row.denial && os.Geteuid() == 0 {
				t.Skip("root is not denied by file permissions")
			}
			d := newAuditDirs(t)
			writeFile(t, d.out, "previous report")
			args, env := row.prepare(t, &d)
			outBefore, workBefore := snapshot(t, filepath.Dir(d.out)), snapshot(t, d.work)
			stdout, stderr, exit := runForkaudit(t, env, args...)
			if exit != row.wantExit {
				t.Fatalf("exit = %d, want %d; stderr: %s", exit, row.wantExit, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			for _, want := range row.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q: %s", want, stderr)
				}
			}
			if outAfter := snapshot(t, filepath.Dir(d.out)); !maps.Equal(outBefore, outAfter) {
				t.Errorf("--out's directory changed: before %v, after %v", outBefore, outAfter)
			}
			if workAfter := snapshot(t, d.work); !row.failsAfterWork && !maps.Equal(workBefore, workAfter) {
				t.Errorf("--work changed: before %v, after %v", workBefore, workAfter)
			}
			if _, err := os.Stat(filepath.Join(d.repoRoot, workMarker)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a work marker appeared in the repo root: %v", err)
			}
		})
	}
}

// auditReport runs the script over d with extra flags and returns the report.
// It fails the test unless the script exits 0 and prints the --out path.
func auditReport(t *testing.T, d auditDirs, extra ...string) string {
	t.Helper()
	stdout, stderr, exit := runForkaudit(t, nil, d.args(extra...)...)
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stderr: %s", exit, stderr)
	}
	if stdout != d.out+"\n" {
		t.Errorf("stdout = %q, want the --out path", stdout)
	}
	report, err := os.ReadFile(d.out)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	return string(report)
}

// reportStep is one successful invocation of the report flow and what its report must hold.
type reportStep struct {
	name string
	// prepare changes the flow's directories and returns the flags that select the step's forks.
	prepare func(t *testing.T, d *auditDirs) []string
	// check asserts on the report text.
	check func(t *testing.T, d auditDirs, report string)
}

// TestForkauditReport runs the script over one set of directories in steps.
// Each step builds on the work directory and transcripts the steps before it left, so a failed step ends the test.
func TestForkauditReport(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	d := newAuditDirs(t)
	// The fixture steps name one absent records directory, so two of their reports can match line for line.
	fullArgs := []string{"--since", "2026-10-13", "--records", filepath.Join(tempDir(t), "absent-records")}
	var fullReport string
	steps := []reportStep{
		{name: "runs name matching no project directory",
			prepare: func(t *testing.T, d *auditDirs) []string { return []string{"--runs", "ghost"} },
			check: func(t *testing.T, d auditDirs, report string) {
				if !strings.Contains(report, noForksSentence) {
					t.Errorf("report lacks the no-forks sentence:\n%s", report)
				}
				if !strings.Contains(report, "Runs with no project directory: ghost") {
					t.Errorf("report does not name ghost as unmatched:\n%s", report)
				}
				if _, err := os.Stat(filepath.Join(d.work, workMarker)); err != nil {
					t.Errorf("--work was not marked: %v", err)
				}
			}},
		{name: "since over a marked work directory holding a stale intermediate",
			prepare: func(t *testing.T, d *auditDirs) []string {
				markedDir(t, d.work)
				writeFile(t, filepath.Join(d.work, "candidates.txt"), "stale candidate")
				writeFile(t, filepath.Join(d.work, "keep.txt"), "kept bytes")
				return []string{"--since", "2026-10-14"}
			},
			check: func(t *testing.T, d auditDirs, report string) {
				if !strings.Contains(report, noForksSentence) {
					t.Errorf("report lacks the no-forks sentence:\n%s", report)
				}
				if strings.Contains(report, "Runs with no project directory") {
					t.Errorf("report names an unmatched run under --since:\n%s", report)
				}
				if stale, err := os.ReadFile(filepath.Join(d.work, "candidates.txt")); err == nil && strings.Contains(string(stale), "stale candidate") {
					t.Errorf("the stale intermediate survived: %s", stale)
				}
				if kept, err := os.ReadFile(filepath.Join(d.work, "keep.txt")); err != nil || string(kept) != "kept bytes" {
					t.Errorf("keep.txt = %q, %v; want its bytes unchanged", kept, err)
				}
			}},
		{name: "since over the fixtures counts the forks of every arm",
			prepare: func(t *testing.T, d *auditDirs) []string {
				placeForks(t, d.projects, d.hub, mainForks())
				return fullArgs
			},
			check: func(t *testing.T, d auditDirs, report string) {
				for _, want := range []string{
					"- Candidates found: 11",
					"- Transcripts holding the job heading: 10",
					"- Forks kept: 8",
					"- Transcript lines dropped as unparsable: 1",
				} {
					if !strings.Contains(report, want+"\n") {
						t.Errorf("report header lacks %q:\n%s", want, report)
					}
				}
				samples := tableRows(t, report, "## Samples")
				wantSamples := map[string][3]string{
					"card":    {"1", "1", "2"},
					"file":    {"2", "1", "3"},
					"raf":     {"2", "2", "2"},
					"inline":  {"1", "1", "1"},
					"none":    {"1", "1", "1"},
					"unknown": {"1", "1", "0"},
				}
				if len(samples) != len(wantSamples) {
					t.Errorf("samples table has %d rows, want %d", len(samples), len(wantSamples))
				}
				for arm, want := range wantSamples {
					row := rowWhere(t, samples, "arm", arm)
					if got := [3]string{row["forks"], row["runs"], row["cards"]}; got != want {
						t.Errorf("arm %s: forks, runs, cards = %v, want %v", arm, got, want)
					}
				}
				if strings.Contains(report, "Arms with no forks") {
					t.Errorf("report names an arm with no forks although every arm has one:\n%s", report)
				}
				perFork := tableRows(t, report, "## Per-fork")
				wantFile := map[string]string{
					"arm": "file", "run": "alpha", "cards": "2", "pack opened": "yes", "pack turn": "2", "pack before edit": "yes",
					"first work turn": "2", "first parallel": "1", "spans": "6", "strict before edit": "3", "file-level before edit": "5",
					"strict in first turn": "2", "calls before edit": "5", "net before edit": "4", "net exploration": "7",
					"net whole reads": "3", "partial reads": "2", "greps": "1", "quarry": "1", "turns": "9", "output k": "9",
					"cache read M": "0.9", "edits": "2", "edits to no-span files": "1", "dropped lines": "0",
				}
				fork := rowWhere(t, perFork, "agent", "agent-ffile")
				for column, want := range wantFile {
					if fork[column] != want {
						t.Errorf("agent-ffile %s = %q, want %q", column, fork[column], want)
					}
				}
				cut := rowWhere(t, perFork, "agent", "agent-rafcut")
				if cut["arm"] != "raf" || cut["dropped lines"] != "1" {
					t.Errorf("the truncated fork row = arm %q, dropped lines %q; want raf, 1", cut["arm"], cut["dropped lines"])
				}
				wantCells := []struct{ heading, metric, arm, want string }{
					{"## Pack use", "pack read before the first edit", "file", "1 of 1 (n=1)"},
					{"## Pack use", "spans reached before the first edit, strict share, median", "file", "50% (n=1)"},
					{"## Pack use", "spans reached before the first edit, strict share, pooled", "file", "50% (n=1)"},
					{"## Pack use", "spans reached in the first work turn, strict share, pooled", "file", "43%"},
					{"## Pack use", "forks reaching half their spans (strict) before the first edit", "file", "1 of 1 (n=1)"},
					{"## Pack use", "spans reached before the first edit, strict share, median", "inline", "n/a"},
					{"## Pack use", "spans reached in the first work turn, file-level share, pooled", "inline", "n/a"},
					{"## Arm comparison", "forks with 3+ parallel calls in the first work turn, share", "file", "50%"},
					{"## Arm comparison", "exploration calls, raw, median per card", "file", "4.5"},
					{"## Arm comparison", "exploration calls, raw, pooled per card", "file", "4.33"},
					{"## Arm comparison", "exploration calls, net, median per card", "file", "3.75"},
					{"## Arm comparison", "turns, median per card", "file", "3.75"},
					{"## Arm comparison", "output tokens, median per card", "file", "3750"},
					{"## Arm comparison", "calls before the first edit, net, median per card", "file", "2 (n=1)"},
				}
				for _, want := range wantCells {
					if got := cell(t, report, want.heading, want.metric, want.arm); got != want.want {
						t.Errorf("%s: %s, arm %s = %q, want %q", want.heading, want.metric, want.arm, got, want.want)
					}
				}
				for _, row := range tableRows(t, report, "## Pack use") {
					if row["none"] != "n/a" {
						t.Errorf("pack use %q, arm none = %q, want n/a", row["metric"], row["none"])
					}
				}
				for _, row := range tableRows(t, report, "## Arm comparison") {
					if strings.Contains(row["metric"], "per card") && row["unknown"] != "n/a" {
						t.Errorf("arm comparison %q, arm unknown = %q, want n/a", row["metric"], row["unknown"])
					}
				}
				quartiles := rowWhere(t, tableRows(t, report, "## Exploration quartiles"), "arm", "file")
				if got := []string{quartiles["n"], quartiles["min"], quartiles["q1"], quartiles["median"], quartiles["q3"], quartiles["max"]}; !slices.Equal(got, []string{"2", "3.5", "3.5", "4", "4", "4"}) {
					t.Errorf("file arm quartile row = %v, want n=2 and 3.5 3.5 4 4 4", got)
				}
				for _, heading := range []string{"Pack correctness at batch start", "Plan glyph use"} {
					if strings.Contains(report, heading) {
						t.Errorf("report holds the %q section although its flag is not given", heading)
					}
				}
				fullReport = report
			}},
		{name: "a second run replaces the first report with an identical one",
			prepare: func(t *testing.T, d *auditDirs) []string {
				writeFile(t, d.out, "replace me")
				return fullArgs
			},
			check: func(t *testing.T, d auditDirs, report string) {
				if withoutGenerated(fullReport) != withoutGenerated(report) {
					t.Errorf("the two reports differ beyond the Generated line:\n%s\n---\n%s", fullReport, report)
				}
			}},
		{name: "runs keeps only the named run's forks",
			prepare: func(t *testing.T, d *auditDirs) []string { return []string{"--runs", "alpha"} },
			check: func(t *testing.T, d auditDirs, report string) {
				if !strings.Contains(report, "- Forks kept: 3\n") {
					t.Errorf("want 3 forks kept:\n%s", report)
				}
				if !strings.Contains(report, "Arms with no forks: card, inline, none, unknown.") {
					t.Errorf("report does not name the arms with no forks:\n%s", report)
				}
				if strings.Contains(report, "Card arm:") {
					t.Errorf("report holds a card arm note although no card fork is in it:\n%s", report)
				}
				for _, agent := range []string{"agent-finline", "agent-fnone", "agent-funknown", "agent-fcard", "agent-rafcut"} {
					if strings.Contains(report, agent) {
						t.Errorf("report holds %s from the other run", agent)
					}
				}
				for _, heading := range []string{"## Pack use", "## Arm comparison"} {
					if header := tableCells(t, report, heading)[0]; !slices.Equal(header, []string{"metric", "file", "raf"}) {
						t.Errorf("%s columns = %v, want metric, file, raf", heading, header)
					}
				}
				for _, heading := range []string{"## Samples", "## Exploration quartiles"} {
					for _, row := range tableRows(t, report, heading) {
						if arm := row["arm"]; arm != "file" && arm != "raf" {
							t.Errorf("%s has a row for arm %s with no forks", heading, arm)
						}
					}
				}
			}},
		{name: "until bounds the modification window",
			prepare: func(t *testing.T, d *auditDirs) []string {
				return []string{"--since", "2026-10-13", "--until", "2026-10-14T09:04:40Z"}
			},
			check: func(t *testing.T, d auditDirs, report string) {
				if !strings.Contains(report, "- Forks kept: 3\n") {
					t.Errorf("want 3 forks kept:\n%s", report)
				}
				if strings.Contains(report, "agent-finline") {
					t.Errorf("report holds a fork modified after the bound")
				}
			}},
	}
	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) {
			step.check(t, d, auditReport(t, d, step.prepare(t, &d)...))
		}) {
			return
		}
	}
}

var recordsSuffixLine = regexp.MustCompile(`(?m)^RECORDS_SUFFIX="([^"]*)"`)

// recordsSuffix returns the suffix of a run's records branch.
// It reads the value from the script's variable block, so the test keeps no second copy.
func recordsSuffix(t *testing.T) string {
	t.Helper()
	script, err := os.ReadFile("forkaudit.sh")
	if err != nil {
		t.Fatalf("read forkaudit.sh: %v", err)
	}
	match := recordsSuffixLine.FindSubmatch(script)
	if match == nil {
		t.Fatal("forkaudit.sh has no RECORDS_SUFFIX line")
	}
	return string(match[1])
}

// batchFixture is one batch of a run's webster state.
type batchFixture struct {
	number    int
	cards     []string
	startSHA  string
	spawnedAt string
}

// recordsRun is one run's state history in the records repository.
type recordsRun struct {
	name string
	// kind is where the state is committed: "local" branch, "origin" remote-tracking branch or "archive" tag.
	kind    string
	batches []batchFixture
	// extraKey, when set, is a UTC second stored under a state key that is no batch.
	extraKey string
	// planCards maps a path under the plan directory to the card's content.
	planCards map[string]string
}

// stateText renders run's webster state file.
func stateText(t *testing.T, run recordsRun) string {
	t.Helper()
	batches := map[string]any{}
	for _, batch := range run.batches {
		batches[strconv.Itoa(batch.number)] = map[string]any{"cards": batch.cards, "startSha": batch.startSHA, "spawnedAt": batch.spawnedAt}
	}
	state := map[string]any{"batches": batches}
	if run.extraKey != "" {
		state["note"] = run.extraKey
	}
	text, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	return string(text)
}

// recordsRepo builds a records repository holding each run's state under the run's records ref.
// Each run's commit has main's initial commit as its parent, so no run's history holds another run's state.
// One fast-import stream writes every commit and ref, so the build costs two git processes however many runs it holds.
func recordsRepo(t *testing.T, runs []recordsRun) string {
	t.Helper()
	dir := tempDir(t)
	statePath := path.Join(lymdirs.LymDirName, "webster", "state.json")
	suffix := recordsSuffix(t)
	const committer = "committer Forkaudit Test <forkaudit@example.invalid> 1760400000 +0000\n"
	var stream strings.Builder
	writeData := func(text string) { fmt.Fprintf(&stream, "data %d\n%s\n", len(text), text) }
	stream.WriteString("commit refs/heads/main\nmark :1\n" + committer)
	writeData("initial")
	for _, run := range runs {
		var ref string
		switch run.kind {
		case "local":
			ref = "refs/heads/" + run.name + suffix
		case "origin":
			ref = "refs/remotes/origin/" + run.name + suffix
		case "archive":
			ref = "refs/tags/archive/" + run.name + "/final"
		default:
			t.Fatalf("unknown records ref kind %q", run.kind)
		}
		stream.WriteString("commit " + ref + "\n" + committer)
		writeData("state of " + run.name)
		stream.WriteString("from :1\nM 100644 inline " + statePath + "\n")
		writeData(stateText(t, run))
		for name, content := range run.planCards {
			stream.WriteString("M 100644 inline " + path.Join(lymdirs.LymDirName, "plan", name) + "\n")
			writeData(content)
		}
	}
	gitkit.Git(t, dir, "init", "-b", "main")
	importer := exec.Command("git", "fast-import", "--quiet")
	importer.Dir = dir
	importer.Stdin = strings.NewReader(stream.String())
	if output, err := importer.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import in %s: %v; output: %s", dir, err, output)
	}
	return dir
}

// forkStart returns the first-line timestamp of a fork fixture.
func forkStart(t *testing.T, fixture string) time.Time {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", fixture+".jsonl"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	start, err := time.Parse(time.RFC3339, firstTimestamp.FindStringSubmatch(string(raw))[1])
	if err != nil {
		t.Fatalf("parse the first timestamp of %s: %v", fixture, err)
	}
	return start
}

// traceSpec is one begin-batch trace line of a fork's worktree.
type traceSpec struct {
	batch  int
	layout string
	// before is how long before the fork's start the line was logged; negative means after.
	before time.Duration
}

// traceTimeLayout is the time format of a trace line, written with a local UTC offset.
const traceTimeLayout = "2006-01-02T15:04:05.000-07:00"

// traceLine renders a `webster: kickstart pack` trace line logged spec.before ahead of start, with a local UTC offset.
func traceLine(start time.Time, spec traceSpec) string {
	logged := start.Add(-spec.before).In(time.FixedZone("local", 2*3600))
	return fmt.Sprintf(`time=%s level=INFO msg="webster: kickstart pack" trace=abc batch=%d kickstart_pack=on resolved=1 unresolved=0 pack_layout=%s`,
		logged.Format(traceTimeLayout), spec.batch, spec.layout)
}

// cardPackLine renders a `webster: card pack` trace line logged after start, with a local UTC offset.
func cardPackLine(start time.Time, after time.Duration) string {
	logged := start.Add(after).In(time.FixedZone("local", 2*3600))
	return fmt.Sprintf(`time=%s level=INFO msg="webster: card pack" trace=abc card=1 resolved=1 unresolved=1`, logged.Format(traceTimeLayout))
}

// writeTrace writes a trace file with a header record and lines into the logs directory of the worktree <hub>/<run>.
func writeTrace(t *testing.T, hub, run string, lines []string) {
	t.Helper()
	content := "command=lym argv=webster trace=abc pid=1 worktree_root=" + filepath.Join(hub, run) + "\n" + strings.Join(lines, "\n") + "\n"
	writeFile(t, filepath.Join(hub, run, lymdirs.DotLymDirName, "logs", "trace-20261014T090000Z-abc-1.log"), content)
}

// traceCase is one fork with its run's records and trace file, and the cells its report row must hold.
type traceCase struct {
	fixture string
	// run names the fork's run, its records branch and its agent: agent-<run>.
	run string
	// kind is the records ref kind of the run's state; empty means the run has no records refs.
	kind  string
	batch int
	// spawnLead is how long before the fork's first line the batch spawned; zero means 3 seconds.
	spawnLead time.Duration
	// extraOnly keeps the spawn second under a non-batch state key and holds no batch.
	extraOnly bool
	// noTraceFile leaves the worktree without a trace file.
	noTraceFile bool
	trace       []traceSpec
	// cardPacks is how many `webster: card pack` lines the trace file holds, each logged 1 second after the fork's start.
	cardPacks int
	// want maps per-fork table columns to the expected cells.
	want map[string]string
}

// traceRow is a set of trace cases and what the report over every case's fork must hold for them.
type traceRow struct {
	name  string
	cases []traceCase
	// wantReport lists substrings of the report.
	wantReport []string
	// wantNotReport lists substrings the report lacks.
	wantNotReport []string
}

// TestForkauditTraceCrossCheck runs the script once over one hub and records repository holding every case's fork.
// It then runs it again over one of those forks with no records repository.
// Every case's fork is in its own run, so a case's per-fork row depends on that run's records and trace file alone.
func TestForkauditTraceCrossCheck(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	oneLine := func(layout string) []traceSpec {
		return []traceSpec{{batch: 1, layout: layout, before: 1500 * time.Millisecond}}
	}
	rows := []traceRow{
		{name: "agreeing layouts", cases: []traceCase{
			{fixture: "fork-raf", run: "ra", kind: "local", batch: 1, trace: oneLine("inline"),
				want: map[string]string{"arm": "raf", "batch": "1", "trace": "inline", "cross-check": "agrees"}},
			{fixture: "fork-file", run: "rb", kind: "local", batch: 1, trace: oneLine("file"),
				want: map[string]string{"arm": "file", "batch": "1", "trace": "file", "cross-check": "agrees", "card packs": "-"}},
			{fixture: "fork-none", run: "rc", kind: "local", batch: 1, trace: oneLine("none"),
				want: map[string]string{"arm": "none", "batch": "1", "trace": "none", "cross-check": "agrees"}},
		}},
		{name: "disagreeing layouts keep the prompt's arm", cases: []traceCase{
			{fixture: "fork-file", run: "rd", kind: "local", batch: 1, trace: oneLine("inline"),
				want: map[string]string{"arm": "file", "trace": "inline", "cross-check": "disagrees"}},
			{fixture: "fork-file-noedit", run: "re", kind: "local", batch: 1, trace: oneLine("perhand"),
				want: map[string]string{"arm": "file", "trace": "perhand", "cross-check": "disagrees"}},
		}, wantReport: []string{"- agent-rd (rd): arm file, trace inline", "- agent-re (re): arm file, trace perhand"}},
		{name: "unknown forks take a new layout as their arm or stay unknown", cases: []traceCase{
			{fixture: "fork-unknown", run: "rf", kind: "local", batch: 1, trace: oneLine("perhand"),
				want: map[string]string{"arm": "trace:perhand", "trace": "perhand", "cross-check": "trace arm"}},
			{fixture: "fork-unknown", run: "rg", kind: "local", batch: 1, trace: oneLine("raf"),
				want: map[string]string{"arm": "unknown", "trace": "raf", "cross-check": "unrecognized"}},
			{fixture: "fork-unknown", run: "rh", kind: "local", batch: 1, trace: oneLine("unknown"),
				want: map[string]string{"arm": "unknown", "trace": "unknown", "cross-check": "unrecognized"}},
			{fixture: "fork-unknown", run: "ri", kind: "local", batch: 1, trace: oneLine("a|b"),
				want: map[string]string{"arm": "unknown", "trace": "a|b", "cross-check": "unrecognized"}},
		}, wantReport: []string{"Unrecognized trace values: a|b, raf, unknown."}},
		{name: "the last trace line before the fork's start counts", cases: []traceCase{
			{fixture: "fork-file", run: "rj", kind: "local", batch: 1,
				trace: []traceSpec{{batch: 1, layout: "file", before: 2 * time.Second}, {batch: 1, layout: "inline", before: -2 * time.Second}},
				want:  map[string]string{"trace": "file", "cross-check": "agrees"}},
			{fixture: "fork-file-noedit", run: "rk", kind: "local", batch: 1,
				trace: []traceSpec{{batch: 1, layout: "file", before: -2 * time.Second}},
				want:  map[string]string{"batch": "1", "trace": "-", "cross-check": "-"}},
			{fixture: "fork-raf", run: "rl", kind: "local", batch: 1,
				trace: []traceSpec{{batch: 2, layout: "none", before: time.Second}},
				want:  map[string]string{"batch": "1", "trace": "-", "cross-check": "-"}},
		}},
		{name: "runs sharing a spawn second resolve to their own batches", cases: []traceCase{
			{fixture: "fork-raf", run: "alpha", kind: "local", batch: 1, trace: oneLine("inline"),
				want: map[string]string{"batch": "1", "trace": "inline", "cross-check": "agrees"}},
			{fixture: "fork-raf", run: "beta", kind: "local", batch: 2, trace: []traceSpec{{batch: 2, layout: "none", before: 1500 * time.Millisecond}},
				want: map[string]string{"batch": "2", "trace": "none", "cross-check": "disagrees"}},
		}},
		{name: "batches under an origin branch and an archive tag resolve", cases: []traceCase{
			{fixture: "fork-file", run: "rm", kind: "origin", batch: 4, trace: []traceSpec{{batch: 4, layout: "file", before: time.Second}},
				want: map[string]string{"batch": "4", "cross-check": "agrees"}},
			{fixture: "fork-raf", run: "rn", kind: "archive", batch: 5, trace: []traceSpec{{batch: 5, layout: "inline", before: time.Second}},
				want: map[string]string{"batch": "5", "cross-check": "agrees"}},
		}},
		{name: "an unmatched spawn second gives no cross-check", cases: []traceCase{
			{fixture: "fork-file", run: "ro", kind: "local", batch: 1, spawnLead: 20 * time.Second, trace: oneLine("file"),
				want: map[string]string{"batch": "-", "trace": "-", "cross-check": "-"}},
			{fixture: "fork-raf", run: "rp", kind: "local", extraOnly: true, trace: oneLine("inline"),
				want: map[string]string{"batch": "-", "trace": "-", "cross-check": "-"}},
			{fixture: "fork-none", run: "rq", trace: oneLine("none"),
				want: map[string]string{"batch": "-", "trace": "-", "cross-check": "-"}},
		}},
		{name: "a worktree without a trace file is not cross-checked", cases: []traceCase{
			{fixture: "fork-file", run: "rr", kind: "local", batch: 1, noTraceFile: true,
				want: map[string]string{"batch": "-", "trace": "-", "cross-check": "-"}},
		}},
		{name: "the card arm reads its spans from card-pack results and counts its card pack lines", cases: []traceCase{
			{fixture: "fork-card", run: "rt", kind: "local", batch: 1, cardPacks: 2, trace: oneLine("card"),
				want: map[string]string{
					"arm": "card", "trace": "card", "cross-check": "agrees", "card packs": "2/2", "spans": "3", "strict before edit": "1",
					"strict in first turn": "-", "calls before edit": "3", "net before edit": "2", "net exploration": "2",
				}},
		}, wantReport: []string{
			"Card arm: a span counts as reached when read after the card-pack call that lists it",
			"Card arm: the first work turn reads card files only",
			"Card arm: strict before edit and file-level before edit use the window",
		}, wantNotReport: []string{"- agent-rt (rt): card-pack calls"}},
		{name: "a card fork whose trace says file disagrees", cases: []traceCase{
			{fixture: "fork-card", run: "ru", kind: "local", batch: 1, cardPacks: 2, trace: oneLine("file"),
				want: map[string]string{"arm": "card", "trace": "file", "cross-check": "disagrees"}},
		}},
		{name: "a card fork with no card pack line traced is listed with the two counts", cases: []traceCase{
			{fixture: "fork-card", run: "rv", kind: "local", batch: 1, trace: oneLine("card"),
				want: map[string]string{"card packs": "2/0"}},
		}, wantReport: []string{"Card pack disagreements:", "- agent-rv (rv): card-pack calls 2, traced 0"}},
		{name: "a card fork without a trace file has no card pack count", cases: []traceCase{
			{fixture: "fork-card", run: "rw", kind: "local", batch: 1, noTraceFile: true,
				want: map[string]string{"card packs": "2/-"}},
		}, wantNotReport: []string{"- agent-rw (rw): card-pack calls"}},
		{name: "a card fork whose batch does not resolve still counts its card pack lines", cases: []traceCase{
			{fixture: "fork-card", run: "rx", kind: "local", batch: 1, spawnLead: 20 * time.Second, cardPacks: 2, trace: oneLine("card"),
				want: map[string]string{"batch": "-", "card packs": "2/2"}},
		}},
	}
	d := newAuditDirs(t)
	var forks []forkFixture
	var runs []recordsRun
	for _, row := range rows {
		for _, c := range row.cases {
			forks = append(forks, forkFixture{fixture: c.fixture, run: c.run, session: "s-" + c.run, agent: c.run})
			start := forkStart(t, c.fixture)
			if c.kind != "" {
				lead := c.spawnLead
				if lead == 0 {
					lead = 3 * time.Second
				}
				spawned := start.Add(-lead).UTC().Format("2006-01-02T15:04:05Z")
				run := recordsRun{name: c.run, kind: c.kind}
				if c.extraOnly {
					run.extraKey = spawned
				} else {
					run.batches = []batchFixture{{number: c.batch, cards: []string{"01-alpha"}, startSHA: sha, spawnedAt: spawned}}
				}
				runs = append(runs, run)
			}
			if !c.noTraceFile {
				var lines []string
				for _, spec := range c.trace {
					lines = append(lines, traceLine(start, spec))
				}
				for range c.cardPacks {
					lines = append(lines, cardPackLine(start, time.Second))
				}
				writeTrace(t, d.hub, c.run, lines)
			}
		}
	}
	placeForks(t, d.projects, d.hub, forks)
	report := auditReport(t, d, "--since", "2026-10-13", "--records", recordsRepo(t, runs))
	// A fork counts as cross-checked once a trace layout is found for it, agreeing with its arm or not;
	// a fork with no trace file, no resolved batch or no trace line before its start does not.
	samples := tableRows(t, report, "## Samples")
	for arm, want := range map[string]string{"raf": "4", "file": "5", "none": "1", "card": "3", "trace:perhand": "1", "unknown": "3"} {
		if got := rowWhere(t, samples, "arm", arm)["cross-checked"]; got != want {
			t.Errorf("arm %s cross-checked = %q, want %q", arm, got, want)
		}
	}
	perFork := tableRows(t, report, "## Per-fork")
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for _, c := range row.cases {
				fork := rowWhere(t, perFork, "agent", "agent-"+c.run)
				for column, want := range c.want {
					if fork[column] != want {
						t.Errorf("%s: %s = %q, want %q", c.run, column, fork[column], want)
					}
				}
			}
			for _, want := range row.wantReport {
				if !strings.Contains(report, want) {
					t.Errorf("report lacks %q:\n%s", want, report)
				}
			}
			for _, notWant := range row.wantNotReport {
				if strings.Contains(report, notWant) {
					t.Errorf("report holds %q:\n%s", notWant, report)
				}
			}
		})
	}
	// A missing records directory disables the cross-check of a fork the run above cross-checked.
	noRecords := auditReport(t, d, "--runs", "rb", "--records", filepath.Join(tempDir(t), "absent-records"))
	if !strings.Contains(noRecords, "- No cross-check: records repo ") {
		t.Errorf("report with no records directory lacks the no-cross-check line:\n%s", noRecords)
	}
	fork := rowWhere(t, tableRows(t, noRecords, "## Per-fork"), "agent", "agent-rb")
	for _, column := range []string{"batch", "trace", "cross-check"} {
		if fork[column] != "-" {
			t.Errorf("agent-rb %s = %q with no records directory, want -", column, fork[column])
		}
	}
}

func TestForkauditPlanSection(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	d := newAuditDirs(t)
	records := recordsRepo(t, []recordsRun{
		{name: "alpha", kind: "local", planCards: map[string]string{
			"00-overview.md": "# Plan\n\n**Edit:**\n- `internal/ignored#One`\n",
			"01-alpha.md": "# Card 1\n\n**Create:**\n- `pkg/new.go`\n- `plan:pkg#Added` -> `func Added()`\n\n" +
				"**Edit:**\n- `pkg/a.go`\n- `internal/x#Thing`\n\n**Uses:**\n- `internal/y#Helper`\n- `internal/dir/`\n\n" +
				"**Verify:**\n- `lym gate test ./pkg`\n",
			"02-beta.md": "# Card 2\n\n**Edit:**\n- `internal/x#Thing`\n- `internal/z#Other`\n- `internal/z#Third`\n- `docs/overview.md`\n",
		}},
		{name: "alpha-two", kind: "local"},
	})
	placeForks(t, d.projects, d.hub, []forkFixture{
		{fixture: "fork-file", run: "alpha", session: "s-alpha", agent: "ffile"},
		{fixture: "fork-raf", run: "alpha", session: "s-alpha", agent: "fraf"},
		{fixture: "plan-writer-main", run: "alpha", session: "s-a-main", topLevel: true},
		{fixture: "plan-writer-tie", run: "alpha", session: "s-b-tie", topLevel: true},
		{fixture: "plan-writer-minor", run: "alpha", session: "s-c-minor", topLevel: true},
		{fixture: "fork-inline", run: "alpha-two", session: "s-two", agent: "finline"},
		{fixture: "plan-writer-main", run: "alpha-two", session: "s-two", agent: "pwmain"},
		{fixture: "fork-none", run: "gamma", session: "s-gamma", agent: "fnone"},
	})
	report := auditReport(t, d, "--since", "2026-10-13", "--records", records, "--plan")
	if header := tableCells(t, report, "### Reference kinds per card, median")[0]; !slices.Equal(header, []string{"kind", "file", "raf"}) {
		t.Errorf("reference table columns = %v, want kind, file, raf: only run alpha is counted", header)
	}
	kinds := tableRows(t, report, "### Reference kinds per card, median")
	for kind, want := range map[string]string{"glyph references": "2.5", "plan: handles": "0.5", "bare files": "1.5", "bare directories": "0.5"} {
		row := rowWhere(t, kinds, "kind", kind)
		if row["file"] != want || row["raf"] != want {
			t.Errorf("%s per card = file %q, raf %q; want %q for both arms", kind, row["file"], row["raf"], want)
		}
	}
	writers := tableRows(t, report, "### Plan writers, per arm")
	for metric, want := range map[string]string{
		"plan writers": "1", "quarry calls, pooled": "3", "quarry calls, median per writer": "3",
		"greps, pooled": "3", "greps, median per writer": "3", "reads, pooled": "5", "reads, median per writer": "5",
	} {
		row := rowWhere(t, writers, "metric", metric)
		if row["file"] != want || row["raf"] != want {
			t.Errorf("%s = file %q, raf %q; want %q for both arms", metric, row["file"], row["raf"], want)
		}
	}
	for _, want := range []string{"- run alpha-two: no plan-writer session found\n", "- run gamma: no records commit found\n"} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks the line %q:\n%s", want, report)
		}
	}
}
