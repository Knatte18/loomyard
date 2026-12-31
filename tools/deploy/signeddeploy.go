// signeddeploy.go orders a production deploy on a machine that signs releases.
// The build and the release gate come before anything is installed.

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/lymrelease"
)

// signedDeploy is one production deploy that signs a release of the commit it installs.
type signedDeploy struct {
	root string
	// commit is the pushed commit the checkout's HEAD named when the deploy checked it.
	commit string
	// home is the home directory whose plugin cache the deploy syncs.
	home string
	// dirs are the directories the release is signed from and written to.
	dirs lymrelease.Dirs
	// deployLock is the lock file that marks a release as on its way.
	deployLock string
	// buildDir is an existing directory outside destDir, which the caller removes.
	buildDir string
	destDir  string
	program  buildProgram
	ldflags  string
	// releaseGate runs the release gate on the checkout with the given lym, on this machine alone when hostLocal is set.
	releaseGate func(lym string, hostLocal bool) error
}

// run builds and tests the commit, then installs the plugins and lym, signs the release and starts the farm listeners.
// Until the release gate has passed on an unmoved checkout, it changes nothing that is installed.
// A checkout whose HEAD moved meanwhile installs nothing and is no error.
func (d signedDeploy) run() error {
	source, err := readReleaseSource(d.root, d.commit)
	if err != nil {
		return err
	}
	tag := gitTag(d.root)
	built := filepath.Join(d.buildDir, d.program.name)
	fmt.Printf("Building %s @ %s -> %s\n", d.program.name, tag, built)
	if err := buildInto(d.root, built, d.ldflags, d.program); err != nil {
		return err
	}

	dest := filepath.Join(d.destDir, d.program.name)
	gateLym, err := lymForGate(dest, built)
	if err != nil {
		return err
	}
	fmt.Printf("Running the %s gate before installing anything\n", gateslot.ReleaseGateKey)
	// A call that may use the farm starts a listener from its own binary, and the build directory is temporary.
	if err := d.releaseGate(gateLym, gateLym == built); err != nil {
		var brokenLym string
		if gateLym == dest {
			brokenLym = fmt.Sprintf("if the installed lym cannot run the gate at all, then with no session or run "+
				"at work on this machine, move %[1]s to %[1]s.old and deploy again, so that the newly built lym "+
				"runs the gate, and move it back if that deploy installs nothing; ", dest)
		}
		return fmt.Errorf("nothing was installed and no release is written: the %[1]s gate failed: %[2]w; "+
			"way forward: if lym refused the call because the hub's gate.yaml declares no %[3]s, "+
			"declare it from the prime with `lym config gate`; if a test failed, fix it and land the fix; "+
			"%[4]sthen deploy again", gateslot.ReleaseGateKey, err, gateslot.ReleaseGateKeyName(), brokenLym)
	}

	err = checkUnmoved(d.root, d.commit)
	// A commit landed during the deploy, and failing would halt the caller over an install left to that commit's deploy.
	if errors.Is(err, errCheckoutMoved) {
		fmt.Printf("nothing was installed and no release is written: %v\n", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("nothing was installed and no release is written: %w", err)
	}
	stamp, err := buildvcs.OfFile(built)
	if err != nil {
		return fmt.Errorf("nothing was installed and no release is written: read the built lym's stamp: %w", err)
	}
	if err := checkStamp(stamp.Revision, d.commit); err != nil {
		return fmt.Errorf("nothing was installed and no release is written: %w", err)
	}
	return d.installAndSign(source, built, tag)
}

// installAndSign installs the plugins and the binary built, signs the release of source and starts the farm listeners.
// It holds the deploy lock throughout.
func (d signedDeploy) installAndSign(source releaseSource, built, tag string) error {
	const (
		nothingInstalled = "nothing was installed and no release is written"
		wayForward       = "way forward: fix the cause, then deploy again"
	)
	held, err := netstate.HoldDeployLock(d.deployLock)
	if err != nil {
		return fmt.Errorf("%s: %w; %s", nothingInstalled, err, wayForward)
	}
	defer held.Release()
	// The hubs are read before the install: a new lym drains every running listener,
	// and a drained listener's record no longer holds its farm.
	hubs, err := readHubFarms(d.dirs.State)
	if err != nil {
		return fmt.Errorf("%s: %w; %s", nothingInstalled, err, wayForward)
	}
	if err := os.MkdirAll(d.destDir, 0o755); err != nil {
		return fmt.Errorf("%s: %w; %s", nothingInstalled, err, wayForward)
	}

	if err := syncPlugins(d.root, d.home); err != nil {
		return fmt.Errorf("the plugins may be partly synced, lym is not installed and no release is written: %w; %s",
			err, wayForward)
	}
	dest := filepath.Join(d.destDir, d.program.name)
	if err := installBinary(dest, func(out string) error { return copyExecutable(built, out) }); err != nil {
		return fmt.Errorf("the plugins are synced, lym is not installed and no release is written: %w; %s",
			err, wayForward)
	}
	if err := reportInstall(tag, dest); err != nil {
		return fmt.Errorf("lym is installed and no release is written: %w; %s", err, wayForward)
	}
	warnOfOtherLyms(d.destDir, d.program.name)

	if err := d.writeFinishedRelease(source, dest, hubs); err != nil {
		return err
	}
	startListeners(os.Stdout, hubs, func(dir string, argv []string) (string, error) {
		start := exec.Command(dest, argv...)
		start.Dir = dir
		output, err := start.CombinedOutput()
		return string(output), err
	})
	return nil
}

// writeFinishedRelease writes the signed release of source and of the installed binary lym, marked as installed.
// No install of a received release runs meanwhile.
func (d signedDeploy) writeFinishedRelease(source releaseSource, lym string, hubs []hubFarm) error {
	unlock, err := lymrelease.LockInstall(d.dirs.ReleaseDir())
	if err != nil {
		return fmt.Errorf("lym is installed and no release is written: %w", err)
	}
	defer unlock()

	if err := writeRelease(source, d.dirs, lym, hubs); err != nil {
		return fmt.Errorf("lym is installed and no release is written: %w", err)
	}
	// An earlier install of a received release may have broken off and left its marker.
	if err := lymrelease.MarkInstallFinished(d.dirs.ReleaseDir()); err != nil {
		return fmt.Errorf("lym is installed and the release is written, but still marked as unfinished: %w; "+
			"way forward: fix the cause, then deploy again", err)
	}
	return nil
}

// lymForGate returns the lym that runs the release gate: the one installed at dest, or built when there is none.
func lymForGate(dest, built string) (string, error) {
	// Another build than the installed one would drain the hub's farm listener and reconcile the hub's config.
	// The tests build the lym they test from the checkout, whichever lym runs the gate.
	_, err := os.Stat(dest)
	if errors.Is(err, fs.ErrNotExist) {
		return built, nil
	}
	if err != nil {
		return "", fmt.Errorf("stat the installed lym: %w", err)
	}
	return dest, nil
}

// runReleaseGate runs the hub's release gate key on the checkout at root with the binary lym.
// With hostLocal set the whole call runs on this machine.
// An agent's deploy runs the gate on the account of the agent's session.
// Any other deploy runs it on the account of the checkout's sessions.
func runReleaseGate(root, lym string, hostLocal bool) error {
	args := []string{"gate", "test", "--wait", "--gate", gateslot.ReleaseGateKey}
	if hostLocal {
		args = append(args, "--host", beamsetting.GateHostLocal)
	}
	gate := exec.Command(lym, args...)
	gate.Dir = root
	if os.Getenv(agentname.StrandNameEnv) == "" {
		// Environ sets PWD to the directory of the command, as an unset Env does.
		gate.Env = append(gate.Environ(), gateslot.OwnCallEntry)
	}
	gate.Stdout, gate.Stderr = os.Stdout, os.Stderr
	return gate.Run()
}

// errCheckoutMoved marks a deploy that installed nothing because the checkout's HEAD left the commit it tested.
var errCheckoutMoved = errors.New("the checkout's HEAD moved")

// checkUnmoved refuses a checkout at root that no longer is exactly commit.
func checkUnmoved(root, commit string) error {
	head, err := gitOut(root, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	if head != commit {
		return fmt.Errorf("%w from %s to %s while lym was built and tested; way forward: deploy again",
			errCheckoutMoved, commit, head)
	}
	// The plugins are synced from the working tree.
	porcelain, err := gitOut(root, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("git status: %w", err)
	}
	return dirtyError(porcelain)
}

// copyExecutable copies the file src to dst, which it makes executable.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy %s to %s: %w", src, dst, err)
	}
	return out.Close()
}
