// raddlecontext.go builds the board context that a raddle check reads.
// The context holds the run's Sketch, the board's entries, the raddle store's slugs,
// and the board's type and module labels.
// It also holds the run profiles, the live PATTERN.md entries and the packages other work changes.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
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
// TypeLabels holds the board config's type labels, and LabelVocabulary its module labels.
// Profiles names the profiles that hold a block for each recipe a part may name.
// LivePattern answers from the worktree's PATTERN.md, and a worktree with none holds no live entry.
// ValidateSlug applies the board's length and root rules and the pair slug rule with the hub's junction names.
// The pair rule is the one that `lym board` writes and pair creation refuse a slug by.
// Claims holds the packages that runs in flight and other splits' open entries change.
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
			Slug:    task.Slug,
			Kind:    task.Kind,
			Labels:  task.Labels,
			Open:    !boardengine.IsDoneStatus(task.Status),
			Revised: revisedStamp(task.Revised),
		})
	}
	if !found {
		return raddleparser.BoardContext{}, fmt.Errorf("the board holds no entry for the run's Sketch %q; way forward: restore the entry with \"lym board upsert\", then run the check again", sketch)
	}
	board.Claims = raddlePackageClaims(location, tasks, store, sketch)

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

// raddlePackageClaims returns the work outside the raddle run's Sketch that changes packages, in board order.
// An open entry another raddle run filed claims the packages its part lists in that run's approved proposal.
// A run in flight claims the directory of each path it changed since its merge base, read as `lym loom peers` reads it.
// A stored proposal that does not parse claims nothing, and neither does a run whose changes cannot be read.
func raddlePackageClaims(location *lymcwd.Location, tasks []boardengine.Task, store boardengine.RaddleStore, sketch string) []raddleparser.PackageClaim {
	boardDir := fabriclayout.BoardDir(location.HubPath)
	proposals := map[string]raddleparser.Proposal{}
	var claims []raddleparser.PackageClaim
	for _, task := range tasks {
		if task.Slug == sketch || boardengine.IsDoneStatus(task.Status) {
			continue
		}
		var packages []string
		if held, isHeld := store.Holds(task.Slug); isHeld && held.Sketch != sketch && held.Sketch != task.Slug {
			for _, part := range storedProposal(boardDir, held.Sketch, proposals).Parts {
				if part.Slug != task.Slug {
					continue
				}
				for _, pkg := range part.Packages {
					packages = append(packages, pkg.Path)
				}
			}
		}
		if boardengine.RunHolds(task) {
			for _, changed := range readPeerLine(location, task.Slug).ChangedPaths {
				packages = append(packages, path.Dir(changed))
			}
		}
		if len(packages) > 0 {
			claims = append(claims, raddleparser.PackageClaim{Slug: task.Slug, Packages: slices.Compact(slices.Sorted(slices.Values(packages)))})
		}
	}
	return claims
}

// storedProposal returns the approved proposal the raddle store holds for the Sketch sketch, reading it once into cache.
// A proposal that cannot be read or parsed is logged and returned empty.
func storedProposal(boardDir, sketch string, cache map[string]raddleparser.Proposal) raddleparser.Proposal {
	if proposal, read := cache[sketch]; read {
		return proposal
	}
	var proposal raddleparser.Proposal
	data, err := os.ReadFile(filepath.Join(boardDir, filepath.FromSlash(boardengine.RaddleProposalRel(sketch))))
	if err == nil {
		proposal, err = raddleparser.Parse(data)
	}
	if err != nil {
		logger.Warn("loom: a stored raddle proposal claims no package", "sketch", sketch, "error", err)
	}
	cache[sketch] = proposal
	return proposal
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
