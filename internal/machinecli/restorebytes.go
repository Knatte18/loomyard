// restorebytes.go builds `lym machine restore-bytes`, which measures what a language's first restore sends,
// and the hidden stage that confines that restore.

package machinecli

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Knatte18/tenter/tenter"
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/restorebytes"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// restoreBytesStageName is the hidden verb the measurement starts to confine the restore and run it.
const restoreBytesStageName = "restore-bytes-stage"

// The flags of the restore-bytes verbs.
const (
	restoreLanguageFlag = "language"
	stagePortFlag       = "port"
	stageWriteFlag      = "write"
	stageUnreadableFlag = "unreadable"
)

// agentCacheDirName is the directory in the measurement's run directory that stands in for the hub's agent cache.
const agentCacheDirName = "agent-cache"

// eventsFileName is the file in the measurement's events directory the proxy appends its events to.
const eventsFileName = "events.jsonl"

// newRestoreBytesCommands builds `lym machine restore-bytes` and its hidden stage.
func newRestoreBytesCommands() []*cobra.Command {
	measure := &cobra.Command{
		Use:         "restore-bytes --language <row> <dir>",
		Short:       "measure the bytes a language's first restore sends from a checkout, in a tent of its own",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `restore-bytes runs the restore command of the language row --language names
in dir, a fresh checkout that holds no restored output, and reports the bytes the
restore sent to each host. The restore runs with an empty agent cache and the
agent policy lym ships, behind a proxy of its own in log mode, confined so its
every TCP connect reaches that proxy. No hub's tenter config is read or changed,
and no approval is asked. The result names the policy's session_bytes budget
and each budget the restore passed.

The restore writes its output into dir. The verb exits non-zero when the restore
fails, still reporting what it sent.

Example:
  lym machine restore-bytes --language typescript ~/scratch/lym-typescript`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			language, _ := cmd.Flags().GetString(restoreLanguageFlag)
			clihelp.SetExit(cmd.Context(), runRestoreBytes(cmd, language, args[0]))
			return nil
		},
	}
	measure.Flags().String(restoreLanguageFlag, "", "the language `row` whose restore command runs")
	_ = measure.MarkFlagRequired(restoreLanguageFlag)

	stage := &cobra.Command{
		Use:         restoreBytesStageName + " --port <port> <restore>...",
		Short:       "confine this process to a measured restore's tent and run the restore",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Args:        cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			port, _ := cmd.Flags().GetInt(stagePortFlag)
			writable, _ := cmd.Flags().GetStringArray(stageWriteFlag)
			unreadable, _ := cmd.Flags().GetStringArray(stageUnreadableFlag)
			code, err := restorebytes.RunStage(port, writable, unreadable, args, cmd.OutOrStdout(), cmd.ErrOrStderr())
			if err != nil {
				code = output.Err(cmd.ErrOrStderr(), err.Error())
			}
			clihelp.SetExit(cmd.Context(), code)
			return nil
		},
	}
	stage.Flags().Int(stagePortFlag, 0, "the proxy's `port`, the one TCP port the restore may connect to")
	_ = stage.MarkFlagRequired(stagePortFlag)
	stage.Flags().StringArray(stageWriteFlag, nil, "a `directory` the restore may write; repeatable")
	stage.Flags().StringArray(stageUnreadableFlag, nil, "a `path` the restore may not read; repeatable")
	return []*cobra.Command{measure, stage}
}

// runRestoreBytes measures the restore of the row named language in dir and writes the result to cmd's output.
// It answers the exit code.
func runRestoreBytes(cmd *cobra.Command, language, dir string) int {
	out := cmd.OutOrStdout()
	row, ok := langtable.Shipped().Lookup(language)
	names := strings.Join(restoreRows(langtable.Shipped()), ", ")
	if !ok {
		return output.Err(out, fmt.Sprintf("the language row %q does not exist; way forward: name one of %s", language, names))
	}
	if len(row.Tent.Restore) == 0 {
		return output.Err(out, fmt.Sprintf("the language row %q names no restore command; way forward: name one of %s", language, names))
	}
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		return output.Err(out, err.Error())
	}
	request, err := restoreRequest(row, dir, cmd.ErrOrStderr())
	if err != nil {
		return output.Err(out, err.Error())
	}
	report, err := restorebytes.Measure(cmd.Context(), request)
	if err != nil {
		return output.Err(out, err.Error())
	}
	fields := map[string]any{"restore_bytes": map[string]any{
		"language":             language,
		"dir":                  request.Dir,
		"restore":              row.Tent.Restore,
		"sent_bytes":           report.Sent,
		"refused_requests":     report.Refused,
		"session_bytes_budget": report.SessionBudget,
		"hosts":                report.Hosts,
		"budget_events":        report.Budgets,
	}}
	if report.RestoreErr != nil {
		return output.ErrFields(out, fmt.Sprintf("%v; way forward: read the restore's output above, fix its cause, then run the verb again on a fresh checkout", report.RestoreErr), fields)
	}
	return output.Ok(out, fields)
}

// restoreRequest builds the measurement of row's restore in dir, its run directory a new one under lym's temp root.
// The agent cache lies empty in that run directory, and the restore's output goes to restoreOutput.
// The restore's temp directory is the run directory's session directory,
// and the events file lies in a second new directory, which the restore may not write.
func restoreRequest(row langtable.Row, dir string, restoreOutput io.Writer) (restorebytes.Request, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return restorebytes.Request{}, fmt.Errorf("resolve the checkout %s: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return restorebytes.Request{}, fmt.Errorf("resolve the checkout %s: %w; way forward: name a readable fresh checkout of the project", abs, err)
	}
	if !info.IsDir() {
		return restorebytes.Request{}, fmt.Errorf("the checkout %s is no directory; way forward: name a fresh checkout of the project", abs)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return restorebytes.Request{}, fmt.Errorf("find the home directory: %w; way forward: set HOME", err)
	}
	runDir, err := lymtemp.MkdirTemp("restore-bytes-")
	if err != nil {
		return restorebytes.Request{}, err
	}
	settings, _, err := tenting.RowTentSettings(row, runDir, filepath.Join(runDir, agentCacheDirName), home)
	if err != nil {
		return restorebytes.Request{}, err
	}
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		return restorebytes.Request{}, err
	}
	tempDir, err := lymtemp.SessionDir(root.Path(), runDir)
	if err != nil {
		return restorebytes.Request{}, err
	}
	eventsDir, err := lymtemp.MkdirTemp("restore-bytes-events-")
	if err != nil {
		return restorebytes.Request{}, err
	}
	unreadable, err := credentialPaths(home)
	if err != nil {
		return restorebytes.Request{}, err
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return restorebytes.Request{}, err
	}
	return restorebytes.Request{
		Dir:        abs,
		Restore:    row.Tent.Restore,
		Settings:   settings,
		Policy:     tenting.ShippedAgentPolicy(),
		Home:       home,
		RunDir:     runDir,
		TempDir:    tempDir,
		EventsPath: filepath.Join(eventsDir, eventsFileName),
		Stage: func(port int, writable, restore []string) []string {
			return stageArgs(lym, port, writable, unreadable, restore)
		},
		Output: restoreOutput,
	}, nil
}

// credentialPaths answers each path no tent may read.
// Those are lym's credential directory and the token files an older lym left.
// They are also gh's hosts file and the npm config files of fnm's Node installs under home.
// The account's own home is covered too, since a call may set HOME to another directory.
// The paths are resolved in this process, since the stage runs on the policy's environment, which may move them.
// Inside a tent it answers none: the outer tent already withholds them,
// and it lets no process list the directories a narrower read grant is built from.
func credentialPaths(home string) ([]string, error) {
	if tenting.Inside() {
		return nil, nil
	}
	account, err := user.Current()
	if err != nil {
		return nil, fmt.Errorf("find the account's home directory, whose tokens the restore may not read: %w; way forward: give this user an account entry", err)
	}
	accountPaths, err := githubclient.DefaultTokenPaths(account.HomeDir)
	if err != nil {
		return nil, err
	}
	// A failed move of old token files still answers the directory, and the files it left are listed below.
	credentialDir, err := githubclient.CredentialDir()
	if credentialDir == "" {
		return nil, err
	}
	oldPlace, err := githubclient.OldPlaceTokenFiles()
	if err != nil {
		return nil, fmt.Errorf("list the token files in lym's config directory, which the restore may not read: %w; way forward: make that directory readable for this user", err)
	}
	paths := append([]string{credentialDir}, oldPlace...)
	if hosts, ok := githubclient.GHHostsFile(); ok {
		paths = append(paths, hosts)
	}
	paths = append(paths, tenting.NodeConfigFiles(home)...)
	paths = append(paths, accountPaths...)
	paths = append(paths, tenting.NodeConfigFiles(account.HomeDir)...)
	// The stage runs in the checkout, so a relative path would name another file there.
	for i, path := range paths {
		if paths[i], err = filepath.Abs(path); err != nil {
			return nil, fmt.Errorf("resolve %s, which the restore may not read: %w", path, err)
		}
	}
	return paths, nil
}

// stageArgs answers the argument list that runs restore under the hidden stage of the lym binary lym.
func stageArgs(lym string, port int, writable, unreadable, restore []string) []string {
	args := []string{lym, "machine", restoreBytesStageName, "--" + stagePortFlag, strconv.Itoa(port)}
	for _, dir := range writable {
		args = append(args, "--"+stageWriteFlag, dir)
	}
	for _, path := range unreadable {
		args = append(args, "--"+stageUnreadableFlag, path)
	}
	return append(append(args, "--"), restore...)
}

// restoreRows answers the names of table's rows that name a restore command, in file order.
func restoreRows(table langtable.Table) []string {
	var names []string
	for _, row := range table.Rows() {
		if len(row.Tent.Restore) > 0 {
			names = append(names, row.Name)
		}
	}
	return names
}
