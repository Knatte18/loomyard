// tierfolders.go reads the folders a hub's tiers run in.
// It tells the changed files that count for no tier of a folder, since they lie in the folder of another tier.
// It also picks the tiers of a call that names none, by the languages and folders the change touches.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// folderPathRules returns which changed files count for no tier of cfg's own language that runs in dir.
// Beside the files that count for none of that language, those are the files of another tier's folder.
// The first file of such a folder is named on stderr.
func folderPathRules(cfg gateslot.Config, root, dir string, stderr io.Writer) impactset.PathRules {
	rules := pathRules(cfg, root)
	foreign, elsewhere := rules.Foreign, inOtherFolder(cfg, root, dir, stderr)
	rules.Foreign = func(rel string) bool { return foreign(rel) || elsewhere(rel) }
	return rules
}

// inOtherFolder returns a function that reports whether a changed file belongs to another tier's folder alone.
// It is false for every file when dir is the whole worktree or lies outside it.
// It is so too when cfg's own row names no source file, since such a tier may test any file.
// A source or build configuration file of cfg's own language belongs only to a folder of a tier of that language.
// A folder that holds dir, or lies in it, is no other folder.
// A file counts for dir all the same when something in dir names it, as FindOutsideReads tells.
// It does so too when a workspace file of the row lies above both, which may join the two folders to one project.
func inOtherFolder(cfg gateslot.Config, root, dir string, stderr io.Writer) func(rel string) bool {
	own, inside := tierFolder(root, dir)
	row := cfg.Language()
	if !inside || own == "." || len(row.Files.SourceExtensions) == 0 {
		return func(string) bool { return false }
	}
	var ofLanguage, ofAny []string
	for _, number := range cfg.TierNumbers() {
		tier := cfg.Tiers[tierName(number)]
		folder, inside := tierFolder(root, tier.Dir)
		if !inside || impactset.UnderFolder(folder, own) || impactset.UnderFolder(own, folder) {
			continue
		}
		ofAny = append(ofAny, folder)
		if cfg.OfViewedLanguage(tier) {
			ofLanguage = append(ofLanguage, folder)
		}
	}
	names := sync.OnceValue(func() func(rel string) bool { return namedFrom(cfg, root, own) })
	var named sync.Once
	return func(rel string) bool {
		folders := ofAny
		if row.IsCodeFile(rel) || row.IsBuildConfig(rel) {
			folders = ofLanguage
		}
		if !slices.ContainsFunc(folders, func(folder string) bool { return impactset.UnderFolder(folder, rel) }) {
			return false
		}
		if joinedAbove(root, own, rel, row.Files.WorkspaceFiles) || names()(rel) {
			return false
		}
		named.Do(func() {
			printLine(stderr, fmt.Sprintf("gate test: %s lies in the folder of another tier and nothing in %s names it, so it counts for no %s tier there; "+
				"way forward when a test there does read it: name it in %s", rel, own, row.Name, tierKeyName("<tier>", tierInputPathsLeaf)))
		})
		return true
	}
}

// tierFolder returns a tier's run directory as a clean slash path relative to root, and whether it lies in root.
func tierFolder(root, dir string) (string, bool) {
	rel, err := filepath.Rel(root, resolveRunDir(root, dir))
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	return rel, rel != ".." && !strings.HasPrefix(rel, "../")
}

// namedFrom returns a function that reports whether the folder own names a file outside itself.
// The commands of the tiers of cfg's own language that run in own, and of their builds, count as the folder's.
// It is true for every file when the folder cannot be read, which is logged at Warn.
func namedFrom(cfg gateslot.Config, root, own string) func(rel string) bool {
	var runs []impactset.RunText
	add := func(dir, command string, env map[string]string) {
		folder, inside := tierFolder(root, dir)
		if !inside {
			return
		}
		runs = append(runs, impactset.RunText{Dir: folder, Text: command})
		for _, value := range env {
			runs = append(runs, impactset.RunText{Dir: folder, Text: value})
		}
	}
	for _, number := range cfg.TierNumbers() {
		tier := cfg.Tiers[tierName(number)]
		if folder, inside := tierFolder(root, tier.Dir); !inside || folder != own || !cfg.OfViewedLanguage(tier) {
			continue
		}
		add(tier.Dir, tier.Command+"\n"+tier.AllTargets, tier.Env)
		build := cfg.BuildOf(tier)
		add(build.Dir, build.Command, build.Env)
	}
	reads, err := impactset.FindOutsideReads(root, own, runs, cfg.Inert)
	if err != nil {
		logger.Warn("gate test: could not read what a tier's folder names outside itself; every changed file counts for its tiers", "dir", own, "cause", err)
		return func(string) bool { return true }
	}
	// Code of the language is used through a path or an import, so its bare file name says nothing.
	return func(rel string) bool {
		return reads.Names(rel) || !cfg.Language().IsCodeFile(rel) && reads.NamesBase(rel)
	}
}

// joinedAbove reports whether a directory that holds both the folder own and the file rel holds a file named by names.
func joinedAbove(root, own, rel string, names []string) bool {
	for dir := path.Dir(own); ; dir = path.Dir(dir) {
		if impactset.UnderFolder(dir, rel) && slices.ContainsFunc(names, func(name string) bool {
			_, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), name))
			return err == nil
		}) {
			return true
		}
		if dir == "." {
			return false
		}
	}
}

// goBaseGroup is the tiers of one base group for which the group's diff either holds a file that counts or holds none.
type goBaseGroup struct {
	gatecore.BaseGroup
	nothingCounts bool
}

// splitByCount splits each of groups by whether its diff holds a file that counts for the folder a tier runs in.
// A file counts for no folder when it is inert, or source of another language that no Go module holds.
// The tiers whose diff counts come first.
func splitByCount(ctx context.Context, cfg gateslot.Config, root string, groups []gatecore.BaseGroup, stderr io.Writer) []goBaseGroup {
	var split []goBaseGroup
	for _, group := range groups {
		counted, uncounted := group, group
		counted.Tiers, uncounted.Tiers = nil, nil
		for _, folder := range groupByDir(cfg, group.Tiers) {
			outside, elsewhere := outsideGoModules(cfg, root), inOtherFolder(cfg, root, folder.dir, stderr)
			if allSkippedSince(ctx, root, group.Base, func(rel string) bool { return outside(rel) || elsewhere(rel) }) {
				uncounted.Tiers = append(uncounted.Tiers, folder.tiers...)
			} else {
				counted.Tiers = append(counted.Tiers, folder.tiers...)
			}
		}
		if len(counted.Tiers) > 0 || len(uncounted.Tiers) == 0 {
			split = append(split, goBaseGroup{BaseGroup: counted})
		}
		if len(uncounted.Tiers) > 0 {
			split = append(split, goBaseGroup{BaseGroup: uncounted, nothingCounts: true})
		}
	}
	return split
}

// withTouchedTiers returns request with the tiers a call that names none runs.
// They are tier0 and the lowest tier of each further language and folder the task's change touches.
// The change is the diff from the merge base with the parent branch, untracked files included.
// A line on stderr names the tiers added.
// A call that names a tier, a gate key, a scope or words for a tier's command is returned as it is.
// So is one whose change cannot be read, which a line on stderr says.
func withTouchedTiers(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, request testRequest) testRequest {
	named := request.gate != "" || len(request.tiers) > 0 || request.uptoGiven
	scoped := len(request.targets) > 0 || request.all || request.base != "" || len(request.cards) > 0 || len(request.args) > 0
	if named || scoped || len(lowestTiers(cfg, request.root)) == 0 {
		return request
	}
	base, ok, err := parentMergeBase(location)
	if err == nil && !ok {
		return request
	}
	var paths []string
	if err == nil {
		paths, err = impactset.ChangedPaths(ctx, request.root, base)
	}
	if err != nil {
		printLine(request.stderr, fmt.Sprintf("gate test: cannot read the change, so the call runs tier0 alone and no tier of another language it may touch: %v; way forward: name the tiers with --tier", err))
		return request
	}
	if touched := touchedTiers(cfg, request.root, paths); len(touched) > 0 {
		printLine(request.stderr, fmt.Sprintf("gate test: the change touches files of %s, so the call runs the tier beside tier0", tierNames(touched)))
		request.tiers = append([]int{0}, touched...)
	}
	return request
}

// lowestTier is the lowest tier of one language that runs in one folder.
type lowestTier struct {
	number   int
	language string
	dir      string
}

// lowestTiers returns the lowest tier of each language and folder of the hub other than tier0's own.
// It passes over manual tiers, tier3, and tiers that drive a tmux server.
// It passes over a language whose row names no source file too, since no change tells that it is touched.
func lowestTiers(cfg gateslot.Config, root string) []lowestTier {
	type place struct{ language, folder string }
	placeOf := func(tier gateslot.Tier) place {
		folder, _ := tierFolder(root, tier.Dir)
		return place{language: cfg.TestedLanguage(tier), folder: folder}
	}
	seen := map[place]bool{}
	if tier0, err := cfg.Tier(0); err == nil {
		seen[placeOf(tier0)] = true
	}
	var lowest []lowestTier
	for _, number := range cfg.TierNumbers() {
		tier := cfg.Tiers[tierName(number)]
		at := placeOf(tier)
		row, _ := cfg.Languages.Lookup(at.language)
		if seen[at] || tier.Manual || tier.Tmux || number == gateslot.BilledTier || len(row.Files.SourceExtensions) == 0 {
			continue
		}
		seen[at] = true
		lowest = append(lowest, lowestTier{number: number, language: at.language, dir: tier.Dir})
	}
	return lowest
}

// touchedTiers returns the lowest tiers whose language and folder a change of the worktree-relative paths touches.
// A path touches them when it counts for the folder, and is code of the language or lies in a tier's folder.
// The whole worktree is such a folder only for the tiers that run there.
// A tier is touched too by a path its declared further inputs match.
func touchedTiers(cfg gateslot.Config, root string, paths []string) []int {
	var folders []string
	for _, number := range cfg.TierNumbers() {
		if folder, inside := tierFolder(root, cfg.Tiers[tierName(number)].Dir); inside && folder != "." {
			folders = append(folders, folder)
		}
	}
	var touched []int
	inert := inertIn(cfg, root)
	for _, lowest := range lowestTiers(cfg, root) {
		view := cfg.ViewOf(lowest.language)
		row, rules := view.Language(), folderPathRules(view, root, lowest.dir, nil)
		own, _ := tierFolder(root, lowest.dir)
		_, input := cfg.InputChange(cfg.Tiers[tierName(lowest.number)], paths, inert)
		if input || slices.ContainsFunc(paths, func(rel string) bool {
			held := own == "." || slices.ContainsFunc(folders, func(folder string) bool { return impactset.UnderFolder(folder, rel) })
			return (held || row.IsCodeFile(rel) || row.IsBuildConfig(rel)) && !rules.Skips(rel)
		}) {
			touched = append(touched, lowest.number)
		}
	}
	return touched
}
