// session.go holds the hidden verb a pane runs ahead of a session's provider line.
// Inside an area it narrows the session to the folders its role needs before the provider starts.

package areacli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// sessionShell is the shell a provider line runs in, whose dialect the line is written in.
const sessionShell = "/bin/sh"

// sessionCmd returns the hidden `lym area session`.
func sessionCmd() *cobra.Command {
	var line string
	cmd := verb(&cobra.Command{
		Use:   areaengine.SessionVerb + " --" + areaengine.SessionCommandFlag + " <line>",
		Short: "run a session's provider line in the session's own domain",
		Long: `Runs the provider line of a session that a pane starts, and answers its exit
code. Inside an area, a session of a task worktree first narrows itself below
the area's domain to its pair, the Bolt checkout, their git directories and the
area's temp directory, which every session of the area shares. A session of the
prime, of the orch or of a role that starts strands keeps the area's domain.
Outside an area the line runs as it is.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceInternal, func(ctx context.Context, out io.Writer, _ []string) int {
		code, err := runSession(ctx, line)
		if err != nil {
			logger.Error("area: the session did not start", "err", err)
			return output.Err(out, err.Error())
		}
		return code
	})
	cmd.Flags().StringVar(&line, areaengine.SessionCommandFlag, "", "the provider line, in the pane shell's dialect")
	_ = cmd.MarkFlagRequired(areaengine.SessionCommandFlag)
	return cmd
}

// runSession runs line in sessionShell as this process's child and answers its exit code.
// Inside an area it first narrows this process to the session's own domain, which the child inherits.
// The process waits on its child rather than replacing itself, so the pane's foreground process is never a shell.
// An error says why no line ran.
func runSession(ctx context.Context, line string) (int, error) {
	hubKey, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return 1, err
	}
	narrowed := false
	if inside {
		narrowed, err = narrowSession(ctx, hubKey)
		if err != nil {
			return 1, err
		}
	}
	// The pane's interrupt and quit keys reach the provider, which handles them; this process outlives them.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT)
	cmd := exec.Command(sessionShell, shell.Posix().CommandFlag(), line)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if narrowed {
		cmd.Env = append(os.Environ(), areaengine.SessionNarrowedEnv+"=1")
	}
	logger.Info("area: run a session's provider line", "shell", sessionShell, "narrowed", narrowed)
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("area: start %s for the session's provider line: %w", sessionShell, err)
	}
	return exitCodeOf(cmd.Wait())
}

// hubWideRoles are the roles whose sessions keep the hub's whole domain.
// The orchestrator acts across the hub's worktrees.
// Every other role here starts strands through the hub's tmux server.
// A session of the prime keeps the hub's domain too.
// Its verbs create, start, land and remove the hub's task worktrees and act across them.
// A narrowed session is never granted that server's socket.
// The driver, the tackler and the piecer drive a run or repair its drive.
// Webster's Merriam and cold recovery sessions and the weaver's batch session reach the card gate's cold fixer.
// The two fixers start the strand a failed gate asks for.
var hubWideRoles = []string{
	agentname.RoleOrch, agentname.RoleDriver, agentname.RoleTackler, agentname.RolePiecer,
	websterengine.MerriamStrandRole, string(websterengine.RoleRecovery), weaverengine.BatchStrandRole,
	gatefixer.RoleVerifyFixer, gatefixer.RoleGateFixer,
}

// narrowSession narrows this process to the domain of the session the pane starts, inside the area keyed hubKey.
// The strand name the pane's launch line exports decides whether the session narrows.
// A session that keeps the hub's domain is left as it is.
// It answers whether it narrowed the process.
func narrowSession(ctx context.Context, hubKey string) (bool, error) {
	strand := os.Getenv(agentname.StrandNameEnv)
	narrows, err := areaengine.NarrowsToPair(strand, hubWideRoles)
	if err != nil {
		return false, err
	}
	if !narrows {
		logger.Info("area: the session keeps the hub's domain", "strand", strand)
		return false, nil
	}
	places, err := sessionPlaces(ctx)
	if err != nil {
		return false, err
	}
	hubRules, err := areaengine.HubRulesFromInside(hubKey)
	if err != nil {
		return false, err
	}
	rules, err := areaengine.SessionRuleset(hubRules, places)
	if err != nil {
		return false, err
	}
	logger.Info("area: the session narrows to its pair", "strand", strand, "worktree", places.Worktree)
	for _, rule := range rules {
		logger.Debug("area: session Landlock rule", "path", rule.Path, "rights", fmt.Sprintf("%#x", rule.Access))
	}
	if err := areaengine.Narrow(rules); err != nil {
		return false, err
	}
	return true, nil
}

// sessionPlaces gathers the folders of the session whose working directory is the invocation's.
// The working directory lies in the session's worktree or its records sibling.
// The git directories are the common ones of the worktree, its records sibling and the Bolt checkout.
// The farm directory is left empty while it does not exist, since a rule needs an existing path.
func sessionPlaces(ctx context.Context) (areaengine.SessionPlaces, error) {
	cwd, err := canonicalCwd(ctx)
	if err != nil {
		return areaengine.SessionPlaces{}, err
	}
	location, err := lymcwd.ResolveWithin(cwd)
	if err != nil {
		return areaengine.SessionPlaces{}, fmt.Errorf("area: the session's directory %s lies in no worktree of a hub: %w; "+
			"way forward: start the session from a pane of a worktree of the hub", cwd, err)
	}
	areaRoot := os.Getenv(tmuxTempDirEnv)
	if areaRoot == "" {
		return areaengine.SessionPlaces{}, fmt.Errorf("area: the session's %s is unset, so its area root is unknown; "+
			"way forward: start the session through a pane of the area's server", tmuxTempDirEnv)
	}
	places := areaengine.SessionPlaces{
		HubRoot:  location.HubPath,
		Worktree: location.WorktreePath(),
		Records:  fabricengine.RecordsWorktree(location),
		Bolt:     fabriclayout.BoltDir(location.HubPath),
		TempDir:  os.TempDir(),
		AreaRoot: areaRoot,
		FarmDir:  ifExists(filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.FarmDirName)),
	}
	for _, checkout := range []string{places.Worktree, places.Records, places.Bolt} {
		geometry, err := dotgit.Read(checkout)
		if err != nil {
			return areaengine.SessionPlaces{}, fmt.Errorf("area: read the git directory of %s: %w; "+
				"way forward: repair the checkout, or run the session in the prime", checkout, err)
		}
		places.GitCommonDirs = append(places.GitCommonDirs, geometry.CommonDir)
	}
	binary, err := selfexec.LymBinary()
	if err != nil {
		return areaengine.SessionPlaces{}, fmt.Errorf("area: find the running lym binary: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return areaengine.SessionPlaces{}, fmt.Errorf("area: resolve the lym binary %s: %w", binary, err)
	}
	places.LymDir = filepath.Dir(resolved)
	return places, nil
}
