// `hubsverb.go` implements `lym creel hubs`, which lists the live hub records that mail across hubs can address.

package creelcli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/preflight"
)

// `currentHubPath` resolves the hub of the cwd ctx carries.
func currentHubPath(ctx context.Context) (string, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return "", err
	}
	location, _, err := preflight.ResolveMode(cwd)
	if err != nil {
		return "", err
	}
	return location.HubPath, nil
}

// `daemonAnswers` reports whether a daemon accepts a connection on the socket.
// It starts no daemon.
func daemonAnswers(socketPath string) bool {
	conn, err := creelengine.DialSocket(socketPath)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// `hubsCmd` returns the `creel hubs` verb.
func hubsCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "hubs",
		Short:       "list the other hubs of this machine that creel mail can reach",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to find the name to mail another hub's agent by, and whether its mail is obeyed here.

It prints {"hubs":[{shortname, hub_path, repository, daemon_answers, trusted}]}
for the machine's recorded hubs whose shortname record still reads the shortname
they recorded. repository is the GitHub owner/repo of the hub's origin remote; a
hub with none shows no_repository, the reason, instead, and is never trusted.
daemon_answers says whether its daemon answers on its socket; the verb starts
none and writes no record. trusted says whether this hub's creel.trusted_hubs
lists the repository.

Mail a strand of one by its full name: lym creel post <shortname>:orch "<text>".

Example:
  lym creel hubs`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, 0, func(_ *creelengine.Client, _ io.Writer) (result, error) {
				hubPath, err := currentHubPath(cmd.Context())
				if err != nil {
					return result{}, err
				}
				records, err := openRecords()
				if err != nil {
					return result{}, err
				}
				live, err := records.Live()
				if err != nil {
					return result{}, err
				}
				cfg, err := creelconfig.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath)})
				if errors.Is(err, configengine.ErrInvalid) {
					return result{}, fmt.Errorf("%w; way forward: correct the file with `lym config creel`", err)
				}
				if err != nil {
					return result{}, err
				}
				root, err := lymtemp.ProcessRoot()
				if err != nil {
					return result{}, fmt.Errorf("open the lymtemp root: %w", err)
				}
				directory := newHubDirectory(creelengine.Geometry{HubPath: hubPath}, root.Path(), records, nil)
				hubs := make([]map[string]any, 0, len(live))
				for _, entry := range live {
					answers := false
					if geometry, err := directory.Geometry(entry.HubPath); err == nil {
						answers = daemonAnswers(geometry.SocketPath)
					}
					fields := map[string]any{"shortname": entry.Shortname, "hub_path": entry.HubPath, "daemon_answers": answers}
					repository, err := directory.RepositoryName(entry.HubPath)
					if err != nil {
						fields["no_repository"] = err.Error()
					} else {
						fields["repository"] = repository
					}
					fields["trusted"] = creelengine.ListsRepository(cfg.TrustedHubs, repository)
					hubs = append(hubs, fields)
				}
				return result{fields: map[string]any{"hubs": hubs}}, nil
			})
		},
	}
}
