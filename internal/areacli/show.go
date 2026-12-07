// show.go is `lym area show`, which prints the kernel's Landlock ABI, the ruleset an area would run under,
// and that ruleset's contract for the hub and for a task worktree's narrowed session.

package areacli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
)

// taskFlag names the flag that picks the task worktree whose session contract show prints.
const taskFlag = "task"

// Stand-ins for the session paths show cannot learn without reading inside the hub, which it never does.
const (
	// taskStandIn names the task worktree when the invocation names none.
	taskStandIn = "<task>"
	// gitDirsStandIn names the git directories of the session's checkouts, which their `.git` entries tell.
	gitDirsStandIn = "<the git directory of the worktree, of its records worktree and of the Bolt checkout>"
	// runDirStandIn names the area's temp directory under the area root, which the supervisor picks when it starts.
	runDirStandIn = "<the area's run directory>"
)

// rightNames names each Landlock filesystem right of areaengine.HandledAccess, in the kernel header's bit order.
var rightNames = []string{
	"execute", "write_file", "read_file", "read_dir", "remove_dir", "remove_file", "make_char", "make_dir", "make_reg",
	"make_sock", "make_fifo", "make_block", "make_sym", "refer", "truncate", "ioctl_dev", "resolve_unix",
}

// shownRule is one rule of the ruleset as show prints it.
type shownRule struct {
	Path   string   `json:"path"`
	Rights []string `json:"rights"`
	Source string   `json:"source"`
}

// shownHub is a recorded hub whose creel socket the area cannot reach.
type shownHub struct {
	Hub        string `json:"hub"`
	Shortname  string `json:"shortname"`
	SocketPath string `json:"socket_path"`
}

// shownContracts are the contracts of the hub's area and of a task worktree's narrowed session.
type shownContracts struct {
	// Hub is the contract of every process of the area that keeps the hub's domain.
	Hub areaengine.Contract `json:"hub"`
	// Session is the contract of a task worktree's session that narrows below the hub's domain.
	Session shownSession `json:"session"`
}

// shownSession is the contract of one task worktree's narrowed session.
type shownSession struct {
	// Worktree is the task worktree the contract is for.
	Worktree string `json:"worktree"`
	// HubWideRoles are the roles whose sessions in a task worktree keep the hub's contract, as the prime's sessions do.
	HubWideRoles []string `json:"hub_wide_roles"`
	// Contract is the narrowed session's contract.
	Contract areaengine.Contract `json:"contract"`
}

// showCmd returns `lym area show`.
func showCmd() *cobra.Command {
	var task string
	cmd := verb(&cobra.Command{
		Use:   "show",
		Short: "print the kernel's Landlock support, the hub's area ruleset and its contract",
		Long: `Prints the kernel's Landlock ABI, every socket grant and every Landlock path
of the hub's area with its rights and its source, derived or file, and each
recorded hub whose creel socket lies outside the granted creel root.

It also prints the ruleset's contract: inside, the paths a process may read,
execute and write; outside, the host exits it may ask of the supervisor, the
sockets it may connect to, its network, which stays open, and its signals.
The contract comes once for the hub's domain, which the prime's sessions and
the hub-wide roles keep, and once for a task worktree's session, which narrows
below it. --task names that worktree by its directory under the hub root;
without it the contract names it ` + taskStandIn + `. A path show cannot learn
without reading inside the hub is named in angle brackets.

The contract is computed from the area file and the machine as they stand when
the command runs. A running area keeps the ruleset it started with until it is
stopped and started again.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, func(ctx context.Context, out io.Writer, _ []string) int {
		return runShow(ctx, out, task)
	})
	cmd.Flags().StringVar(&task, taskFlag, "", "the task worktree, by its directory name under the hub root, whose session contract to print")
	return cmd
}

// runShow prints the ruleset of the area hub of the working directory, and the session contract of the worktree task.
func runShow(ctx context.Context, out io.Writer, task string) int {
	hubPath, ok := outsideAreaHub(ctx, out)
	if !ok {
		return 1
	}
	fields, err := describeArea(hubPath, task)
	if err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, fields)
}

// describeArea answers the fields show prints for the hub at hubPath, with the session contract of the worktree task.
func describeArea(hubPath, task string) (map[string]any, error) {
	p, err := placesOf(hubPath)
	if err != nil {
		return nil, err
	}
	file, err := loadAreaFile(p)
	if err != nil {
		return nil, err
	}
	cfg, err := areaengine.HubConfig(hubPath)
	if err != nil {
		return nil, err
	}
	m, err := gatherMachine()
	if err != nil {
		return nil, err
	}
	geom, err := hostGeometryOf(hubPath, file, cfg, m)
	if err != nil {
		return nil, err
	}
	ruleset := areaengine.Ruleset(geom, file)
	session, err := describeSession(hubPath, geom.AreaRoot, task, m.lymDir, ruleset)
	if err != nil {
		return nil, err
	}
	rules, sockets := []shownRule{}, []shownRule{}
	for _, rule := range ruleset {
		shown := shownRule{Path: rule.Path, Rights: rightsOf(rule.Access), Source: rule.Source}
		rules = append(rules, shown)
		if rule.Access&areaengine.AccessResolveUnix != 0 {
			sockets = append(sockets, shown)
		}
	}
	records, err := hubregistry.Open(p.userStateDir)
	if err != nil {
		return nil, err
	}
	hubs, err := records.Live()
	if err != nil {
		return nil, err
	}
	unreachable := []shownHub{}
	for _, hub := range hubs {
		if hub.SocketPath != "" && !isWithin(hub.SocketPath, geom.CreelRoot) {
			unreachable = append(unreachable, shownHub{Hub: hub.HubPath, Shortname: hub.Shortname, SocketPath: hub.SocketPath})
		}
	}
	fields := map[string]any{
		"hub": hubPath, "rules": rules, "socket_grants": sockets, "hubs_outside_creel_root": unreachable,
		"contract": shownContracts{Hub: areaengine.ContractOf(ruleset), Session: session},
	}
	abi, abiErr := areaengine.LandlockABI()
	fields["landlock_abi"] = abi
	if abiErr != nil {
		fields["landlock_abi_error"] = abiErr.Error()
	}
	return fields, nil
}

// describeSession answers the contract of the session of the task worktree task, narrowed below the hub rules hubRules.
// Its paths are built from the hub's layout alone; an empty task names the worktree taskStandIn.
// The git directories and the area's run directory are named by stand-ins.
// lymDir is the directory of the lym binary, empty for none.
// The farm directory is named whether or not it exists, though a session is granted it only once it does.
// It refuses a task that is not one path element, and one that names a records sibling or the Bolt checkout.
func describeSession(hubPath, areaRoot, task, lymDir string, hubRules []areaengine.Rule) (shownSession, error) {
	if task == "" {
		task = taskStandIn
	}
	if task == "." || task == ".." || strings.ContainsAny(task, "/\x00") {
		return shownSession{}, fmt.Errorf("area: --%s %q names no worktree directly under the hub root; "+
			"way forward: name a task worktree by its directory name, such as the task's slug", taskFlag, task)
	}
	// Every recorded anchor marker reads as absent: a process inside the area writes under the hub,
	// so a read of one there could follow a link out of it.
	location, err := lymcwd.NamedWorktreeThrough(hubPath, task, func(string) ([]byte, error) { return nil, fs.ErrNotExist })
	if err != nil {
		return shownSession{}, fmt.Errorf("area: locate the worktree %s: %w", task, err)
	}
	if fabricengine.RequireDrivableWorktree(location) != nil {
		return shownSession{}, fmt.Errorf("area: --%s %q names a records sibling or the Bolt checkout, not a task worktree; "+
			"way forward: name a task worktree by its directory name, such as the task's slug", taskFlag, task)
	}
	worktree := location.WorktreePath()
	places := areaengine.SessionPlaces{
		HubRoot:       hubPath,
		Worktree:      worktree,
		Records:       fabricengine.RecordsWorktree(location),
		Bolt:          fabriclayout.BoltDir(hubPath),
		AreaRoot:      areaRoot,
		TempDir:       filepath.Join(areaRoot, runDirStandIn),
		GitCommonDirs: []string{gitDirsStandIn},
		FarmDir:       filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.FarmDirName),
		LymDir:        lymDir,
	}
	rules, err := areaengine.SessionRuleset(hubRules, places)
	if err != nil {
		return shownSession{}, err
	}
	return shownSession{Worktree: worktree, HubWideRoles: hubWideRoles, Contract: areaengine.ContractOf(rules)}, nil
}

// rightsOf names the rights of the access mask.
func rightsOf(access uint64) []string {
	names := []string{}
	for bit, name := range rightNames {
		if access&(1<<bit) != 0 {
			names = append(names, name)
		}
	}
	return names
}
