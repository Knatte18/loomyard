// Package versioncli builds `lym version`.
// The verb prints the running lym's build and the release serial this machine holds.
// A check of two paired machines reads it to tell which lym each one runs.
// The serial is the one the manifest in the machine's release directory names.
// A machine that holds no release says so in a note, and a manifest that does not read is named beside the build.
package versioncli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/lymrelease"
)

// versionEnvelopeKey is the envelope key the verb carries its result under.
const versionEnvelopeKey = "version"

// deps holds the seams the verb reads through, so a test hands in a build and a release directory of its own.
type deps struct {
	// build returns the running binary's VCS identity.
	build func() buildvcs.Identity
	// channel returns the build channel the deploy tool stamped, empty for an unstamped build.
	channel func() string
	// releaseDir returns the directory that holds this machine's release.
	releaseDir func() (string, error)
}

// Command returns the cobra command for `lym version`.
func Command() *cobra.Command {
	return newCommand(deps{
		build:   buildvcs.Running,
		channel: func() string { return buildinfo.Channel },
		releaseDir: func() (string, error) {
			dirs, err := netstate.PeerDirs()
			if err != nil {
				return "", err
			}
			return dirs.Release.ReleaseDir(), nil
		},
	})
}

// newCommand builds `lym version` over d.
func newCommand(d deps) *cobra.Command {
	return &cobra.Command{
		Use:         "version",
		Short:       "print the running lym's build and the release serial this machine holds",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `version prints the running lym's build: its commit, shortened and marked when the
tree was modified, the full revision, the modified flag, the commit time and the
channel the deploy tool stamped. It also prints the serial of the release this
machine holds, or a note that it holds none. It changes nothing and runs from
any directory.

Example:
  lym version`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runVersion(cmd.OutOrStdout(), d))
			return nil
		},
	}
}

// runVersion prints the build and the release serial this machine holds, and returns the exit code.
// A release directory that does not resolve, or a manifest that does not read, is named in release_error.
// Neither fails the verb.
func runVersion(out io.Writer, d deps) int {
	id := d.build()
	result := map[string]any{"build": id.Label(), "vcs_revision": id.Revision, "vcs_modified": id.Modified}
	if !id.Time.IsZero() {
		result["vcs_time"] = id.Time
	}
	if channel := d.channel(); channel != "" {
		result["channel"] = channel
	}
	serial, held, err := heldSerial(d)
	switch {
	case err != nil:
		result["release_error"] = err.Error()
	case held:
		result["release_serial"] = serial
	default:
		result["release_note"] = "this machine holds no release"
	}
	return output.Ok(out, map[string]any{versionEnvelopeKey: result})
}

// heldSerial returns the serial of the release this machine holds, and false when it holds none.
func heldSerial(d deps) (uint64, bool, error) {
	dir, err := d.releaseDir()
	if err != nil {
		return 0, false, err
	}
	return lymrelease.ReleaseSerial(dir)
}
