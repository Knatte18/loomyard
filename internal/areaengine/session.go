// session.go is the pure core of a session's own Landlock domain, nested below its hub's:
// which sessions narrow, the folders a narrowed session keeps, the ruleset that grants them,
// and the pane line that has a session narrow itself before its provider starts.

package areaengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/shell"
)

// The hidden verb a pane runs ahead of a session's provider line, and the flag that carries the line.
const (
	// SessionVerb is the name of the verb under the area group.
	SessionVerb = "session"
	// SessionCommandFlag names the flag whose value is the provider line the verb runs.
	SessionCommandFlag = "command"
)

// SessionNarrowedEnv is the environment key a narrowed session's processes carry, set to "1".
// A process that must start a hub-wide service reads it and refuses, since the service would inherit the narrowed domain.
const SessionNarrowedEnv = "LYM_AREA_NARROWED"

// NarrowsToPair reports whether the session whose strand is named strandName narrows its domain to its pair.
// A session of a task worktree, whose name carries the task's slug, narrows.
// A session of the prime, whose name carries no slug, keeps the hub's domain.
// Its verbs create, start, land and remove the hub's task worktrees and act across them, so they need the hub's domain.
// So does a session whose role, or a numbered form of it, is one of hubWideRoles.
// hubWideRoles are the roles whose sessions act across the hub's worktrees.
// They also include the roles that start strands through the hub's tmux server.
// A narrowed session is never granted that server's socket.
// It fails for a name that does not parse, naming the way forward, so no session starts on a guess.
func NarrowsToPair(strandName string, hubWideRoles []string) (bool, error) {
	name, err := agentname.Parse(strandName)
	if err != nil {
		return false, fmt.Errorf("area: the session's strand name %q does not parse: %w; "+
			"way forward: start the session through lym, which names its strand", strandName, err)
	}
	if name.Slug == "" {
		return false, nil
	}
	for _, role := range hubWideRoles {
		if agentname.MatchesRole(name.Role, role) {
			return false, nil
		}
	}
	return true, nil
}

// SessionPlaces carries the paths a narrowed session's domain is made of, each told by the caller that gathered them.
// A path left empty gets no rule.
type SessionPlaces struct {
	// HubRoot is the hub's root directory, whose hub-wide grant the session's domain leaves out.
	HubRoot string
	// Worktree is the session's own worktree.
	Worktree string
	// Records is the records worktree of the session's pair.
	Records string
	// Bolt is the hub's Bolt checkout: the board, the specs, the stencils, the hub's config and its machine-local state.
	// It is granted whole with write.
	// A narrowed session can still rewrite the config, stencils, specs and board that hub-wide sessions read from it.
	Bolt string
	// AreaRoot is the area's temp root, whose grant the session's domain leaves out.
	// It holds the hub's tmux socket directory and the temp files of every session.
	AreaRoot string
	// TempDir is the area's temp directory, the TMPDIR the area sets, which lies under AreaRoot.
	// Every session of the area shares it, so a narrowed session can read and write the others' temp files.
	TempDir string
	// GitCommonDirs are the git directories of the pair's and the Bolt checkout's repositories.
	// They hold the objects and refs.
	GitCommonDirs []string
	// FarmDir is the hub's farm directory, which holds the socket gate calls reach the farm through.
	FarmDir string
	// LymDir is the directory of the lym binary the session runs.
	LymDir string
}

// SessionRuleset answers the Landlock rules of a session narrowed to its pair.
// The session's domain nests below the area whose rules are hubRules.
// It keeps every rule of hubRules but the hub-wide grant on the hub root and the grant on the area root.
// So the session keeps the area's grants outside the hub, its socket grants among them.
// In place of the area root it grants every right but connecting on the area's temp directory.
// Every session of the area shares that directory.
// Inside the hub it grants every right but connecting to a socket on the pair's worktrees and the Bolt checkout.
// It grants the same on the git directories of their repositories.
// It grants connecting in the farm directory, since the farm's listener may run in another session's domain.
// It grants reading and executing the directory of the lym binary when that directory lies in the hub.
// It grants nothing on the hub's tmux socket, through which a command would start outside the session's domain.
// It fails when hubRules holds no rule on the hub root, since the session could then not narrow at all.
func SessionRuleset(hubRules []Rule, places SessionPlaces) ([]Rule, error) {
	builder := rulesBuilder{}
	found, foundAreaRoot := false, false
	for _, rule := range hubRules {
		if rule.Path == places.HubRoot {
			found = true
			continue
		}
		if places.AreaRoot != "" && rule.Path == places.AreaRoot {
			foundAreaRoot = true
			continue
		}
		builder.rules = append(builder.rules, rule)
	}
	if !found {
		return nil, fmt.Errorf("area: the area's ruleset grants nothing on the hub root %s, so the session cannot narrow below it; %s",
			places.HubRoot, restartWayForward)
	}
	if places.AreaRoot != "" && !foundAreaRoot {
		return nil, fmt.Errorf("area: the area's ruleset grants nothing on the area root %s, so the session would keep write on its tmux socket; %s",
			places.AreaRoot, restartWayForward)
	}
	writable := HandledAccess &^ AccessResolveUnix
	var folders []string
	for _, folder := range slices.Concat([]string{places.Worktree, places.Records, places.Bolt}, places.GitCommonDirs) {
		if !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		builder.add(folder, writable, SourceDerived, true)
	}
	builder.add(places.TempDir, writable, SourceDerived, true)
	builder.add(places.FarmDir, AccessResolveUnix, SourceDerived, true)
	if places.LymDir != "" && within(places.LymDir, places.HubRoot) {
		builder.add(places.LymDir, accessReadExec, SourceDerived, true)
	}
	return builder.rules, nil
}

// SessionLaunchLine answers the pane line, in sh's dialect, that runs line through the session verb.
// The verb belongs to the lym binary at lymBinary.
// line is a session's provider line, and the verb narrows the session before the provider starts.
// An empty line, and one that only exits the shell, is answered as it is, since it starts no provider.
func SessionLaunchLine(sh shell.Shell, lymBinary, line string) string {
	if line == "" || line == sh.Exit() {
		return line
	}
	return sh.Invoke(lymBinary) + " " + areaCommand + " " + SessionVerb + " --" + SessionCommandFlag + " " + sh.Quote(line)
}
