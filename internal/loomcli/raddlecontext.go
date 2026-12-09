// raddlecontext.go builds the board context that a raddle check reads.
// The context holds the run's Sketch, the board's entries, the raddle store's slugs,
// and the board's type and module labels.
// It also holds the run profiles and the live PATTERN.md entries.
// Each entry carries the packages another raddle run filed it with.
// Outside filing the context also names the runs in flight with the paths they changed;
// a filing context leaves them unset and reads no git, since the check that uses them does not run then.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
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
// TypeLabels holds the board config's type labels, and LabelVocabulary its module labels.
// Profiles names the profiles that hold a block for each recipe a part may name.
// LivePattern answers from the worktree's PATTERN.md, and a worktree with none holds no live entry.
// ValidateSlug applies the board's length and root rules and the pair slug rule with the hub's junction names.
// The pair rule is the one that `lym board` writes and pair creation refuse a slug by.
// Each entry's Packages come from the approved proposal of the raddle run that filed it, if another Sketch's run did.
// InFlight holds the runs in flight other than the run's own, each with the paths it changed.
// It is set only when filing is false.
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
	overview, err := os.ReadFile(pattern.File(location.WorktreePath()))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return raddleparser.BoardContext{}, fmt.Errorf("read PATTERN.md: %w", err)
	}

	vocabulary := boardConfig.Vocabulary()
	sketch := seedSlug(location.WorktreeName)
	packages, err := filedPartPackages(boardDir, store, sketch, tasks)
	if err != nil {
		return raddleparser.BoardContext{}, err
	}
	board := raddleparser.BoardContext{
		Sketch:          sketch,
		Entry:           sketch,
		Store:           store.Slugs(),
		TypeLabels:      vocabulary.Types,
		LabelVocabulary: vocabulary.Labels,
		Profiles:        map[string][]string{},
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
	}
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
		board.Entries = append(board.Entries, raddleparser.BoardEntry{
			Slug:     task.Slug,
			Kind:     task.Kind,
			Labels:   task.Labels,
			Open:     !boardengine.IsDoneStatus(task.Status),
			Revised:  revisedStamp(task.Revised),
			Packages: packages[task.Slug],
		})
	}
	if !found {
		return raddleparser.BoardContext{}, fmt.Errorf("the board holds no entry for the run's Sketch %q; way forward: restore the entry with \"lym board upsert\", then run the check again", sketch)
	}
	if !filing {
		board.InFlight = inFlightRuns(location, tasks, sketch)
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

// filedPartPackages maps each open task's slug to the package paths of its part in an approved proposal.
// It covers only tasks of kind task that the raddle store holds as filed by a Sketch other than sketch.
// A task no raddle run filed, and a slug the proposal holds no part for, gets no packages.
// A proposal file that is absent or no longer parses gives its parts no packages,
// so a store written under an older format does not stop a new split.
// Any other read error is returned.
func filedPartPackages(boardDir string, store boardengine.RaddleStore, sketch string, tasks []boardengine.Task) (map[string][]string, error) {
	proposals := map[string]raddleparser.Proposal{}
	packages := map[string][]string{}
	for _, task := range tasks {
		if task.Kind != boardengine.KindTask || boardengine.IsDoneStatus(task.Status) {
			continue
		}
		entry, held := store.Holds(task.Slug)
		if !held || entry.Sketch == sketch {
			continue
		}
		proposal, read := proposals[entry.Sketch]
		if !read {
			data, err := os.ReadFile(filepath.Join(boardDir, filepath.FromSlash(boardengine.RaddleProposalRel(entry.Sketch))))
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return nil, fmt.Errorf("read the approved proposal of Sketch %q: %w", entry.Sketch, err)
			default:
				// A proposal that no longer parses leaves its parts without packages.
				proposal, _ = raddleparser.Parse(data)
			}
			proposals[entry.Sketch] = proposal
		}
		for _, part := range proposal.Parts {
			if part.Slug != task.Slug {
				continue
			}
			for _, pkg := range part.Packages {
				packages[task.Slug] = append(packages[task.Slug], pkg.Path)
			}
		}
	}
	return packages, nil
}

// inFlightRuns returns, in board order, one run for each task whose run holds its entry, other than sketch.
// Its paths are the changed paths the peers verb prints.
// A peer whose paths could not be read, or that changed none, is left out.
func inFlightRuns(location *lymcwd.Location, tasks []boardengine.Task, sketch string) []raddleparser.InFlightRun {
	var runs []raddleparser.InFlightRun
	for _, task := range runStatusTasks(tasks) {
		if task.Slug == sketch {
			continue
		}
		if paths := readPeerLine(location, task.Slug).ChangedPaths; len(paths) > 0 {
			runs = append(runs, raddleparser.InFlightRun{Slug: task.Slug, Paths: paths})
		}
	}
	return runs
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
