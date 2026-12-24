// enddobby_integration_test.go proves the wired end of a beam's dobby marks a real process's end as one to resume.

package orchcli

import (
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The environment variables of the helper process that stands in for a dobby.
// They name the directory of the process records, the records' owner and the directory the helper writes its files to.
const (
	dobbyHelperProcsEnv = "ORCHCLI_TEST_DOBBY_PROCS"
	dobbyHelperOwnerEnv = "ORCHCLI_TEST_DOBBY_OWNER"
	dobbyHelperDirEnv   = "ORCHCLI_TEST_DOBBY_DIR"
)

// runDobbyHelper runs this binary as the stand-in dobby, returns its exit code and reports whether it was started as one.
// It writes "ready" once it catches SIGTERM, and on that signal writes to "resumes" whether its end notice resumes.
func runDobbyHelper() (int, bool) {
	dir := os.Getenv(dobbyHelperDirEnv)
	if dir == "" {
		return 0, false
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM)
	if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0o644); err != nil {
		return 1, true
	}
	select {
	case <-signals:
	case <-time.After(time.Minute):
		return 1, true
	}
	notice, found := runproc.ReadOwnEndNotice(os.Getenv(dobbyHelperProcsEnv), os.Getenv(dobbyHelperOwnerEnv))
	if err := os.WriteFile(filepath.Join(dir, "resumes"), []byte(strconv.FormatBool(found && notice.Resumes)), 0o644); err != nil {
		return 1, true
	}
	return 0, true
}

func TestWireCLI_EndDobbyMarksItsEndForTheNextDriver(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "b"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	if marked, err := fabricengine.MarkBeam(fabricengine.NewMutations(h.Location.HubPath), h.Location, slug); err != nil || !marked {
		t.Fatalf("MarkBeam(%q) = (%v, %v); want (true, nil)", slug, marked, err)
	}
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%q): %v", slug, err)
	}
	c := &orchCLI{}
	if err := wireCLI(c, beam); err != nil {
		t.Fatalf("wireCLI(%q): %v", slug, err)
	}

	procs := fabriclayout.RunProcDir(h.Location.HubPath)
	dir := t.TempDir()
	cmd := execkit.Command(os.Args[0])
	cmd.Env = append(os.Environ(), dobbyHelperDirEnv+"="+dir, dobbyHelperProcsEnv+"="+procs, dobbyHelperOwnerEnv+"="+slug)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the stand-in dobby: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	deadline := time.After(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the stand-in dobby never became ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := runproc.Register(procs, slug, runproc.ChildRecord(cmd.Process.Pid, runproc.RoleDobby, cmd.Args)); err != nil {
		t.Fatalf("Register the stand-in dobby: %v", err)
	}

	if err := c.endDobby(); err != nil {
		t.Fatalf("endDobby() = %v; want none", err)
	}

	select {
	case <-exited:
	case <-time.After(30 * time.Second):
		t.Fatal("the stand-in dobby outlived endDobby")
	}
	got, err := os.ReadFile(filepath.Join(dir, "resumes"))
	if err != nil {
		t.Fatalf("read what the stand-in dobby saw: %v", err)
	}
	if string(got) != "true" {
		t.Errorf("the end notice of the dobby resumes = %s; want true", got)
	}
}
