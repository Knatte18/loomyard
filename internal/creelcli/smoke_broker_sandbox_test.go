// smoke_broker_sandbox_test.go holds the tented flow's steps of `lym sandbox`.
// A strand of the broker hub's pair drives a second hub, the sandbox its hub lists, through the broker.
// The steps run on the built binary, creel's daemon and a real tenter.

package creelcli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	// sandboxShortname is the shortname the sandbox hub records in its Bolt checkout and the machine record.
	sandboxShortname = "sbx"
	// sandboxTaskSlug is the task pair of the sandbox hub whose records and run the flow reaches.
	sandboxTaskSlug = "sandbox-task"
	// sandboxCallerRole is the role of the strand that drives the sandbox.
	sandboxCallerRole = "sandboxer"
)

// newSandboxHub builds the sandbox hub with one task pair outside lym's temp root.
// The fitted policy grants no read there, while the broker hub lies inside that root, readable from the tent.
// Its Bolt checkout records sandboxShortname and its prime's tenting is on.
// The machine record holds it and the broker hub.
// The broker hub's creel.sandbox_hubs lists it.
// The hub lives as long as t, whose first temp directory it must make.
func (h *brokerHub) newSandboxHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	// t's first temp directory fixes where all of t's temp directories lie.
	// It is therefore made under the directory outside the root.
	// TMPDIR is set back at once, so the lym code the test runs in process keeps its temp root.
	outside := filepath.Join(filepath.Dir(os.Getenv("HOME")), "sandbox")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatalf("Mkdir(%s) = %v", outside, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	temp := os.Getenv("TMPDIR")
	t.Setenv("TMPDIR", outside)
	_ = t.TempDir()
	t.Setenv("TMPDIR", temp)

	sandbox := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// A board write the flow makes starts a detached pusher, which can outlive the flow.
	testmain.KillPushersOnCleanup(t, outside)
	hubforge.AddPair(t, sandbox, sandboxTaskSlug)
	if err := fabricengine.WriteShortname(sandbox.BoardDir(), sandboxShortname); err != nil {
		t.Fatalf("WriteShortname(%s) = %v", sandboxShortname, err)
	}
	tentingOn := []yamlengine.KV{{Key: "tenting", Value: "true"}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(sandbox.Location), shuttleengine.ConfigSpec(), configengine.LayerDefault, tentingOn); err != nil {
		t.Fatalf("Set(sandbox shuttle.tenting) = %v", err)
	}
	// The commit leaves the sandbox's Bolt checkout clean, as the board verbs the flow runs there expect.
	hubforge.SeedBoltConfig(t, sandbox, nil)

	h.setConfig(t, creelconfig.ConfigSpec(), creelconfig.SandboxHubsKey, "["+sandboxShortname+"]")
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() = %v", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatalf("hubregistry.Open() = %v", err)
	}
	caller, err := agentname.Parse(h.callerName)
	if err != nil {
		t.Fatalf("agentname.Parse(%s) = %v", h.callerName, err)
	}
	for _, entry := range []hubregistry.Entry{{HubPath: h.hub.Path, Shortname: caller.Shortname}, {HubPath: sandbox.Path, Shortname: sandboxShortname}} {
		if err := records.Record(entry); err != nil {
			t.Fatalf("Record(%s) = %v", entry.Shortname, err)
		}
	}
	return sandbox
}

// confined runs line inside the tent that the agent policy of the broker hub's pair starts, and waits for its end.
// It types tenter's own start line into pane.
// It is the tent a session of the pair runs in, so a read it is refused is one the session is refused.
func (h *brokerHub) confined(t *testing.T, pane, line string) (int, string) {
	t.Helper()
	home := os.Getenv("HOME")
	accountDir := filepath.Join(home, "confined-account")
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(%s) = %v", accountDir, err)
	}
	account := func() (tenting.Account, error) {
		return tenting.Account{ConfigDir: accountDir, LoginFile: filepath.Join(home, accountkit.AccountDirName, accountkit.CredentialsFileName)}, nil
	}
	confinement, err := shuttleengine.AgentConfinement(h.lym, fabriclayout.BoltDir(h.hub.Path),
		h.hub.PairCodeWorktree(brokerPairSlug), h.hub.PairRecordsSibling(brokerPairSlug), t.TempDir(), account, nil)
	if err != nil {
		t.Fatalf("AgentConfinement() = %v", err)
	}
	dir := t.TempDir()
	call := &tentedCall{argv: []string{line}, outPath: filepath.Join(dir, "out"), codePath: filepath.Join(dir, "code")}
	h.typeLine(t, pane, fmt.Sprintf("%s > %s 2>&1; echo $? > %s",
		confinement.Line(shell.Posix(), line), shellQuote(call.outPath), shellQuote(call.codePath)))
	return call.wait(t)
}

// checkSandboxIsDrivenThroughTheBroker holds `lym sandbox` from a tent end to end on a broker hub whose daemon runs.
// A strand of the pair, given the loaded keep-warm cap, reads and writes the sandbox's board through the broker.
// It also asks to defer a sandbox run's drift baseline and reads a sandbox task's records, each row run on the host.
// The records row refuses a path or a link that leaves its roots, and the tent itself reads none of the sandbox's files.
// The subtests run in order: the records step replaces the task's _lym, so it follows the drift step, which reads it.
func checkSandboxIsDrivenThroughTheBroker(t *testing.T, hub *brokerHub) {
	sandbox := hub.newSandboxHub(t)
	hub.loadedCapFor(t, sandboxCallerRole)
	session := hub.tentedStrandIn(t, brokerPairSlug, sandboxCallerRole)
	taskRecords := sandbox.PairRecordsSibling(sandboxTaskSlug)
	sandboxCall := func(t *testing.T, args ...string) (int, string) {
		t.Helper()
		return session.run(t, append([]string{hub.lym, "sandbox", sandboxShortname}, args...)...)
	}
	// hostBoard lists the sandbox's board from its prime on the host, as its operator would.
	hostBoard := func(t *testing.T) string {
		t.Helper()
		cmd := execkit.Command(hub.lym, "board", "list")
		cmd.Dir = sandbox.PrimeWorktree()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("host lym board list in the sandbox = %v: %s", err, out)
		}
		return string(out)
	}

	t.Run("ABoardWriteLandsOnTheSandboxAndAReadPrintsIt", func(t *testing.T) {
		const slug = "filed-from-a-tent"
		if code, out := sandboxCall(t, "board", "upsert", `{"slug":"`+slug+`","title":"Filed from a tent","labels":["bug"]}`); code != 0 {
			t.Fatalf("tented lym sandbox board upsert = %d, %s; want exit 0\ndaemon log:\n%s", code, out, readOrNote(hub.geometry.DaemonLogPath))
		}
		if board := hostBoard(t); !strings.Contains(board, slug) {
			t.Errorf("the sandbox's board read on the host = %s; want it to hold %s", board, slug)
		}
		if code, out := sandboxCall(t, "board", "list"); code != 0 || !strings.Contains(out, slug) {
			t.Errorf("tented lym sandbox board list = %d, %s; want exit 0 listing %s", code, out, slug)
		}
	})

	t.Run("ADriftDeferOfASandboxRunPassesItsCallerCheck", func(t *testing.T) {
		// The flow writes no run status, so the child refuses the deferral for the lack of one.
		// It reads the status only after its caller check passes.
		code, out := sandboxCall(t, "drift", "defer", sandboxTaskSlug)
		if !strings.Contains(out, "drift: this worktree has no run status") {
			t.Errorf("tented lym sandbox drift defer %s = %d, %s; want the child's refusal for the missing run status", sandboxTaskSlug, code, out)
		}
	})

	t.Run("TheRecordsRowPrintsATaskFileAndRefusesWhatLeavesItsRoots", func(t *testing.T) {
		const note = "a sandbox record\n"
		writeTestFile(t, filepath.Join(taskRecords, lymdirs.LymDirName, "sandbox-note.md"), note)
		outsideSecret := filepath.Join(filepath.Dir(sandbox.Path), "outside-secret.txt")
		writeTestFile(t, outsideSecret, "sandbox-outside-secret\n")
		reedSecret := filepath.Join(taskRecords, lymdirs.DotLymDirName, "reed.json")
		writeTestFile(t, reedSecret, "sandbox-reed-secret\n")
		logs := filepath.Join(taskRecords, lymdirs.DotLymDirName, lymdirs.LogsDirName)
		if err := os.MkdirAll(logs, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) = %v", logs, err)
		}
		for link, target := range map[string]string{
			filepath.Join(taskRecords, lymdirs.LymDirName, "leak.md"): outsideSecret,
			filepath.Join(logs, "reed.log"):                           "../reed.json",
		} {
			if err := os.Symlink(target, link); err != nil {
				t.Fatalf("Symlink(%s, %s) = %v", target, link, err)
			}
		}

		if code, out := sandboxCall(t, "records", sandboxTaskSlug, lymdirs.LymDirName+"/sandbox-note.md"); code != 0 || out != note {
			t.Errorf("tented lym sandbox records of the note = %d, %q; want exit 0 and %q", code, out, note)
		}
		refused := []struct {
			path   string
			secret string
		}{
			{lymdirs.LymDirName + "/../../" + filepath.Base(outsideSecret), "sandbox-outside-secret"},
			{lymdirs.LymDirName + "/leak.md", "sandbox-outside-secret"},
			{lymdirs.DotLymDirName + "/" + lymdirs.LogsDirName + "/reed.log", "sandbox-reed-secret"},
		}
		for _, tt := range refused {
			if code, out := sandboxCall(t, "records", sandboxTaskSlug, tt.path); code == 0 || strings.Contains(out, tt.secret) || !strings.Contains(out, "way forward") {
				t.Errorf("tented lym sandbox records %s = %d, %s; want a refusal with its way forward and none of the file", tt.path, code, out)
			}
		}

		// _lym itself becomes a link to a directory outside the records worktree.
		elsewhere := filepath.Join(filepath.Dir(sandbox.Path), "elsewhere")
		writeTestFile(t, filepath.Join(elsewhere, "sandbox-note.md"), "sandbox-elsewhere-secret\n")
		lymDir := filepath.Join(taskRecords, lymdirs.LymDirName)
		if err := os.Rename(lymDir, lymDir+"-moved"); err != nil {
			t.Fatalf("Rename(%s) = %v", lymDir, err)
		}
		if err := os.Symlink(elsewhere, lymDir); err != nil {
			t.Fatalf("Symlink(%s, %s) = %v", elsewhere, lymDir, err)
		}
		code, out := sandboxCall(t, "records", sandboxTaskSlug, lymdirs.LymDirName+"/sandbox-note.md")
		if code == 0 || strings.Contains(out, "sandbox-elsewhere-secret") || !strings.Contains(out, "is a symbolic link") {
			t.Errorf("tented lym sandbox records through a linked _lym = %d, %s; want a refusal naming the symbolic link", code, out)
		}
	})

	t.Run("TheTentReadsNoFileOfTheSandbox", func(t *testing.T) {
		const own, other = "a file of the own pair\n", "sandbox-prime-secret\n"
		ownFile := filepath.Join(hub.hub.PairCodeWorktree(brokerPairSlug), "own-file.txt")
		writeTestFile(t, ownFile, own)
		sandboxFile := filepath.Join(sandbox.PrimeWorktree(), "sandbox-prime.txt")
		writeTestFile(t, sandboxFile, other)
		// The read of the own pair's file shows the tent started, so the refused read is the tent's refusal.
		if code, out := hub.confined(t, session.pane, "cat "+shellQuote(ownFile)); code != 0 || out != own {
			t.Fatalf("a confined cat of the own pair's file = %d, %q; want exit 0 and %q", code, out, own)
		}
		if code, out := hub.confined(t, session.pane, "cat "+shellQuote(sandboxFile)); code == 0 || strings.Contains(out, strings.TrimSpace(other)) {
			t.Errorf("a confined cat of the sandbox prime's file = %d, %q; want it refused", code, out)
		}
	})
}
