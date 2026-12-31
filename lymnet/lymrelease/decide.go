// decide.go decides what a receiving machine does with an offered release.

package lymrelease

import "fmt"

// Decision says what a machine does with an offered release.
type Decision int

// The decisions on an offered release.
const (
	// DecisionNone installs nothing and records nothing.
	DecisionNone Decision = iota
	// DecisionDev installs nothing because the machine runs a dev build.
	DecisionDev
	// DecisionRefused installs nothing because the machine refused this release or a newer one.
	DecisionRefused
	// DecisionCurrent installs nothing because the machine already holds the release.
	DecisionCurrent
	// DecisionInstall installs the release, or completes an install of it that broke off.
	DecisionInstall
)

// DevBuildCause says why a dev build installs no release.
const DevBuildCause = "this lym is a dev build; way forward: run a production deploy on this machine"

// Verdict is a decision on an offered release with its grounds.
type Verdict struct {
	Decision Decision
	// Manifest is the offered release's verified manifest, and zero when it did not verify.
	Manifest Manifest
	// Cause says why the release is not installed, and is empty for a release that is current or to be installed.
	Cause string
}

// Decide says what machine does with the offered release signed.
// A release that does not verify against the trusted key gets DecisionNone and is judged again at its next offer.
func Decide(machine Machine, signed Signed) (Verdict, error) {
	trust, linked, err := Trusted(machine.Dirs)
	if err != nil {
		return Verdict{}, err
	}
	if !linked {
		return Verdict{Cause: "this machine trusts no release key"}, nil
	}
	manifest, err := Verify(signed, trust.Key, ThisPlatform())
	if err != nil {
		return Verdict{Cause: err.Error()}, nil
	}
	verdict := func(decision Decision, cause string) (Verdict, error) {
		return Verdict{Decision: decision, Manifest: manifest, Cause: cause}, nil
	}
	if trust.Own {
		return verdict(DecisionNone, "this machine signs releases with the trusted key, so it installs none")
	}
	installed, found, err := ReleaseSerial(machine.Dirs.ReleaseDir())
	if err != nil {
		return Verdict{}, err
	}
	if found && manifest.Serial < installed {
		return verdict(DecisionNone, fmt.Sprintf("release serial %d is older than the installed %d", manifest.Serial, installed))
	}
	if !machine.Production {
		return verdict(DecisionDev, DevBuildCause)
	}
	refusal, refused, err := ReadRefused(machine.Dirs)
	if err != nil {
		return Verdict{}, err
	}
	if refused && manifest.Serial <= refusal.Serial {
		return verdict(DecisionRefused, refusal.Cause)
	}
	held, err := Holds(machine, manifest)
	if err != nil {
		return Verdict{}, err
	}
	if !held {
		return verdict(DecisionInstall, "")
	}
	unfinished, err := installUnfinished(machine.Dirs.ReleaseDir())
	if err != nil {
		return Verdict{}, err
	}
	if unfinished {
		return verdict(DecisionInstall, "")
	}
	return verdict(DecisionCurrent, "")
}
