// stage.go confines the stage process to the restore's tent and runs the restore inside it.

package restorebytes

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/logger"
)

// RunStage confines the calling process, and every process it starts, then runs restore and answers its exit status.
// The process may read and execute every path but those of unreadable and what lies beneath them.
// It may write only the directories writable and the null device.
// It may bind no TCP port and connect over TCP to port alone, the proxy's.
// The restore inherits the process's environment and working directory, and writes to stdout and stderr.
// On Linux the restore dies with the calling process, though a process the restore itself started can outlive it.
// It fails, running nothing, when the restriction cannot be applied, and when the restore cannot start.
func RunStage(port int, writable, unreadable, restore []string, stdout, stderr io.Writer) (int, error) {
	rules, err := readRules(unreadable)
	if err != nil {
		return 0, fmt.Errorf("restorebytes: leave the unreadable paths out of the restore's reads: %w; way forward: make the directories above each of them readable, then run the verb again", err)
	}
	rules = append(rules, tenter.Rule{Path: os.DevNull, Access: tenter.GrantAccess([]string{"write"}), Source: "the null device"})
	for _, dir := range writable {
		rules = append(rules, tenter.Rule{Path: dir, Access: tenter.GrantAccess([]string{"write", "exec", "connect"}), Source: "the restore's writes", Dir: true})
	}
	if err := tenter.RestrictWithTCPFence(rules, tenter.TCPFenced, uint16(port)); err != nil {
		return 0, fmt.Errorf("restorebytes: confine the restore: %w; way forward: check that the checkout and the measurement's directories exist and are readable, then run the verb again; on a kernel older than Linux 7.1, boot a newer one", err)
	}
	cmd := exec.Command(restore[0], restore[1:]...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	dieWithParent(cmd)
	// The parent-death signal follows the thread that started the child, so that thread must last until the child ends.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	logger.Info("restorebytes: start the restore", "argv", restore)
	err = cmd.Run()
	logger.Info("restorebytes: the restore ended", "err", err)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("restorebytes: start the restore %q: %w; way forward: install the program it names", restore, err)
	}
	return 0, nil
}

// readRules answers the rules that let a process read and execute every path but unreadable and what lies beneath them.
// A rule reaches everything beneath its path,
// so each directory above an unreadable path grants its other children one by one and itself only its listing.
// A link in such a directory gets no rule, since its target is granted or withheld at its own path.
// A child made after the rules gets none either.
func readRules(unreadable []string) ([]tenter.Rule, error) {
	withheld := map[string]bool{}
	for _, path := range unreadable {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		withheld[resolveLinks(absolute)] = true
	}
	root := string(filepath.Separator)
	// except names, per directory above a withheld path, the children its grant leaves out.
	except := map[string][]string{root: nil}
	for path := range withheld {
		if liesBeneathAny(path, withheld) {
			continue
		}
		for child := path; child != root; child = filepath.Dir(child) {
			parent := filepath.Dir(child)
			except[parent] = append(except[parent], filepath.Base(child))
		}
	}
	grants := map[string]tenter.Grant{}
	for dir, children := range except {
		grants[dir] = tenter.Grant{Path: dir, Access: []string{"exec"}, Except: children}
	}
	resolved, err := tenter.ResolvePathGrants(grants, tenter.GrantPlaces{})
	if err != nil {
		return nil, err
	}
	return tenter.RulesFromPathGrants(resolved), nil
}

// resolveLinks answers path with the links of its longest existing part resolved.
func resolveLinks(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolveLinks(parent), filepath.Base(path))
}

// liesBeneathAny reports whether a directory above path is one of dirs.
func liesBeneathAny(path string, dirs map[string]bool) bool {
	for parent := filepath.Dir(path); parent != path; path, parent = parent, filepath.Dir(parent) {
		if dirs[parent] {
			return true
		}
	}
	return false
}
