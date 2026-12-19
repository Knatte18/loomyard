// raddlecontext.go builds the board context that a raddle check reads.
// The context holds the run's Sketch, the board's entries with the paths their work changes, the raddle store's slugs,
// and the board's type and module labels.
// It also holds the run profiles and the live PATTERN.md entries.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/runprofile"
)

// raddleBoardContext builds the raddleparser.BoardContext of the raddle run at location.
// The Sketch is the run's own entry, whose slug is the worktree's.
// Its module labels are the entry's labels that are not type labels.
// Entries holds every entry of the hub's board and Store the slugs the raddle store holds.
// An open task other than the run's own carries the paths its work changes:
// the files its run in flight changed since it forked, and the packages its part lists in a stored proposal.
// A run whose changes cannot be read, such as one on another machine, adds no paths and is logged.
// TypeLabels holds the board config's type labels, and LabelVocabulary its module labels.
// Profiles names the profiles that hold a block for each recipe a part may name.
// SketchProfile is the light profile every part takes.
// BoundaryProfile is the solid one an arras part crossing a trust or process boundary takes instead.
// LivePattern answers from the committed and local PATTERN overviews at the anchor, or at the root if it holds none.
// A worktree with neither holds no live entry.
// ValidateSlug applies the board's length and root rules and the pair slug rule with the hub's junction names.
// The pair rule is the one that `lym board` writes and pair creation refuse a slug by.
// ForeignDependency checks a `<hub shortname>:<slug>` wait against the board of a hub `lym creel hubs` lists.
// For a filing it checks only the form and the hub, since a done entry may have been pruned from that board by then.
// The filing flag goes to the context unchanged.
// A board with no entry for the run is an error naming the way forward.
func raddleBoardContext(location *lymcwd.Location, filing bool) (raddleparser.BoardContext, error) {
	boardDir := fabriclayout.BoardDir(location.HubPath)
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return raddleparser.BoardContext{}, fmt.Errorf("read the board: %w", err)
	}
	store, err := boardengine.ReadRaddleStore(boardDir)
	if err != nil {
		return raddleparser.BoardContext{}, err
	}
	dirs := fabricengine.ConfigDirs(location)
	boardConfig, err := boardengine.LoadConfig(dirs, "board")
	if err != nil {
		return raddleparser.BoardContext{}, err
	}
	profiles, err := runprofile.Load(dirs)
	if err != nil {
		return raddleparser.BoardContext{}, err
	}
	fabricConfig, err := fabricengine.LoadConfig(dirs)
	if err != nil {
		return raddleparser.BoardContext{}, err
	}
	overview, err := pattern.ReadRules(location.AnchorPath(), location.WorktreePath())
	if err != nil {
		return raddleparser.BoardContext{}, fmt.Errorf("read the PATTERN rules: %w", err)
	}

	vocabulary := boardConfig.Vocabulary()
	sketch := seedSlug(location.WorktreeName)
	board := raddleparser.BoardContext{
		Sketch:          sketch,
		Entry:           sketch,
		Store:           store.Slugs(),
		TypeLabels:      vocabulary.Types,
		LabelVocabulary: vocabulary.Labels,
		Profiles:        map[string][]string{},
		SketchProfile:   runprofile.LightProfile,
		BoundaryProfile: runprofile.SolidProfile,
		Filing:          filing,
		LivePattern: func(id string) bool {
			_, live := pattern.EntryBullet(overview, id)
			return live
		},
		ValidateSlug: func(slug string) error {
			if err := boardengine.ValidateEntrySlug(slug); err != nil {
				return err
			}
			return fabricengine.ValidatePairSlug(slug, fabricConfig.Dirs())
		},
		ForeignDependency: func(dependency string) (bool, error) {
			return hubboard.CheckForeignDependency(dependency, !filing)
		},
	}
	storedPackages := storedPartPackages(boardDir, store, sketch)
	found := false
	for _, task := range tasks {
		if task.Slug == sketch {
			found = true
			for _, label := range task.Labels {
				if !vocabulary.IsType(label) {
					board.ModuleLabels = append(board.ModuleLabels, label)
				}
			}
		}
		entry := raddleparser.BoardEntry{
			Slug:      task.Slug,
			Kind:      task.Kind,
			Labels:    task.Labels,
			Open:      !boardengine.IsDoneStatus(task.Status),
			Revised:   revisedStamp(task.Revised),
			DependsOn: task.DependsOn,
		}
		if entry.Open && task.Kind == boardengine.KindTask && task.Slug != sketch {
			entry.Paths = storedPackages(task.Slug)
			if boardengine.RunHolds(task) {
				line := readPeerLine(location, task.Slug)
				if len(line.Unreadable) > 0 {
					logger.Warn("loomcli: read a run in flight's changed paths", "slug", task.Slug, "unreadable", line.Unreadable)
				}
				entry.Paths = append(entry.Paths, line.ChangedPaths...)
			}
		}
		board.Entries = append(board.Entries, entry)
	}
	if !found {
		return raddleparser.BoardContext{}, fmt.Errorf("the board holds no entry for the run's Sketch %q; way forward: restore the entry with \"lym board upsert\", then run the check again", sketch)
	}

	for _, recipe := range []string{raddleparser.RecipeArras, raddleparser.RecipeDarn} {
		for _, name := range profiles.Names() {
			if _, holds := profiles.ByName[name][recipe]; holds {
				board.Profiles[recipe] = append(board.Profiles[recipe], name)
			}
		}
		slices.Sort(board.Profiles[recipe])
	}
	return board, nil
}

// storedPartPackages returns a reader of the package paths a filed slug's part lists in its Sketch's stored proposal.
// The reader answers none for a slug the raddle store holds as no other Sketch's filed part.
// It also answers none for a stored proposal it cannot read or parse, which it logs.
// It reads each Sketch's proposal once.
func storedPartPackages(boardDir string, store boardengine.RaddleStore, sketch string) func(slug string) []string {
	proposals := map[string]*raddleparser.Proposal{}
	return func(slug string) []string {
		entry, held := store.Holds(slug)
		if !held || entry.Sketch == slug || entry.Sketch == sketch {
			return nil
		}
		proposal, read := proposals[entry.Sketch]
		if !read {
			proposal = readStoredProposal(boardDir, entry.Sketch)
			proposals[entry.Sketch] = proposal
		}
		if proposal == nil {
			return nil
		}
		for _, part := range proposal.Parts {
			if part.Slug != slug {
				continue
			}
			paths := make([]string, len(part.Packages))
			for i, pkg := range part.Packages {
				paths[i] = pkg.Path
			}
			return paths
		}
		return nil
	}
}

// readStoredProposal returns the approved proposal the raddle store keeps for the Sketch.
// It returns nil when the proposal cannot be read or parsed.
// A proposal an older build wrote can hold keys the parser no longer knows, so a failure is logged and not returned.
func readStoredProposal(boardDir, sketch string) *raddleparser.Proposal {
	path := filepath.Join(boardDir, filepath.FromSlash(boardengine.RaddleProposalRel(sketch)))
	data, err := os.ReadFile(path)
	if err != nil {
		logger.Warn("loomcli: read a stored raddle proposal", "path", path, "error", err)
		return nil
	}
	proposal, err := raddleparser.Parse(data)
	if err != nil {
		logger.Warn("loomcli: parse a stored raddle proposal", "path", path, "error", err)
		return nil
	}
	return &proposal
}

// revisedStamp renders a board entry's revised time as RFC 3339, empty for an entry that records none.
func revisedStamp(revised time.Time) string {
	if revised.IsZero() {
		return ""
	}
	return revised.UTC().Format(time.RFC3339)
}

// raddleCheckFor assembles the loomshed.RaddleCheck of the raddle run at location.
// It names the proposal and the Sketch's decision record under the worktree,
// and the board context is built on demand.
func raddleCheckFor(location *lymcwd.Location) loomshed.RaddleCheck {
	return loomshed.RaddleCheck{
		ProposalPath: loomengine.RaddleProposal(location),
		RecordPath:   loomengine.DiscussionDecisionRecord(location),
		Board: func(filing bool) (raddleparser.BoardContext, error) {
			return raddleBoardContext(location, filing)
		},
	}
}
