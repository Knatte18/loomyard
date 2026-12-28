// resume_linux_test.go pins the reads of the session registry against a process in a real PID namespace.
// The process registers the pid it has there.

package claudeengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClaude_HolderInAnotherPIDNamespace(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	namespaced := execkit.Command("sleep", "60")
	namespaced.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	if err := namespaced.Start(); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("this host refuses an unprivileged PID namespace, which this test needs: %v", err)
		}
		t.Fatalf("start a process in a PID namespace of its own: %v", err)
	}
	t.Cleanup(func() {
		_ = namespaced.Process.Kill()
		_ = namespaced.Wait()
	})
	hostPID := namespaced.Process.Pid
	namespace, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", hostPID))
	if err != nil {
		t.Fatal(err)
	}
	procStart, ok := proc.StartTime(hostPID)
	if !ok {
		t.Fatalf("StartTime(%d) unreadable", hostPID)
	}

	// The first process of a PID namespace has pid 1 there.
	const namespacePID = 1
	tests := []struct {
		name      string
		pid       int
		namespace string
		procStart string
		// wantPID is the holder's pid in the test's own namespace, zero for no holder.
		wantPID int
	}{
		{"ALiveSessionIsHeldByItsPIDOutsideTheNamespace", namespacePID, namespace, procStart, hostPID},
		{"APIDTheNamespaceDoesNotHoldHoldsNothing", namespacePID + 1, namespace, procStart, 0},
		// The kernel numbers namespaces far above 1, so no process runs in this one.
		{"ALeftoverEntryOfAGoneNamespaceHoldsNothing", namespacePID, "pid:[1]", procStart, 0},
		{"AnEntryOfAnEarlierProcessHoldsNothing", namespacePID, namespace, "1", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: t.TempDir()}
			engine, _ := engineWithAccounts(t, "", worktree, registeredOneTwo...)
			loginAccounts(t, engine.home, 1, 2)
			if err := engine.SetAccount("B"); err != nil {
				t.Fatalf("SetAccount(B) error: %v", err)
			}
			configDir := numberedConfigDir(engine.home, 2)
			workdir := filepath.Join(t.TempDir(), "work")
			writeClaudeLayer(t, filepath.Join(projectDirUnder(filepath.Join(configDir, projectsDirName), workdir), resumeTestID+".jsonl"), "{}\n")
			writeClaudeLayer(t, filepath.Join(configDir, sessionsDirName, "1.json"), fmt.Sprintf(
				`{"pid":%d,"sessionId":%q,"procStart":%q,"pidDomain":"linux:0123456789abcdef0123456789abcdef:%s"}`,
				tt.pid, resumeTestID, tt.procStart, tt.namespace))

			pid, found, err := engine.SessionHolder(resumeTestID)
			if err != nil || pid != tt.wantPID || found != (tt.wantPID != 0) {
				t.Errorf("SessionHolder() = %d, %v, %v; want %d, %v, no error", pid, found, err, tt.wantPID, tt.wantPID != 0)
			}

			wantSession := ""
			if tt.wantPID != 0 {
				wantSession = resumeTestID
			}
			// The test process stands for the pane's shell, which the session's process descends from.
			if session, found := engine.PaneSession(os.Getpid()); session != wantSession || found != (wantSession != "") {
				t.Errorf("PaneSession(own pid) = %q, %v; want %q", session, found, wantSession)
			}
			// Pids above the kernel's pid_max (at most 2^22) never exist.
			if session, found := engine.PaneSession(1 << 30); found {
				t.Errorf("PaneSession(a pid the session does not descend from) = %q; want none", session)
			}

			_, err = engine.CheckResume(resumeTestID, workdir, "")
			if tt.wantPID == 0 {
				if err != nil {
					t.Errorf("CheckResume() error = %v; want the resume let through", err)
				}
				return
			}
			var held *shuttleengine.SessionHeldError
			if !errors.As(err, &held) || held.PID != tt.wantPID {
				t.Errorf("CheckResume() error = %v; want a SessionHeldError naming pid %d", err, tt.wantPID)
			}
		})
	}
}
