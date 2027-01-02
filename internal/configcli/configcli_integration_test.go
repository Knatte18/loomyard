// configcli_integration_test.go holds the end-to-end tests of configcli.
// They drive the real fabric command through clihelp.Execute over a hubforge.CopyHub fixture.

package configcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConfigOverRealHub drives configuration edits through a real hub with one pair.
// Its steps run in order on one hub and pair, so the hub is built once.
// It does not call t.Parallel: it changes FABRIC_SKIP_GIT and FABRIC_SKIP_PUSH, and t.Setenv panics under t.Parallel;
// one step also installs the process-global beam mode reader, which a nil reader replaces on that step's cleanup.
func TestConfigOverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	const slug = "config-hub-test"

	// The fixture already holds every registered module's config at BoardDir;
	// the repo-wide fabric.yaml is there too,
	// and the records-side primary sits on its RecordsBranchName-suffixed branch.
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})

	// The new pair needs its junctions, wired by the name-set in the real repo-wide fabric.yaml:
	// without them its worktree has no _lym for a config edit.
	if _, err := h.Topology.Add(h.Location, slug, fabricengine.AddOptions{SkipPush: true}); err != nil {
		t.Fatalf("Topology.Add(%q): %v", slug, err)
	}
	codeWorktreePath := fabricengine.WorktreePath(h.Location, slug)
	fabricWorktreePath := fabricengine.RecordsWorktreePath(h.Location, slug)
	boardDir := fabriclayout.BoardDir(h.Location.HubPath)

	// Clear FABRIC_SKIP_GIT and FABRIC_SKIP_PUSH so the commits are real rather than silent no-ops.
	t.Setenv("FABRIC_SKIP_GIT", "")
	t.Setenv("FABRIC_SKIP_PUSH", "")

	if !t.Run("per-worktree edit is synced into the fabric worktree and the code side stays pristine", func(t *testing.T) {
		codeLayout, err := lymcwd.Resolve(codeWorktreePath)
		if err != nil {
			t.Fatalf("lymcwd.Resolve(%q): %v", codeWorktreePath, err)
		}

		// The edit is a task session's own.
		// Its sync runs the fabric command without a parent, and so passes the role guard.
		t.Setenv(agentname.StrandNameEnv, "ly:"+slug+":weaver")

		// loom is per-worktree, so this exercises the fabric-sync path.
		validYAML := "friction:\n  timeout_min: 60\n"
		fakeEdit := func(path string) error {
			return os.WriteFile(path, []byte(validYAML), 0o644)
		}

		// The real sync's detached push cannot run in-process, so the injected sync commits instead.
		injectedSync := func(w io.Writer) int {
			return clihelp.ExecuteIn(fabriccli.Command(), codeWorktreePath, w, []string{"commit"})
		}

		var out bytes.Buffer
		code := dispatch(codeLayout, &out, []string{"loom"}, fakeEdit, injectedSync, nil, false, nil, nil, "", nil, true, "")
		if code != 0 {
			t.Errorf("dispatch() = %d; want 0; output: %s", code, out.String())
		}

		configRelPath := configengine.ConfigFile(".", "loom")
		configPath := filepath.Join(fabricWorktreePath, configRelPath)
		// git always uses forward slashes.
		configRelPathForGit := strings.ReplaceAll(configRelPath, "\\", "/")

		configContent, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("failed to read config file from fabric worktree at %s: %v", configPath, err)
		}
		if string(configContent) != validYAML {
			t.Errorf("loom config content mismatch; got %q, want %q", string(configContent), validYAML)
		}

		cmd := exec.Command("git", "ls-files", configRelPathForGit)
		cmd.Dir = fabricWorktreePath
		lsFilesOut, err := cmd.Output()
		if err != nil {
			t.Fatalf("git ls-files failed: %v", err)
		}
		if !strings.Contains(string(lsFilesOut), configRelPathForGit) {
			t.Errorf("config file not tracked in fabric worktree; git ls-files output: %q", string(lsFilesOut))
		}

		cmd = exec.Command("git", "ls-files")
		cmd.Dir = codeWorktreePath
		allFilesOut, err := cmd.Output()
		if err != nil {
			t.Fatalf("code-side git ls-files failed: %v", err)
		}
		if strings.Contains(string(allFilesOut), "_lym") {
			t.Errorf("_lym should be excluded from code-side git tracking; git ls-files output: %q", string(allFilesOut))
		}

		outStr := out.String()
		if !strings.Contains(outStr, "edited and synced") {
			t.Errorf("dispatch output missing success message; got %q", outStr)
		}
		var env map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(outStr)), &env); err != nil {
			t.Fatalf("dispatch output is not valid JSON: %v; got %q", err, outStr)
		}
		if ok, _ := env["ok"].(bool); !ok {
			t.Errorf("dispatch output envelope ok = %v; want true; got %q", env["ok"], outStr)
		}
		if module, _ := env["module"].(string); module != "loom" {
			t.Errorf("dispatch output envelope module = %q; want \"loom\"; got %q", module, outStr)
		}
	}) {
		return
	}

	rows := []struct {
		module string
		set    string
		want   string
	}{
		{module: "board", set: "labels.x=desc", want: "x: desc"},
		{module: "fabric", set: "branch_prefix=x", want: "branch_prefix: x"},
	}
	// A hub-wide write is refused from a pair and from a slug-bearing session;
	// so the writes below run from the prime with no strand name.
	t.Setenv(agentname.StrandNameEnv, "")
	primeWorktreePath := h.PrimeWorktree()

	guardRows := []struct {
		name   string
		module string
		// layer is the --layer value; empty writes the module's own file.
		layer    string
		set      string
		cwd      string
		strand   string
		wantCode int
		wantErr  string
		// wantWritten is the text the checked file gains on an allowed write.
		wantWritten string
		// seed is text written to the checked file before the write; the file's earlier bytes return at cleanup.
		seed string
		// unset is a key the row removes with --unset, in place of set.
		unset string
	}{
		{name: "prime under the hub orch's name is refused setting an action's script", module: "action", layer: "default", set: "scripts.deploy.command=./deploy.sh", cwd: primeWorktreePath, strand: "ly:orch", wantCode: 1, wantErr: "outside any lym session"},
		{name: "a run session is refused setting an action's script in its local layer", module: "action", layer: "local", set: "scripts.deploy.command=./deploy.sh", cwd: codeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "outside any lym session"},
		{name: "prime under no strand name is allowed setting an action's script", module: "action", layer: "default", set: "scripts.deploy.command=./deploy.sh", cwd: primeWorktreePath, wantWritten: "command: ./deploy.sh"},
		{name: "prime under the hub orch's name is refused unsetting an action's script", module: "action", layer: "default", unset: "scripts.deploy", cwd: primeWorktreePath, strand: "ly:orch", wantCode: 1, wantErr: "outside any lym session"},
		{name: "prime under the hub orch's name is refused setting the tent switch for gates", module: "tent", layer: "default", set: "gates=true", cwd: primeWorktreePath, strand: "ly:orch", wantCode: 1, wantErr: "outside any lym session"},
		{name: "a run session is refused setting the tent switch for agents", module: "tent", set: "agents=[burler]", cwd: codeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "outside any lym session"},
		{name: "prime under no strand name is allowed setting the kinds of agent in tents", module: "tent", set: "agents=[burler]", cwd: primeWorktreePath, wantWritten: "burler"},
		{name: "a kind of agent lym does not start is refused naming the kinds", module: "tent", set: "agents=[reviewer]", cwd: primeWorktreePath, wantCode: 1, wantErr: "pr-reviewer"},
		{name: "task pair is refused naming the prime", module: "board", set: "labels.guard=desc", cwd: codeWorktreePath, wantCode: 1, wantErr: "prime worktree"},
		{name: "task pair is refused setting landing's deploy", module: "landing", set: "deploy=./update-plugins.sh", cwd: codeWorktreePath, wantCode: 1, wantErr: "prime worktree"},
		{name: "prime under a slug-bearing strand name is refused", module: "board", set: "labels.guard=desc", cwd: primeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "task session"},
		{name: "prime under the hub orch's slug-free name is allowed", module: "board", set: "labels.guard=desc", cwd: primeWorktreePath, strand: "ly:orch", wantWritten: "guard: desc"},
		{name: "prime under the hub orch's name is refused setting the logins intake trusts", module: "board", set: "intake_trusted_logins=[work-login]", cwd: primeWorktreePath, strand: "ly:orch", wantCode: 1, wantErr: "outside any lym session"},
		{name: "prime under no strand name is allowed setting the logins intake trusts", module: "board", set: "intake_trusted_logins=[work-login]", cwd: primeWorktreePath, wantWritten: "work-login"},
		{name: "task pair is refused writing a machine file naming the prime", module: "gate", layer: "machine", set: "tier_parallel.tier0=8", cwd: codeWorktreePath, wantCode: 1, wantErr: "prime worktree"},
		{name: "an autonomy_cells verdict its row does not allow is refused naming the allowed verdicts", module: "beam", layer: "default", set: "autonomy_cells.queue-move@off=lym", cwd: primeWorktreePath, wantCode: 1, wantErr: "operator, orch"},
		{name: "a task strand's worktree-layer autonomy_cells write is refused naming the operator", module: "beam", layer: "worktree", set: "autonomy_cells.queue-move@off=operator", cwd: codeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "the operator runs the write"},
		{name: "a task strand is refused setting the autonomy level in its worktree's file", module: "beam", layer: "worktree", set: "autonomy=on", cwd: codeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "beam.autonomy is refused"},
		{name: "a task strand is refused setting the autonomy level in the prime's local file", module: "beam", layer: "local", set: "autonomy=on", cwd: primeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "beam.autonomy is refused"},
		{name: "a task strand is refused unsetting the autonomy level in its worktree's file", module: "beam", layer: "worktree", unset: "autonomy", cwd: codeWorktreePath, strand: "ly:" + slug + ":weaver", wantCode: 1, wantErr: "beam.autonomy is refused"},
		{name: "a beam orch's worktree-layer autonomy_cells write is allowed", module: "beam", layer: "worktree", set: "autonomy_cells.queue-move@off=operator", cwd: codeWorktreePath, strand: "ly:" + slug + ":orch", wantWritten: "queue-move@off: operator"},
		// The entry of the removed deploy row sorts first and is skipped, so the refusal is the one of the second entry.
		{name: "a write over a file holding a refused autonomy_cells verdict is refused", module: "beam", layer: "default", set: "autonomy=on", seed: "autonomy_cells: {deploy@on: operator, queue-move@on: lym}\n", cwd: primeWorktreePath, wantCode: 1, wantErr: "operator, orch"},
	}
	for _, row := range guardRows {
		t.Run("hub-wide write guard: "+row.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, row.strand)
			checkedFile := configengine.ConfigFile(boardDir, row.module)
			switch row.layer {
			case string(configengine.LayerWorktree):
				// A worktree write syncs fabric; the push it would spawn cannot run in-process.
				t.Setenv("FABRIC_SKIP_PUSH", "1")
				checkedFile = configengine.ConfigFile(row.cwd, row.module)
			case string(configengine.LayerLocal):
				checkedFile = configengine.LocalFile(row.cwd, row.module)
			}
			if row.seed != "" {
				earlier, err := os.ReadFile(checkedFile)
				if err != nil {
					t.Fatalf("read %s: %v", checkedFile, err)
				}
				t.Cleanup(func() {
					if err := os.WriteFile(checkedFile, earlier, 0o644); err != nil {
						t.Errorf("restore %s: %v", checkedFile, err)
					}
				})
				if err := os.WriteFile(checkedFile, append(slices.Clone(earlier), row.seed...), 0o644); err != nil {
					t.Fatalf("seed %s: %v", checkedFile, err)
				}
			}
			args := []string{row.module, "--set", row.set}
			if row.unset != "" {
				args = []string{row.module, "--unset", row.unset}
			}
			if row.layer != "" {
				args = append(args, "--layer", row.layer)
			}
			if row.layer == string(configengine.LayerMachine) {
				checkedFile = configengine.MachineFile(boardDir, row.module)
			}
			// A machine file is absent until a write makes it, and reads as empty bytes until then.
			readChecked := func() []byte {
				data, err := os.ReadFile(checkedFile)
				if err != nil && !(row.layer != "" && os.IsNotExist(err)) {
					t.Fatalf("read %s: %v", checkedFile, err)
				}
				return data
			}
			before := readChecked()

			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), row.cwd, &out, args); code != row.wantCode {
				t.Fatalf("lym config %s = %d; want %d; output: %s", strings.Join(args, " "), code, row.wantCode, out.String())
			}
			after := readChecked()
			if row.wantCode != 0 {
				assertJSONErrContains(t, out.String(), row.wantErr)
				if !bytes.Equal(before, after) {
					t.Errorf("%s changed on a refused write; got %q", checkedFile, after)
				}
				return
			}
			if !strings.Contains(string(after), row.wantWritten) {
				t.Errorf("%s lacks the allowed write %q; got %q", checkedFile, row.wantWritten, after)
			}
			// An autonomy_cells write re-renders the board, whose files stay untracked until the board's pusher commits them;
			// the steps after this loop want a Bolt checkout with nothing untracked.
			gitkit.Git(t, boardDir, "clean", "-fdq")
		})
	}

	t.Run("a beam window_placement set is refused in a task worktree and written in the prime", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		for _, tt := range []struct {
			name, cwd, file, layer string
			wantCode               int
		}{
			{name: "the task's worktree file", cwd: codeWorktreePath, file: configengine.ConfigFile(codeWorktreePath, "beam"), wantCode: 1},
			{name: "the task's local file", cwd: codeWorktreePath, file: configengine.LocalFile(codeWorktreePath, "beam"), layer: "local", wantCode: 1},
			{name: "the prime's local file", cwd: primeWorktreePath, file: configengine.LocalFile(primeWorktreePath, "beam"), layer: "local"},
		} {
			l, err := lymcwd.Resolve(tt.cwd)
			if err != nil {
				t.Fatalf("lymcwd.Resolve(%q): %v", tt.cwd, err)
			}
			// An absent file reads as empty bytes.
			read := func() []byte {
				data, err := os.ReadFile(tt.file)
				if err != nil && !os.IsNotExist(err) {
					t.Fatalf("read %s: %v", tt.file, err)
				}
				return data
			}
			before := read()
			// dispatch re-renders no board, so the Bolt checkout stays clean for the steps below.
			var out bytes.Buffer
			sync := (&fakeSyncTracker{}).syncFunc()
			if code := dispatch(l, &out, []string{"beam"}, nil, sync, nil, false, []string{"window_placement=next"}, nil, tt.layer, nil, false, ""); code != tt.wantCode {
				t.Fatalf("dispatch of the set (%s) = %d; want %d; output: %s", tt.name, code, tt.wantCode, out.String())
			}
			if tt.wantCode == 0 {
				if after := read(); !strings.Contains(string(after), "window_placement: next") {
					t.Errorf("%s = %q; want it to hold window_placement: next", tt.name, after)
				}
				continue
			}
			assertJSONErrContains(t, out.String(), "set run_settings beam.window_placement on the entry")
			if after := read(); !bytes.Equal(before, after) {
				t.Errorf("%s = %q after a refused set; want %q", tt.name, after, before)
			}
		}
	})

	t.Run("machine layer write from the prime writes the machine file and leaves the Bolt checkout untouched", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		headBefore := boardHead(t, boardDir)

		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), primeWorktreePath, &out, []string{"gate", "--layer", "machine", "--set", "tier_parallel.tier0=8"}); code != 0 {
			t.Fatalf("lym config gate --layer machine --set tier_parallel.tier0=8 = %d; want 0; output: %s", code, out.String())
		}
		if data, err := os.ReadFile(configengine.MachineFile(boardDir, "gate")); err != nil || string(data) != "tier_parallel:\n    tier0: \"8\"\n" {
			t.Errorf("machine gate file = %q, %v; want tier_parallel.tier0: 8", data, err)
		}
		if parent := gitkit.Git(t, boardDir, "rev-parse", "HEAD~1"); parent != headBefore {
			t.Errorf("Bolt checkout HEAD~1 = %s after a machine write; want %s, with the event record's commit alone on it", parent, headBefore)
		}
		if got := gitkit.Git(t, boardDir, "show", "--name-only", "--format=", "HEAD"); !isEventRecordCommit(got) {
			t.Errorf("HEAD in the Bolt checkout touches %q after a machine write; want only %q, or it and %q",
				got, hubevents.FileRel, hubevents.DigestFileRel)
		}
		status := exec.Command("git", "status", "--porcelain")
		status.Dir = boardDir
		statusOut, err := status.Output()
		if err != nil {
			t.Fatalf("git status in the Bolt checkout: %v", err)
		}
		if strings.TrimSpace(string(statusOut)) != "" {
			t.Errorf("Bolt checkout status = %q after a machine write; want it empty", statusOut)
		}
	})

	editorRows := []struct{ name, module, cwd, strand, wantErr string }{
		{name: "from a task pair is refused naming the prime", module: "board", cwd: codeWorktreePath, wantErr: "prime worktree"},
		{name: "under the hub orch's name is refused the action module", module: "action", cwd: primeWorktreePath, strand: "ly:orch", wantErr: "outside any lym session"},
	}
	for _, row := range editorRows {
		t.Run("hub-wide write guard: the editor "+row.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, row.strand)
			hubFile := configengine.ConfigFile(boardDir, row.module)
			before, err := os.ReadFile(hubFile)
			if err != nil {
				t.Fatalf("read hub %s.yaml: %v", row.module, err)
			}

			// The real command meets the no-terminal refusal first,
			// so this drives dispatch with a terminal answer of true to reach its hub-write guard.
			layout, err := lymcwd.Resolve(row.cwd)
			if err != nil {
				t.Fatalf("lymcwd.Resolve(%q): %v", row.cwd, err)
			}
			var out bytes.Buffer
			if code := dispatch(layout, &out, []string{row.module}, makeNeverCalledEditor(t), nil, nil, false, nil, nil, "", realHubWriteGuard(layout), true, ""); code != 1 {
				t.Fatalf("lym config %s = %d; want 1; output: %s", row.module, code, out.String())
			}
			assertJSONErrContains(t, out.String(), row.wantErr)
			if after, err := os.ReadFile(hubFile); err != nil || !bytes.Equal(before, after) {
				t.Errorf("hub %s.yaml = %q, %v after a refused edit; want it unchanged", row.module, after, err)
			}
		})
	}

	// The non-terminal inputs are a file that is no terminal and a reader that is no file;
	// a terminal input needs a real terminal, which no test has.
	t.Run("the real command refuses its editor paths when its input is not a terminal", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		loomFile := configengine.ConfigFile(codeWorktreePath, "loom")
		before, err := os.ReadFile(loomFile)
		if err != nil {
			t.Fatalf("read the worktree loom.yaml: %v", err)
		}
		regularFile, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
		if err != nil {
			t.Fatalf("create the stdin stand-in: %v", err)
		}
		defer regularFile.Close()

		for _, tt := range []struct {
			name string
			in   io.Reader
			args []string
		}{
			{name: "a regular file on a module", in: regularFile, args: []string{"loom"}},
			{name: "a reader on a module", in: strings.NewReader("1\n"), args: []string{"loom"}},
		} {
			cmd := Command()
			cmd.SetIn(tt.in)
			var out bytes.Buffer
			if code := clihelp.ExecuteIn(cmd, codeWorktreePath, &out, tt.args); code != 1 {
				t.Fatalf("lym config %s (%s) = %d; want 1; output: %s", tt.args[0], tt.name, code, out.String())
			}
			assertJSONErrContains(t, out.String(), "--print")
		}
		if after, err := os.ReadFile(loomFile); err != nil || !bytes.Equal(before, after) {
			t.Errorf("worktree loom.yaml = %q, %v after refused editor paths; want it unchanged", after, err)
		}
	})

	for _, row := range rows {
		t.Run("hub-wide "+row.module+" --set commits in the Bolt checkout", func(t *testing.T) {
			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), primeWorktreePath, &out, []string{row.module, "--set", row.set}); code != 0 {
				t.Fatalf("lym config %s --set %s = %d; output: %s", row.module, row.set, code, out.String())
			}

			hubFile := configengine.ConfigFile(boardDir, row.module)
			data, err := os.ReadFile(hubFile)
			if err != nil {
				t.Fatalf("read hub %s.yaml: %v", row.module, err)
			}
			if !strings.Contains(string(data), row.want) {
				t.Errorf("hub %s.yaml lacks %q; got %q", row.module, row.want, data)
			}

			status := exec.Command("git", "status", "--porcelain")
			status.Dir = boardDir
			statusOut, err := status.Output()
			if err != nil {
				t.Fatalf("git status in the Bolt checkout: %v", err)
			}
			if strings.TrimSpace(string(statusOut)) != "" {
				t.Errorf("Bolt checkout is dirty after the edit: %q", statusOut)
			}

			// The write's commit lies under the event record's own commit.
			if got := gitkit.Git(t, boardDir, "show", "--name-only", "--format=", "HEAD"); !isEventRecordCommit(got) {
				t.Errorf("HEAD in the Bolt checkout touches %q; want only %q, or it and %q",
					got, hubevents.FileRel, hubevents.DigestFileRel)
			}
			wantRel := strings.ReplaceAll(configengine.ConfigFileRel(row.module), "\\", "/")
			if got := gitkit.Git(t, boardDir, "show", "--name-only", "--format=", "HEAD~1"); got != wantRel {
				t.Errorf("HEAD~1 in the Bolt checkout touches %q; want only %q", got, wantRel)
			}
			assertBoardCommitUnpushed(t, boardDir, "HEAD~1")

			if _, err := os.Stat(configengine.ConfigFile(fabricWorktreePath, row.module)); !os.IsNotExist(err) {
				t.Errorf("a per-worktree %s.yaml exists; stat err = %v", row.module, err)
			}
		})
	}

	t.Run("reconcile --layer default prunes the keys the template lacks in the Bolt checkout and commits them", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		loomFile := configengine.ConfigFile(boardDir, "loom")
		current, err := os.ReadFile(loomFile)
		if err != nil {
			t.Fatalf("read the board loom.yaml: %v", err)
		}
		// loom's template holds none of the planted keys.
		planted := []string{strings.TrimRight(string(current), "\n"), "webster_fan: review-code", "plan_reviewer_fan: review-plan", "plan_fan: stale-fan"}
		before := []byte(strings.Join(planted, "\n") + "\n")
		if err := os.WriteFile(loomFile, before, 0o644); err != nil {
			t.Fatalf("plant old keys in the board loom.yaml: %v", err)
		}
		const templateEqualLenses = "lenses: {}\nfans:\n  standard: [generic, generic, correctness, error-handling, test-gaps]\n"
		if err := os.WriteFile(configengine.ConfigFile(boardDir, "lenses"), []byte(templateEqualLenses), 0o644); err != nil {
			t.Fatalf("plant a template-equal fan in the board lenses.yaml: %v", err)
		}

		// A reconcile never reads or writes a machine file, so its bytes stay as seeded through the apply below.
		const machineBytes = "slots: 1\ntier_parallel:\n  tier0: 8\n"
		machineFile := configengine.MachineFile(boardDir, "gate")
		if err := os.MkdirAll(filepath.Dir(machineFile), 0o755); err != nil {
			t.Fatalf("create the board's .lym config dir: %v", err)
		}
		if err := os.WriteFile(machineFile, []byte(machineBytes), 0o644); err != nil {
			t.Fatalf("seed the machine file: %v", err)
		}

		// A profiles file beside a template base that records an older template follows the template change,
		// and the dry run lists it as follows:
		// a key the file still holds at the base's value falls under removed and updated;
		// a value the operator set, which the template holds otherwise, falls under differs.
		profilesFile := configengine.ConfigFile(boardDir, "profiles")
		profilesOriginal, err := os.ReadFile(profilesFile)
		if err != nil {
			t.Fatalf("read the board profiles.yaml: %v", err)
		}
		baseFile := configengine.TemplateBaseFile(boardDir, "profiles")
		baseOriginal, baseErr := os.ReadFile(baseFile)
		const lightDarn = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_model: \"sonnet[medium]\"}}\n"
		const lightDarnSolo = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_fan: \"\", reviewer_model: \"sonnet[medium]\"}}\n"
		const solidDarn = "  darn:\n    loom: {code: {max_bounces: 2, hard_max_bounces: 3, reviewer_model: \"opus[medium]\"}}\n"
		const solidDarnBase = "  darn:\n    loom: {code: {max_bounces: 3, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
		const solidDarnTuned = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
		olderTemplate := strings.Replace(runprofile.ConfigTemplate(), lightDarn, lightDarnSolo, 1)
		basePlanted := strings.Replace(olderTemplate, solidDarn, solidDarnBase, 1)
		profilesPlanted := strings.Replace(olderTemplate, solidDarn, solidDarnTuned, 1)
		for path, content := range map[string]string{profilesFile: profilesPlanted, baseFile: basePlanted} {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("plant the older template state at %s: %v", path, err)
			}
		}
		restoreProfiles := sync.OnceFunc(func() {
			if err := os.WriteFile(profilesFile, profilesOriginal, 0o644); err != nil {
				t.Errorf("restore the board profiles.yaml: %v", err)
			}
			if baseErr != nil {
				if err := os.Remove(baseFile); err != nil && !os.IsNotExist(err) {
					t.Errorf("remove the planted profiles template base: %v", err)
				}
			} else if err := os.WriteFile(baseFile, baseOriginal, 0o644); err != nil {
				t.Errorf("restore the board profiles template base: %v", err)
			}
		})
		t.Cleanup(restoreProfiles)

		code, result := runReconcileCLI(t, primeWorktreePath, "--layer", "default")
		if code != 0 {
			t.Fatalf("reconcile --layer default = %d; want 0; result: %v", code, result)
		}
		if got, err := os.ReadFile(profilesFile); err != nil || string(got) != profilesPlanted {
			t.Errorf("board profiles.yaml after the dry run = %q, %v; want it unwritten", got, err)
		}
		restoreProfiles()
		for key, want := range map[string]string{
			"removed": "[light.darn.loom.code.reviewer_fan]",
			"updated": "[solid.darn.loom.code.hard_max_bounces: 4 -> 3]",
			"differs": "[solid.darn.loom.code.max_bounces: file 5, template 2]",
		} {
			if got := fmt.Sprint(reconcileModule(t, result, "profiles")[key]); got != want {
				t.Errorf("dry-run profiles %s = %s; want %s", key, got, want)
			}
		}
		loom := reconcileBaseEntry(t, result, "loom")
		if _, has := loom["differs"]; has {
			t.Errorf("dry-run loom entry = %v; want no differs key for a module that is not seed-only", loom)
		}
		if loom["layer"] != string(configengine.LayerDefault) || loom["seed"] != "hub" || loom["applied"] != false {
			t.Errorf("dry-run loom entry = %v; want layer default, seed hub, applied false", loom)
		}
		removedKeys := fmt.Sprint(loom["removed"])
		for _, want := range []string{"webster_fan", "plan_reviewer_fan", "plan_fan"} {
			if !strings.Contains(removedKeys, want) {
				t.Errorf("dry-run loom removed = %s; want it to name %s", removedKeys, want)
			}
		}
		if dropped := fmt.Sprint(reconcileModule(t, result, "lenses")["dropped"]); dropped != "[fans.standard]" {
			t.Errorf("dry-run lenses dropped = %s; want [fans.standard]", dropped)
		}

		refusals := []struct {
			name string
			// channel is the build channel the verb runs under; empty is the test binary's own.
			channel string
			cwd     string
			args    []string
			wantErr string
		}{
			{name: "a dev build's default layer in a hub that is not its sandbox", channel: buildinfo.ChannelDev, cwd: primeWorktreePath, args: []string{"reconcile", "--layer", "default", "--apply"}, wantErr: "run the installed lym"},
			{name: "a dev build's own files in a hub that is not its sandbox", channel: buildinfo.ChannelDev, cwd: codeWorktreePath, args: []string{"reconcile", "--apply"}, wantErr: "run the installed lym"},
			{name: "a dev build's preset in a hub that is not its sandbox", channel: buildinfo.ChannelDev, cwd: primeWorktreePath, args: []string{"preset", "python"}, wantErr: "run the installed lym"},
			{name: "apply from a task pair", cwd: codeWorktreePath, args: []string{"reconcile", "--layer", "default", "--apply"}, wantErr: "prime worktree"},
			{name: "the board dir", cwd: boardDir, args: []string{"reconcile", "--apply"}, wantErr: "lym config reconcile --layer default"},
			{name: "a layer other than default", cwd: primeWorktreePath, args: []string{"reconcile", "--layer", "local", "--apply"}, wantErr: "--layer default alone"},
			{name: "the board dir with a layer other than default", cwd: boardDir, args: []string{"reconcile", "--layer", "local"}, wantErr: "prime worktree"},
		}
		channel := buildinfo.Channel
		t.Cleanup(func() { buildinfo.Channel = channel })
		headBeforeRefusals := boardHead(t, boardDir)
		for _, refusal := range refusals {
			buildinfo.Channel = refusal.channel
			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), refusal.cwd, &out, refusal.args); code != 1 {
				t.Errorf("lym config, %s = %d; want 1; output: %s", refusal.name, code, out.String())
			}
			assertJSONErrContains(t, out.String(), refusal.wantErr)
		}
		buildinfo.Channel = channel
		if head := boardHead(t, boardDir); head != headBeforeRefusals {
			t.Errorf("Bolt checkout HEAD = %s after refused writes; want %s", head, headBeforeRefusals)
		}
		if code, _ := runReconcileCLI(t, codeWorktreePath, "--layer", "default"); code != 0 {
			t.Errorf("dry-run reconcile --layer default from a task pair = %d; want 0", code)
		}
		if after, err := os.ReadFile(loomFile); err != nil || !bytes.Equal(before, after) {
			t.Fatalf("board loom.yaml = %q, %v after a dry run and refusals; want it unchanged", after, err)
		}

		if runtime.GOOS != "windows" {
			t.Run("a failed apply leaves the board files as they were", func(t *testing.T) {
				if os.Geteuid() == 0 {
					t.Skip("file mode bits do not bind root")
				}
				configDir := configengine.ConfigDir(boardDir)
				permkit.Chmod(t, configDir, 0o555)
				headBefore := boardHead(t, boardDir)

				var out bytes.Buffer
				if code := clihelp.ExecuteIn(Command(), primeWorktreePath, &out, []string{"reconcile", "--layer", "default", "--apply"}); code != 1 {
					t.Fatalf("reconcile --layer default --apply into a read-only dir = %d; want 1; output: %s", code, out.String())
				}
				assertJSONErrContains(t, out.String(), "reconcile:")
				if after, err := os.ReadFile(loomFile); err != nil || !bytes.Equal(before, after) {
					t.Errorf("board loom.yaml = %q, %v after a failed apply; want it unchanged", after, err)
				}
				if head := boardHead(t, boardDir); head != headBefore {
					t.Errorf("Bolt checkout HEAD = %s after a failed apply; want %s", head, headBefore)
				}
			})
		}

		// A committed template base holding an older template is rewritten by the apply,
		// and the config commit carries it beside the files.
		if err := os.WriteFile(baseFile, []byte(olderTemplate), 0o644); err != nil {
			t.Fatalf("plant an older template as the committed profiles template base: %v", err)
		}
		baseRel := filepath.ToSlash(configengine.TemplateBaseFileRel("profiles"))
		for _, args := range [][]string{
			{"add", "--", baseRel},
			{"-c", "user.name=fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "-m", "fixture: an older profiles template base", "--", baseRel},
		} {
			fixtureGit := exec.Command("git", args...)
			fixtureGit.Dir = boardDir
			if out, err := fixtureGit.CombinedOutput(); err != nil {
				t.Fatalf("git %v in the Bolt checkout: %v\n%s", args, err, out)
			}
		}

		// An unrelated file left uncommitted in Bolt must stay out of the config commit.
		const rulesContent = "an uncommitted rule\n"
		rulesRel := filepath.Join("_lym", "orch", "rules.md")
		rulesFile := filepath.Join(boardDir, rulesRel)
		if err := os.MkdirAll(filepath.Dir(rulesFile), 0o755); err != nil {
			t.Fatalf("create the board orch dir: %v", err)
		}
		if err := os.WriteFile(rulesFile, []byte(rulesContent), 0o644); err != nil {
			t.Fatalf("write the uncommitted rules file: %v", err)
		}

		if code, result = runReconcileCLI(t, primeWorktreePath, "--layer", "default", "--apply"); code != 0 {
			t.Fatalf("reconcile --layer default --apply = %d; want 0; result: %v", code, result)
		}
		after, err := os.ReadFile(loomFile)
		if err != nil {
			t.Fatalf("read the board loom.yaml: %v", err)
		}
		for _, gone := range []string{"\nwebster_fan:", "\nwebster_reviewer_fan:", "\nplan_fan:", "\nplan_reviewer_fan:", "stale-fan"} {
			if strings.Contains(string(after), gone) {
				t.Errorf("applied board loom.yaml still holds %q; got %q", gone, after)
			}
		}
		show := exec.Command("git", "show", "--name-only", "--pretty=format:%s", "HEAD")
		show.Dir = boardDir
		showOut, err := show.Output()
		if err != nil {
			t.Fatalf("git show in the Bolt checkout: %v", err)
		}
		wantShow := "config: reconcile the board dir's files"
		for _, rel := range []string{configengine.ConfigFileRel("lenses"), configengine.TemplateBaseFileRel("profiles")} {
			wantShow += "\n" + strings.ReplaceAll(rel, "\\", "/")
		}
		if strings.TrimSpace(string(showOut)) != wantShow {
			t.Errorf("HEAD in the Bolt checkout = %q; want %q", showOut, wantShow)
		}
		assertBoardCommitUnpushed(t, boardDir, "HEAD")

		status := exec.Command("git", "status", "--porcelain", "--untracked-files=all")
		status.Dir = boardDir
		statusOut, err := status.Output()
		if err != nil {
			t.Fatalf("git status in the Bolt checkout: %v", err)
		}
		wantStatus := "?? " + strings.ReplaceAll(rulesRel, "\\", "/")
		if strings.TrimSpace(string(statusOut)) != wantStatus {
			t.Errorf("Bolt checkout status = %q after the apply; want only %q untracked", statusOut, wantStatus)
		}
		if kept, err := os.ReadFile(rulesFile); err != nil || string(kept) != rulesContent {
			t.Errorf("rules file = %q, %v after the apply; want it unchanged", kept, err)
		}
		if kept, err := os.ReadFile(machineFile); err != nil || string(kept) != machineBytes {
			t.Errorf("machine gate file = %q, %v after the apply; want it unchanged", kept, err)
		}
	})

	t.Run("reconcile --apply removes a key the template lacks from a hub worktree file", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		loomFile := configengine.ConfigFile(codeWorktreePath, "loom")
		if err := os.WriteFile(loomFile, []byte("friction:\n    timeout_min: 60\nnewer_key: 1\n"), 0o644); err != nil {
			t.Fatalf("plant a key the template lacks in the worktree loom.yaml: %v", err)
		}

		if code, result := runReconcileCLI(t, codeWorktreePath, "--apply"); code != 0 {
			t.Fatalf("reconcile --apply = %d; want 0; result: %v", code, result)
		}
		if after, err := os.ReadFile(loomFile); err != nil || string(after) != "friction:\n    timeout_min: 60\n" {
			t.Errorf("worktree loom.yaml = %q, %v after the apply; want the unknown key removed and the tuned one kept", after, err)
		}
	})

	t.Run("reconcile --layer default --apply prunes every key the template lacks, retired ones included, and leaves the profiles file as written", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		appendPlanted := func(module, planted string) {
			t.Helper()
			file := configengine.ConfigFile(boardDir, module)
			current, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("read the board %s.yaml: %v", module, err)
			}
			body := strings.TrimRight(string(current), "\n")
			if body != "" {
				body += "\n"
			}
			if err := os.WriteFile(file, []byte(body+planted), 0o644); err != nil {
				t.Fatalf("plant retired keys in the board %s.yaml: %v", module, err)
			}
		}
		appendPlanted("loom", "webster_max_bounces: 2\nmerge_max_bounces: 1\nalignment_pr_approve: true\nrework: true\nnewer_loom_key: 1\n")
		appendPlanted("landing", "require_pr_to_base: []\nnewer_landing_key: 1\n")
		appendPlanted("gate", "go_parallel: 8\n")
		profilesFile := configengine.ConfigFile(boardDir, "profiles")
		// A profiles write checks every profile, so the retired one leaves with this step and a later write still loads.
		profilesOriginal, err := os.ReadFile(profilesFile)
		if err != nil {
			t.Fatalf("read the board profiles.yaml: %v", err)
		}
		t.Cleanup(func() {
			if err := os.WriteFile(profilesFile, profilesOriginal, 0o644); err != nil {
				t.Errorf("restore the board profiles.yaml: %v", err)
			}
		})
		appendPlanted("profiles", "retired-keys:\n  tapestry:\n    loom: {webster_max_bounces: 3, merge_max_bounces: 1}\n")
		profilesBefore, err := os.ReadFile(profilesFile)
		if err != nil {
			t.Fatalf("read the board profiles.yaml: %v", err)
		}

		if code, result := runReconcileCLI(t, primeWorktreePath, "--layer", "default", "--apply"); code != 0 {
			t.Fatalf("reconcile --layer default --apply = %d; want 0; result: %v", code, result)
		}

		read := func(module string) string {
			t.Helper()
			content, err := os.ReadFile(configengine.ConfigFile(boardDir, module))
			if err != nil {
				t.Fatalf("read the board %s.yaml: %v", module, err)
			}
			return string(content)
		}
		loom := read("loom")
		for _, gone := range []string{"webster_max_bounces", "merge_max_bounces", "alignment_pr_approve", "rework", "newer_loom_key"} {
			if strings.Contains(loom, gone) {
				t.Errorf("applied board loom.yaml still holds %q; got %q", gone, loom)
			}
		}
		if landing := read("landing"); strings.Contains(landing, "require_pr_to_base") || strings.Contains(landing, "newer_landing_key") {
			t.Errorf("applied board landing.yaml = %q; want neither require_pr_to_base nor newer_landing_key", landing)
		}
		if gate := read("gate"); strings.Contains(gate, "go_parallel") {
			t.Errorf("applied board gate.yaml = %q; want no go_parallel", gate)
		}
		if profilesAfter := read("profiles"); profilesAfter != string(profilesBefore) {
			t.Errorf("board profiles.yaml = %q after the apply; want %q, byte for byte", profilesAfter, profilesBefore)
		}

		// The profile still holding the retired keys is refused when it seeds a run, naming the first old key.
		profiles, err := runprofile.Load(configengine.Dirs{Board: boardDir})
		if err != nil {
			t.Fatalf("runprofile.Load: %v", err)
		}
		profile, err := profiles.Settings("retired-keys", "tapestry")
		if err != nil {
			t.Fatalf("Settings(retired-keys, tapestry): %v", err)
		}
		if _, err := configreg.LayerRunSettings("retired-keys", profile, nil); err == nil || !strings.Contains(err.Error(), "merge_max_bounces") {
			t.Errorf("LayerRunSettings(retired-keys) error = %v; want a refusal naming merge_max_bounces", err)
		}
	})

	t.Run("reconcile --apply moves a pair's local discussion block to the motif local file", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		loomLocal := configengine.LocalFile(codeWorktreePath, "loom")
		motifLocal := configengine.LocalFile(codeWorktreePath, "motif")
		if err := os.MkdirAll(filepath.Dir(loomLocal), 0o755); err != nil {
			t.Fatalf("create the pair's local config dir: %v", err)
		}
		if err := os.WriteFile(loomLocal, []byte("discussion:\n  max_bounces: 1\n  timeout_min: 30\n"), 0o644); err != nil {
			t.Fatalf("plant the old discussion block in the pair's loom.local.yaml: %v", err)
		}

		if code, result := runReconcileCLI(t, codeWorktreePath, "--apply"); code != 0 {
			t.Fatalf("reconcile --apply = %d; want 0; result: %v", code, result)
		}

		if _, err := os.Stat(loomLocal); !os.IsNotExist(err) {
			t.Errorf("loom.local.yaml after the apply: stat err = %v; want it removed", err)
		}
		if _, err := os.Stat(motifLocal); err != nil {
			t.Fatalf("motif.local.yaml after the apply: %v; want it written", err)
		}
		motif, ok := configreg.Lookup("motif")
		if !ok {
			t.Fatal("module motif is not registered")
		}
		resolved, err := configengine.Load(configengine.Dirs{Anchor: codeWorktreePath, Board: boardDir}, motif.Spec())
		if err != nil {
			t.Fatalf("load motif: %v", err)
		}
		var loaded struct {
			Discussion struct {
				MaxBounces int `yaml:"max_bounces"`
				TimeoutMin int `yaml:"timeout_min"`
			} `yaml:"discussion"`
		}
		if err := yaml.Unmarshal(resolved, &loaded); err != nil {
			t.Fatalf("parse the resolved motif config: %v", err)
		}
		if loaded.Discussion.MaxBounces != 1 || loaded.Discussion.TimeoutMin != 30 {
			t.Errorf("motif discussion = %+v; want max_bounces 1 and timeout_min 30", loaded.Discussion)
		}
	})

	t.Run("reconcile --layer default --apply moves a hub tapestry file to arras and removes it", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		tapestryFile := configengine.ConfigFile(boardDir, "tapestry")
		if err := os.WriteFile(tapestryFile, []byte("plan:\n  max_bounces: 2\n"), 0o644); err != nil {
			t.Fatalf("plant the hub tapestry.yaml: %v", err)
		}
		tapestryRel := filepath.ToSlash(configengine.ConfigFileRel("tapestry"))
		for _, args := range [][]string{
			{"add", "--", tapestryRel},
			{"-c", "user.name=fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "-m", "fixture: a hub tapestry file", "--", tapestryRel},
		} {
			fixtureGit := exec.Command("git", args...)
			fixtureGit.Dir = boardDir
			if out, err := fixtureGit.CombinedOutput(); err != nil {
				t.Fatalf("git %v in the Bolt checkout: %v\n%s", args, err, out)
			}
		}

		if code, result := runReconcileCLI(t, primeWorktreePath, "--layer", "default", "--apply"); code != 0 {
			t.Fatalf("reconcile --layer default --apply = %d; want 0; result: %v", code, result)
		}

		if _, err := os.Stat(tapestryFile); !os.IsNotExist(err) {
			t.Errorf("hub tapestry.yaml after the apply: stat err = %v; want it removed", err)
		}
		arras, err := os.ReadFile(configengine.ConfigFile(boardDir, "arras"))
		if err != nil {
			t.Fatalf("read the hub arras.yaml: %v", err)
		}
		if !strings.Contains(string(arras), "max_bounces: 2") {
			t.Errorf("hub arras.yaml = %q; want it to hold the moved plan.max_bounces", arras)
		}
	})

	// The step leaves the rendered board files untracked in the Bolt checkout.
	// With FABRIC_SKIP_GIT set, its default-layer writes stay uncommitted there too.
	// It therefore runs after every step that wants that checkout clean.
	t.Run("a config write from the prime re-renders the board only for a key the board shows", func(t *testing.T) {
		boardengine.InstallBeamModeReader(hubgeom.BeamModes)
		t.Cleanup(func() { boardengine.InstallBeamModeReader(nil) })
		t.Setenv(agentname.StrandNameEnv, "")
		t.Setenv("FABRIC_SKIP_GIT", "1")
		t.Setenv("FABRIC_SKIP_PUSH", "1")
		cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(h.Location.HubPath)}, "board")
		if err != nil {
			t.Fatalf("boardengine.LoadConfig() = %v; want nil", err)
		}
		readme := filepath.Join(boardDir, cfg.Readme)
		page := filepath.Join(filepath.Dir(readme), boardengine.AutonomyPageFile)
		for _, tt := range []struct {
			name       string
			args       []string
			wantRender bool
			// wantPage is text the re-rendered autonomy page must hold; empty when the case checks no page.
			wantPage string
		}{
			{name: "a shown key", args: []string{"desktop", "--layer", "machine", "--set", "window_placement=next"}, wantRender: true},
			{name: "a key the board does not show", args: []string{"desktop", "--layer", "machine", "--set", "window_wait_ms=10"}},
			{name: "the gate slots", args: []string{"gate", "--layer", "machine", "--set", "slots=3"}, wantRender: true},
			{name: "an unset of a shown key", args: []string{"gate", "--layer", "machine", "--unset", "slots"}, wantRender: true},
			{name: "a shown beam key", args: []string{"beam", "--layer", "local", "--set", "max_runs=2"}, wantRender: true},
			{name: "the hub's max runs", args: []string{"beam", "--layer", "machine", "--set", "hub_max_runs=2"}, wantRender: true},
			{name: "a beam key the board does not show", args: []string{"beam", "--layer", "local", "--set", "board_tidy_every=5"}},
			{name: "a dotted key below a shown entry", args: []string{"profiles", "--layer", "default", "--set", "defaults.darn=solid"}, wantRender: true},
			{name: "the default recipe", args: []string{"board", "--layer", "default", "--set", "default_recipe=darn"}, wantRender: true},
			{
				name:       "an autonomy override, which also renders the autonomy page",
				args:       []string{"beam", "--set", "autonomy_cells.queue-move@off=operator"},
				wantRender: true,
				wantPage:   "operator (set in ",
			},
		} {
			for _, path := range []string{readme, page} {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					t.Fatalf("remove %s: %v", path, err)
				}
			}
			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), h.Location.WorktreePath(), &out, tt.args); code != 0 {
				t.Fatalf("lym config %v (%s) = %d; want 0; output: %s", tt.args, tt.name, code, out.String())
			}
			_, statErr := os.Stat(readme)
			if rendered := statErr == nil; rendered != tt.wantRender {
				t.Errorf("after lym config %v (%s), %s rendered = %v; want %v (stat: %v)", tt.args, tt.name, cfg.Readme, rendered, tt.wantRender, statErr)
			}
			if tt.wantPage == "" {
				continue
			}
			if data, err := os.ReadFile(page); err != nil || !strings.Contains(string(data), tt.wantPage) {
				t.Errorf("after lym config %v (%s), %s = %q (read error %v); want it to hold %q", tt.args, tt.name, boardengine.AutonomyPageFile, data, err, tt.wantPage)
			}
		}
	})

	// The step writes the board entry the task worktree is named for, so it runs last.
	t.Run("a local set in a task worktree is refused until its run is past Seed-Child", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		t.Setenv("BOARD_SKIP_GIT", "1")
		board, err := boardengine.OpenHub(h.Location.HubPath)
		if err != nil {
			t.Fatalf("boardengine.OpenHub() = %v; want nil", err)
		}
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Title of " + slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed board task %q: %v", slug, err)
		}
		l, err := lymcwd.Resolve(codeWorktreePath)
		if err != nil {
			t.Fatalf("lymcwd.Resolve(%q): %v", codeWorktreePath, err)
		}
		localFile := configengine.LocalFile(codeWorktreePath, "darn")
		// An absent file reads as empty bytes.
		read := func() []byte {
			data, err := os.ReadFile(localFile)
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("read %s: %v", localFile, err)
			}
			return data
		}
		for _, tt := range []struct {
			name, producer string
			wantCode       int
		}{
			{name: "at Worktree-Create", producer: battenrecipe.NameWorktreeCreate, wantCode: 1},
			{name: "at Seed-Child", producer: battenrecipe.NameSeedChild, wantCode: 1},
			{name: "past Seed-Child", producer: battenrecipe.NameOpenWindow},
		} {
			if err := board.SetRunStatus(slug, boardengine.RunStatus("starting", tt.producer)); err != nil {
				t.Fatalf("set the run status of %q: %v", slug, err)
			}
			before := read()
			var out bytes.Buffer
			sync := (&fakeSyncTracker{}).syncFunc()
			if code := dispatch(l, &out, []string{"darn"}, nil, sync, nil, false, []string{"writer=opus"}, nil, "local", nil, false, ""); code != tt.wantCode {
				t.Fatalf("dispatch of the local set (%s) = %d; want %d; output: %s", tt.name, code, tt.wantCode, out.String())
			}
			if tt.wantCode == 0 {
				if after := read(); !strings.Contains(string(after), "writer: opus") {
					t.Errorf("%s: %s = %q; want it to hold writer: opus", tt.name, localFile, after)
				}
				continue
			}
			assertJSONErrContains(t, out.String(), "retry once the Seed-Child row is Done")
			if after := read(); !bytes.Equal(before, after) {
				t.Errorf("%s: %s = %q after a refused set; want %q", tt.name, localFile, after, before)
			}

			// The editor save, a path of its own, must reach the same refusal.
			out.Reset()
			saveInEditor := func(path string) error {
				return os.WriteFile(path, []byte("writer: opus\n"), 0o644)
			}
			if code := dispatch(l, &out, []string{"darn"}, saveInEditor, sync, nil, false, nil, nil, "local", nil, true, ""); code != 1 {
				t.Fatalf("dispatch of the local editor save (%s) = %d; want 1; output: %s", tt.name, code, out.String())
			}
			assertJSONErrContains(t, out.String(), "retry once the Seed-Child row is Done")
			if after := read(); !bytes.Equal(before, after) {
				t.Errorf("%s: %s = %q after a refused editor save; want %q", tt.name, localFile, after, before)
			}
		}
	})
}

// boardHead returns the commit the board repo at boardDir is on.
func boardHead(t *testing.T, boardDir string) string {
	t.Helper()
	revParse := exec.Command("git", "rev-parse", "HEAD")
	revParse.Dir = boardDir
	out, err := revParse.Output()
	if err != nil {
		t.Fatalf("git rev-parse HEAD in the Bolt checkout: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// assertBoardCommitUnpushed fails the test when origin's board branch, as the Bolt checkout last recorded it, holds rev.
func assertBoardCommitUnpushed(t *testing.T, boardDir, rev string) {
	t.Helper()
	commit := gitkit.Git(t, boardDir, "rev-parse", rev)
	if exec.Command("git", "-C", boardDir, "rev-parse", "--verify", "--quiet", "@{u}").Run() != nil {
		t.Fatalf("the Bolt checkout %s has no upstream; want one, so the unpushed check has origin's tip to compare", boardDir)
	}
	err := exec.Command("git", "-C", boardDir, "merge-base", "--is-ancestor", commit, "@{u}").Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Errorf("git merge-base --is-ancestor %s @{u} in the Bolt checkout = %v; want exit 1, the config write leaving its push to the board's pusher", commit, err)
	}
}

// isEventRecordCommit reports whether names, the paths one Bolt commit touches, one per line, mark an event record commit.
// Such a commit holds the record, alone or with digest.md.
func isEventRecordCommit(names string) bool {
	return names == hubevents.FileRel || names == hubevents.FileRel+"\n"+hubevents.DigestFileRel
}

// reconcileBaseEntry returns the entry in the envelope for module that records the reconcile of the module's own file.
// That entry carries the seed.
// A module may also appear in a result that carries no seed, such as a local-layer result,
// so the first entry of a module is not always the reconcile one.
func reconcileBaseEntry(t *testing.T, result map[string]any, module string) map[string]any {
	t.Helper()
	modules, ok := result["modules"].([]any)
	if !ok {
		t.Fatalf("modules is not an array; got %v", result)
	}
	for _, m := range modules {
		if mod, ok := m.(map[string]any); ok && mod["module"] == module && mod["seed"] != nil {
			return mod
		}
	}
	t.Fatalf("no modules entry with a seed for %q; got %v", module, modules)
	return nil
}
