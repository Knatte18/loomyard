// resume_linux_test.go pins the resume check and the holder lookup against a process in a real PID namespace.
// The process is started in a namespace of its own, as a confined session is, and registers the pid it has there.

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

	confined := execkit.Command("sleep", "60")
	confined.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	if err := confined.Start(); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("this host refuses an unprivileged PID namespace, which a confined session needs: %v", err)
		}
		t.Fatalf("start a process in a PID namespace of its own: %v", err)
	}
	t.Cleanup(func() {
		_ = confined.Process.Kill()
		_ = confined.Wait()
	})
	hostPID := confined.Process.Pid
	namespace, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", hostPID))
	if err != nil {
		t.Fatal(err)
	}
	procStart, ok := proc.StartTime(hostPID)
	if !ok {
		t.Fatalf("StartTime(%d) unreadable", hostPID)
	}

	// The first process of a PID namespace has pid 1 there.
	const confinedPID = 1
	tests := []struct {
		name      string
		pid       int
		namespace string
		procStart string
		// wantPID is the holder's pid in the test's own namespace, zero for no holder.
		wantPID int
	}{
		{"ALiveSessionIsHeldByItsPIDOutsideTheNamespace", confinedPID, namespace, procStart, hostPID},
		{"APIDTheNamespaceDoesNotHoldHoldsNothing", confinedPID + 1, namespace, procStart, 0},
		// The kernel numbers namespaces far above 1, so no process runs in this one.
		{"ALeftoverEntryOfAGoneNamespaceHoldsNothing", confinedPID, "pid:[1]", procStart, 0},
		{"AnEntryOfAnEarlierProcessHoldsNothing", confinedPID, namespace, "1", 0},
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

			_, err = engine.CheckResume(resumeTestID, workdir, "", false)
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
