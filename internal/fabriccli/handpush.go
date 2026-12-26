// handpush.go registers the git-push verb, a push by hand that passes the check for secrets.

package fabriccli

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// addHandPushVerb registers the git-push subcommand on cmd.
func addHandPushVerb(cmd *cobra.Command) {
	handPushCmd := &cobra.Command{
		Use:         fabriclayout.HandPushVerb + " [<git-push-argument>...]",
		Args:        cobra.ArbitraryArgs,
		Short:       "run git push by hand, behind the check for secrets",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Run git push with the arguments after --, in the current directory or the one
--dir names, once the commits it would send pass the check every lym push passes.
It takes the refspecs and flags git push takes, a deletion included, but no source
other than a commit or a tag of one, no flag that negates the dry run and no push
of submodules.
The push is refused when a commit origin lacks adds a file with a secret's name,
or a line holding a private key or a GitHub, Slack or Anthropic token. The error
names the commit, the file, the line and the form, never the secret.
The check reads the commits origin lacks, whatever remote the push names.
In a hub, a text that only looks like a secret passes once fabric.secret_fixtures
lists the fingerprint the error names. Outside a hub nothing configures the check,
so the operator pushes such a text from their own shell.

Example:
  lym fabric git-push --dir /hub/main -- origin main`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			cwd, err := lymcwd.CwdFrom(cmd.Context())
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			dir, _ := cmd.Flags().GetString("dir")
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cwd, dir)
			}
			pushed, err := fabricengine.HandPush(dir, args)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			// A nil slice would print as null.
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"pushed": append([]string{}, pushed...)}))
			return nil
		},
	}
	handPushCmd.Flags().String("dir", "", "the directory to push from (default: the current directory)")
	cmd.AddCommand(handPushCmd)
}
