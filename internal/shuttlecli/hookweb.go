// hookweb.go implements the hidden hook-web verb.
// A session's before-tool hook runs it on each web search and page fetch, to log the lookup in the hub's web log.

package shuttlecli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookWebCmd builds the hidden hook-web verb, run only by a session's before-tool hook on a web search or page fetch.
// It prints nothing on success;
// a failure goes to standard error and the exit code is 0 either way, so the hook never disturbs the session.
func hookWebCmd() *cobra.Command {
	return &cobra.Command{
		Use:    shuttleengine.WebHookVerb + " <engine>",
		Short:  "log the web search or page fetch on standard input in the hub's web log (run by the hook)",
		Hidden: true,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `hook-web reads the engine's before-tool hook input from standard input. For a
web search or a page fetch it appends one line to the hub's web log, beside the
hub's event record in the Bolt checkout: the query or the URL, the calling
strand, the task that strand serves and the provider's id of the session. It
finds the hub from the working directory, anywhere under a worktree's anchored
directory. Any other tool call logs nothing. It prints nothing on success; a
failure, such as a working directory in no hub, goes to standard error, and the
exit code is always 0.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			if err := hookWeb(cmd, args[0]); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "shuttle: "+err.Error())
			}
			return nil
		},
	}
}

// hookWeb logs the web lookup that the hook input on the command's standard input describes.
// The named engine parses the input,
// and the line goes to the web log of the hub that the command's working directory lies in.
func hookWeb(cmd *cobra.Command, engine string) error {
	parser, ok := shuttleengines.WebLookupParser(engine)
	if !ok {
		return fmt.Errorf("the engine %q has no web hook; the registered engines: %s", engine, strings.Join(shuttleengines.Names(), ", "))
	}
	payload, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return fmt.Errorf("could not read the hook input: %w", err)
	}
	lookup, isWeb, err := parser.WebLookup(payload)
	if err != nil || !isWeb {
		return err
	}
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return err
	}
	location, err := lymcwd.ResolveWithin(cwd)
	if err != nil {
		return err
	}
	return boardengine.RecordWebLookups(fabriclayout.BoardDir(location.HubPath), webLookupDraft(lookup, os.Getenv(agentname.StrandNameEnv)))
}

// webLookupDraft words lookup as a web log line of the session whose strand name is strand.
// The actor is the strand, or the operator for a session with none, and the entry is the task the strand serves.
func webLookupDraft(lookup shuttleengine.WebLookup, strand string) hubevents.Draft {
	kind := hubevents.KindWebSearch
	if lookup.Fetch {
		kind = hubevents.KindWebFetch
	}
	actor := strand
	if actor == "" {
		actor = hubevents.ActorOperator
	}
	return hubevents.Draft{Actor: actor, Entry: hubevents.Entry{Slug: agentname.TaskSlug(strand)}, Kind: kind, What: lookup.Target, Session: lookup.SessionID}
}
