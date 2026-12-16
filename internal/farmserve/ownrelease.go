// ownrelease.go installs a pushed release on the machine of an own-user server, as any receiver of releases does.

package farmserve

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
)

// refusedHere returns why this machine takes no release signed, with the way forward, and "" when it takes it.
func refusedHere(machine lymrelease.Machine, signed lymrelease.Signed) string {
	unread := func(err error) string {
		return fmt.Sprintf("its machine's release records are not read: %v; way forward: fix the cause on that machine", err)
	}
	verdict, err := lymrelease.Decide(machine, signed)
	switch {
	case err != nil:
		return unread(err)
	case verdict.Decision == lymrelease.DecisionInstall || verdict.Decision == lymrelease.DecisionCurrent:
		return ""
	case strings.Contains(verdict.Cause, "way forward:"):
		return verdict.Cause
	}
	forward, err := wayPastRefusal(machine, signed, verdict.Decision)
	if err != nil {
		return unread(err)
	}
	return verdict.Cause + "; way forward: " + forward
}

// wayPastRefusal returns what lets machine take a release after it gave decision, neither install nor current, on signed.
func wayPastRefusal(machine lymrelease.Machine, signed lymrelease.Signed, decision lymrelease.Decision) (string, error) {
	const newer = "deploy a newer signed lym"
	if decision == lymrelease.DecisionRefused {
		return newer, nil
	}
	trust, linked, err := lymrelease.Trusted(machine.Dirs)
	switch {
	case err != nil:
		return "", err
	case !linked:
		return "the operator trusts the caller's release key on the farm's machine with `lym machine release trust`, " +
			"from a shell outside any lym session", nil
	case trust.Own:
		return "deploy the new lym on the farm's machine, then end the farm server and run `lym machine start` there", nil
	}
	if _, err := lymrelease.Verify(signed, trust.Key, lymrelease.ThisPlatform()); err != nil {
		return "deploy a lym for the farm's platform signed by the key the farm's machine trusts", nil
	}
	return newer, nil
}

// installOwn installs p's release through the one install of the machine, which every other receiver on it takes too.
// It returns the installed lym to restart as.
// Otherwise it returns why the release is not installed, with the way forward;
// retryAt is then when the caller's connection is to close for a retry, zero for none.
// A server that ends during the install returns neither.
func (u *updater) installOwn(p *incomingUpdate) (binary, refusal string, retryAt time.Time) {
	machine := u.opts.OwnUser.Release
	err := u.installRelease(p.release, p.path)
	var refused *lymrelease.ProbeError
	switch {
	case err != nil && u.ctx.Err() != nil:
		return "", "", time.Time{}
	case errors.As(err, &refused):
		logger.Warn("farmserve: refused a release", "serial", p.release.manifest.Serial, "cause", refused.Cause)
		return "", fmt.Sprintf("the farm refused lym build %s: %s; way forward: %s",
			shortBuild(p.build), refused.Cause, refusedWayForward), time.Time{}
	case err != nil:
		clause, at := u.retryClause()
		return "", fmt.Sprintf("the farm could not install release %d: %v; way forward: fix the cause on the farm machine; %s",
			p.release.manifest.Serial, err, clause), at
	}
	p.release.discard()
	if err := os.Remove(p.path); err != nil {
		logger.Warn("farmserve: an installed release's spool stays", "path", p.path, "err", err)
	}
	logger.Info("farmserve: installed a release", "serial", p.release.manifest.Serial, "build", p.build)
	return machine.Lym, "", time.Time{}
}

// installRelease installs release, whose lym is the file at lym, on the server's machine.
// It returns an error when the machine then holds another lym than the release's.
func (u *updater) installRelease(release *incomingRelease, lym string) error {
	machine := u.opts.OwnUser.Release
	err := lymrelease.Install(u.ctx, machine, release.signed, lymrelease.Parts{Lym: lym, Plugin: release.tarPath})
	if err != nil {
		return err
	}
	installed, err := lymrelease.FileSHA256(machine.Lym)
	if err != nil {
		return fmt.Errorf("read the installed lym: %w", err)
	}
	if installed != release.manifest.LymSHA256 {
		return fmt.Errorf("the machine installed no lym of it: %s", refusedHere(machine, release.signed))
	}
	return recordCurrentRelease(machine, release)
}

// recordCurrentRelease stores release as the release of machine, when machine holds it and records another or none.
// An install writes no record on a machine that already holds the release's lym and plugin.
func recordCurrentRelease(machine lymrelease.Machine, release *incomingRelease) error {
	dir := machine.Dirs.ReleaseDir()
	held, err := lock.AcquireWriteLock(filepath.Join(dir, lymdirs.ReleaseInstallLockName))
	if err != nil {
		return fmt.Errorf("lock the release install: %w", err)
	}
	defer held.Release()
	verdict, err := lymrelease.Decide(machine, release.signed)
	if err != nil || verdict.Decision != lymrelease.DecisionCurrent {
		return err
	}
	stored, found, err := lymrelease.ReadRelease(dir)
	if err != nil {
		return err
	}
	if found && bytes.Equal(stored.Manifest, release.signed.Manifest) && bytes.Equal(stored.Signature, release.signed.Signature) {
		return nil
	}
	tar, err := os.Open(release.tarPath)
	if err != nil {
		return fmt.Errorf("record the release: %w", err)
	}
	defer tar.Close()
	return lymrelease.WriteRelease(dir, release.signed, tar)
}
