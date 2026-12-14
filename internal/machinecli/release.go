// release.go runs `lym machine release key` and `lym machine release trust`: the release key and the pin of another's.

package machinecli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/output"
)

const (
	// releaseEnvelopeKey is the envelope key the release verbs carry their result under.
	releaseEnvelopeKey = "release"
	// releaseTentRefusal ends a release verb's refusal inside a tent.
	releaseTentRefusal = "this process runs inside a tent, and the release pin and key are this machine's trust root; " +
		"way forward: run the verb in a shell outside any agent session"
)

// runReleaseKey creates this machine's release key when it has none, prints its public key and returns the exit code.
// It refuses inside a tent, and on a machine whose pin names a key that is not its own, creating no key.
func runReleaseKey(out io.Writer, d deps) int {
	const verb = "lym machine release key: "
	if d.inTent() {
		return output.Err(out, verb+releaseTentRefusal)
	}
	fail := func(err error) int {
		return output.Err(out, verb+err.Error()+"; way forward: fix the file it names, or remove a broken pin with "+
			"lym machine release trust --clear, then run the verb again")
	}
	dirs, err := d.releaseDirs()
	if err != nil {
		return fail(err)
	}
	trust, linked, err := lymrelease.Trusted(dirs)
	if err != nil {
		return fail(err)
	}
	if linked && !trust.Own {
		return output.Err(out, verb+"this machine pins another machine's release key, so it installs releases and signs none; "+
			"way forward: remove the pin with lym machine release trust --clear, then run the verb again")
	}
	key, err := lymrelease.EnsureKey(dirs)
	if err != nil {
		return fail(err)
	}
	return output.Ok(out, map[string]any{releaseEnvelopeKey: lymrelease.EncodeKey(key)})
}

// runReleaseTrust pins key as the release key of machine, or removes the pin when clear is set.
// It returns the exit code.
// A new pin replaces the earlier one, and both forms forget the refused release.
// It refuses inside a tent.
func runReleaseTrust(out io.Writer, d deps, machine, key string, clear bool) int {
	const verb = "lym machine release trust: "
	if d.inTent() {
		return output.Err(out, verb+releaseTentRefusal)
	}
	fail := func(err error) int {
		return output.Err(out, verb+err.Error()+"; way forward: fix the cause it names, then run the verb again")
	}
	dirs, err := d.releaseDirs()
	if err != nil {
		return fail(err)
	}
	if clear {
		if err := lymrelease.ClearPin(dirs); err != nil {
			return fail(err)
		}
		return output.Ok(out, map[string]any{releaseEnvelopeKey: map[string]any{"cleared": true}})
	}
	publicKey, err := lymrelease.ParseKey(key)
	if err != nil {
		return output.Err(out, verb+err.Error()+"; way forward: pass the public key as lym machine release key "+
			"prints it on the signing machine")
	}
	pin := lymrelease.Pin{Machine: machine, PublicKey: publicKey}
	if err := lymrelease.WritePin(dirs, pin); err != nil {
		return fail(err)
	}
	return output.Ok(out, map[string]any{releaseEnvelopeKey: pin})
}
