// agenttent.go says what each kind of agent may write, and builds the start of one in a tent from it.

package hubgeom

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// agentFolder names a folder of a worktree's records that a kind of agent writes in beside its output files.
type agentFolder int

const (
	frictionFolder agentFolder = iota
	// markersFolder stands for the marker folder of each run in the worktree.
	markersFolder
	landingFolder
	weaverReportsFolder
	discussionFolder
	projectFolder
	planFolder
	partsFolder
)

// agentAccess is what a kind of agent may write in its tent, beside its output files, its scratch files and lym's logs.
type agentAccess struct {
	// writesCode is whether it may write the whole code worktree, and so commit there.
	writesCode bool
	folders    []agentFolder
	// outsideRuns is whether it works in no run, as the orch does.
	outsideRuns bool
}

// agentAccesses holds the kinds of agent, each with what it may write.
// A kind that is not here starts in no tent.
var agentAccesses = map[agentconfig.Role]agentAccess{
	agentconfig.RoleDarn:             {writesCode: true, folders: []agentFolder{landingFolder, frictionFolder, markersFolder}},
	agentconfig.RoleWeaver:           {writesCode: true, folders: []agentFolder{weaverReportsFolder, frictionFolder, markersFolder}},
	agentconfig.RoleGateFixer:        {writesCode: true, folders: []agentFolder{frictionFolder}},
	tentconfig.KindBurlerFixer:       {writesCode: true, folders: []agentFolder{landingFolder, frictionFolder}},
	agentconfig.RoleMergeFixer:       {writesCode: true},
	agentconfig.RoleConflictResolver: {writesCode: true},
	agentconfig.RoleSampler:          {writesCode: true},
	agentconfig.RoleArbiter:          {writesCode: true},
	agentconfig.RolePRReviewer:       {writesCode: true, folders: []agentFolder{landingFolder}},

	agentconfig.RoleDiscussion:        {folders: []agentFolder{discussionFolder, projectFolder, frictionFolder}},
	agentconfig.RoleDiscussionAdvisor: {},
	agentconfig.RolePlan:              {folders: []agentFolder{planFolder, partsFolder, frictionFolder}},
	agentconfig.RoleBurler:            {},
	agentconfig.RoleBouncerSeed:       {},
	agentconfig.RoleBouncerJudge:      {},
	agentconfig.RoleFixReview:         {},
	agentconfig.RoleAheadCheck:        {},
	agentconfig.RoleDriftExpect:       {},
	agentconfig.RoleDriftJudge:        {},
	agentconfig.RoleDescriber:         {},
	agentconfig.RoleRaddle:            {},
	agentconfig.RoleAnswerer:          {},
	agentconfig.RoleTackler:           {},
	agentconfig.RolePiecer:            {},

	agentconfig.RoleOrch:      {outsideRuns: true, folders: []agentFolder{landingFolder}},
	agentconfig.RoleAgent:     {outsideRuns: true, writesCode: true},
	agentconfig.RoleTriage:    {outsideRuns: true},
	agentconfig.RoleIntake:    {outsideRuns: true},
	agentconfig.RoleBoardTidy: {outsideRuns: true},
	agentconfig.RoleFriction:  {outsideRuns: true},
}

// paths returns the folders of l's worktree that f names.
func (f agentFolder) paths(l *lymcwd.Location) ([]string, error) {
	lymDir := filepath.Join(l.AnchorPath(), lymdirs.LymDirName)
	switch f {
	case frictionFolder:
		return []string{loomengine.LoomFrictionDir(l)}, nil
	case markersFolder:
		runs, err := shedrun.RunIDs(l)
		if err != nil {
			return nil, err
		}
		folders := make([]string, len(runs))
		for i, run := range runs {
			folders[i] = agentdirs.Markers(shedrun.RunDir(l, run))
		}
		return folders, nil
	case landingFolder:
		return []string{loomengine.LandingDir(l)}, nil
	case weaverReportsFolder:
		return []string{agentdirs.WeaverReports(weaverengine.Dir(l.AnchorPath()))}, nil
	case discussionFolder:
		return []string{loomengine.DiscussionDir(l)}, nil
	case projectFolder:
		return []string{loomengine.ProjectDir(l, l.WorktreeName)}, nil
	case planFolder:
		return []string{agentdirs.Plan(lymDir)}, nil
	case partsFolder:
		return []string{agentdirs.Parts(lymDir)}, nil
	}
	panic(fmt.Sprintf("hubgeom: no agent folder %d", f))
}

// AgentTents settles l's worktree for the agents that start in it, and implements shuttleengine.Tents.
type AgentTents struct {
	location *lymcwd.Location
}

var _ shuttleengine.Tents = AgentTents{}

// NewAgentTents returns the AgentTents of l's worktree.
func NewAgentTents(l *lymcwd.Location) AgentTents { return AgentTents{location: l} }

// Known reports whether an agent of kind can start in a tent.
func (t AgentTents) Known(kind agentconfig.Role) bool {
	_, known := agentAccesses[kind]
	return known
}

// OfRun reports whether an agent of kind works in a run.
func (t AgentTents) OfRun(kind agentconfig.Role) bool {
	access, known := agentAccesses[kind]
	return known && !access.outsideRuns
}

// PairCheck returns a check of l's worktree.
// While the hub's tent switch names a kind of agent, the check refuses links that are not the worktree's own.
// While the switch names none, it passes every worktree.
func PairCheck(l *lymcwd.Location) func() error {
	return func() error {
		switches, err := tentconfig.LoadConfig(fabricengine.ConfigDirs(l))
		if err != nil {
			return err
		}
		if len(switches.Agents) == 0 {
			return nil
		}
		return fabricengine.CheckOwnLinks(l)
	}
}

// CheckPair refuses a worktree whose links are not its own.
func (t AgentTents) CheckPair() error { return fabricengine.CheckOwnLinks(t.location) }

// SettlePair refuses a worktree whose links are not its own, and renders its instruction files anew.
// A dev build is refused in a hub that is not its sandbox.
func (t AgentTents) SettlePair() error {
	if err := t.CheckPair(); err != nil {
		return err
	}
	if refusal := sandboxhub.RefuseDevBuild(t.location.HubPath); refusal != nil {
		return fmt.Errorf("render the instruction files: %w", refusal)
	}
	event, err := fabricengine.EventFor(t.location, nil)
	if err != nil {
		return fmt.Errorf("seed the exclude lines of the instruction files: %w", err)
	}
	report, err := heddleengine.Renderer{}.Render(heddleengine.RenderRequest{
		Anchor: event.Anchor, ScratchDir: event.ScratchDir, BoltDir: event.BoltDir, Excluded: event.Excluded,
	})
	if err != nil {
		return fmt.Errorf("render the instruction files: %w", err)
	}
	if len(report.Unwritten) > 0 {
		return fmt.Errorf("the instruction files %s could not be written anew, so no agent starts by what an earlier one may have put there: %s; "+
			"way forward: mend what the text names, and run `lym heddle render`",
			strings.Join(report.Unwritten, ", "), strings.Join(report.Warnings, "; "))
	}
	return nil
}

// Check makes the folders agent writes in and sees to it that the hub's camp is up and its policy passes tenter's check.
func (t AgentTents) Check(agent shuttleengine.TentAgent) error {
	if _, err := agentTentFolders(t.location, agent); err != nil {
		return err
	}
	return tentengine.EnsureCamp(context.Background(), TentGeometry(t.location.HubPath))
}

// AgentTent returns the command line that runs program as agent in a tent of l's hub, from a directory of l's worktree.
// The tent can write what the agent's kind may, and carries the name that this process has from the agent's pane.
// It gets the hub's environment variables, and of this process's own only those that lym and the engine need.
// Those the engine needs come from this process alone.
// The name is an orch's exactly when agent is one, since what lym runs outside for a tent follows its name.
// The values pass in a file in envDir, a folder that this agent alone writes, which the start in the tent removes.
// The files that earlier refused starts left in envDir are removed.
func AgentTent(ctx context.Context, l *lymcwd.Location, agent shuttleengine.TentAgent, envDir string, program []string) ([]string, error) {
	folders, err := agentTentFolders(l, agent)
	if err != nil {
		return nil, err
	}
	name, err := agentname.Parse(os.Getenv(agentname.StrandNameEnv))
	if err != nil {
		return nil, fmt.Errorf("the agent of a tent needs its name in %s: %w; way forward: start the agent through lym, which sets it", agentname.StrandNameEnv, err)
	}
	if agentname.MatchesRole(name.Role, agentname.RoleOrch) != (agent.Kind == agentconfig.RoleOrch) {
		return nil, fmt.Errorf("an agent of the kind %q cannot start in a tent under the name %s, since an orch alone has an orch's name; "+
			"way forward: start the agent under another name, or the orch with `lym beam start`", agent.Kind, name)
	}
	hubEnv, err := envconfig.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		return nil, err
	}
	// A tent hands its program an empty environment.
	engineNames := shuttleengines.TentEnv(agent.Engine)
	env := []string{agentname.TentEnv + "=1"}
	for _, entry := range hubEnv.Entries() {
		if key, _, _ := strings.Cut(entry, "="); !slices.Contains(engineNames, key) {
			env = append(env, entry)
		}
	}
	needed := append([]string{
		agentname.StrandNameEnv, agentname.ParentEnv, agentname.LymBinEnv, logger.TraceIDEnv, "TERM", "COLORTERM", "LANG",
	}, engineNames...)
	for _, key := range needed {
		if value, set := os.LookupEnv(key); set {
			env = append(env, key+"="+value)
		}
	}
	return tentrun.StartByFile(envDir, env, program, func(inner []string) ([]string, error) {
		return tentengine.Command(ctx, TentGeometry(l.HubPath), tentengine.Start{
			Program: inner, Writable: folders, Label: name.String(),
		})
	})
}

// agentTentFolders makes the folders that agent may write in l's worktree and returns their real paths.
func agentTentFolders(l *lymcwd.Location, agent shuttleengine.TentAgent) ([]string, error) {
	access, works := agentAccesses[agent.Kind]
	if !works {
		return nil, fmt.Errorf("an agent of the kind %q starts in no tent; way forward: the operator takes it off %s with `lym config tent`", agent.Kind, tentconfig.AgentsKey)
	}
	if err := fabricengine.CheckOwnLinks(l); err != nil {
		return nil, err
	}
	scratch := filepath.Join(l.AnchorPath(), lymdirs.DotLymDirName)
	wanted := append([]string{fabricengine.ScratchLinkTargetHere(l), filepath.Join(scratch, lymdirs.LogsDirName)}, agent.Writable...)
	for _, folder := range access.folders {
		paths, err := folder.paths(l)
		if err != nil {
			return nil, err
		}
		wanted = append(wanted, paths...)
	}

	var folders []string
	if access.writesCode {
		folders = append(folders, l.WorktreePath())
	}
	for _, path := range wanted {
		root, rel, err := agentFolderPlace(l, path)
		if err != nil {
			return nil, err
		}
		if root == l.WorktreePath() {
			if !access.writesCode {
				return nil, fmt.Errorf("an agent of the kind %q writes no code, and %s lies in the code worktree; "+
					"way forward: give its output file a path under %s", agent.Kind, path, lymdirs.LymDirName)
			}
			continue
		}
		folder, err := makeRealFolder(root, rel)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	return folders, nil
}

// agentFolderPlace returns the root that the folder at path lies under, and its path from there.
// The root is the records worktree, the hub's scratch directory or, for a folder of neither, the code worktree.
// A path through a link of the code worktree is given in the records worktree the link leads to.
// It refuses a folder that holds lym's own files: a lym directory, and loom's directory in either.
func agentFolderPlace(l *lymcwd.Location, path string) (root, rel string, err error) {
	records, hubScratch := fabricengine.RecordsWorktree(l), fabriclayout.HubScratchDir(l.HubPath)
	lymDirs := []string{lymdirs.LymDirName, lymdirs.DotLymDirName}
	inRecords := func(path string) string {
		if inAnchor, err := filepath.Rel(l.AnchorPath(), path); err == nil && filepath.IsLocal(inAnchor) {
			first, _, _ := strings.Cut(filepath.ToSlash(inAnchor), "/")
			if slices.Contains(lymDirs, first) {
				return filepath.Join(records, l.AnchorRel, inAnchor)
			}
		}
		return path
	}
	path = inRecords(path)
	loomDirs := []string{inRecords(loomengine.LoomScratchDir(l)), inRecords(loomengine.LoomDurableDir(l))}
	for _, root := range []string{hubScratch, records, l.WorktreePath()} {
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		// Such a folder holds all of lym's own files.
		if root != l.WorktreePath() && (rel == "." || slices.Contains(lymDirs, filepath.Base(path)) || slices.Contains(loomDirs, path)) {
			break
		}
		return root, rel, nil
	}
	return "", "", fmt.Errorf("%s is no folder an agent of %s may write in a tent; way forward: give the agent's output file a folder of its own under %s",
		path, l.WorktreePath(), filepath.Join(l.AnchorPath(), lymdirs.LymDirName))
}

// makeRealFolder makes the folder rel under root and returns its real path.
// It refuses one that a link leads elsewhere, since the tent would open what the link points at.
func makeRealFolder(root, rel string) (string, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	opened, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer opened.Close()
	if err := opened.MkdirAll(rel, 0o755); err != nil {
		return "", fmt.Errorf("make the folder %s for an agent in a tent: %w; way forward: remove what stands in its place", filepath.Join(root, rel), err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	folder, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return "", err
	}
	if folder != filepath.Join(realRoot, rel) {
		return "", fmt.Errorf("%s leads through a link to %s, which an agent in a tent may not write; way forward: remove the link", filepath.Join(root, rel), folder)
	}
	return folder, nil
}
