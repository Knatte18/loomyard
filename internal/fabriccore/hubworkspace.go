// hubworkspace.go holds the rules of the hub workspace file's layout and of its stale beam files.
// They say which folders each file lists, in what order and under what name.

package fabriccore

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// WorkspacePair is one listed pair of a hub, as read for its workspace files.
type WorkspacePair struct {
	// Slug names the pair.
	Slug string
	// Folder is the pair's folder entry, named after its slug.
	Folder fabriclayout.WorkspaceFolder
	// Beam is true when the pair's origin record marks it a beam.
	Beam bool
	// ParentWorktree is the parent the origin record names, empty when it names none or there is no record.
	ParentWorktree string
	// Unrecorded is true when the pair's origin record could not be read.
	Unrecorded bool
}

// HubWorkspaceFacts is what a hub's workspace files are laid out from.
type HubWorkspaceFacts struct {
	// Prime is the prime's folder, already labelled, and nil when its anchor directory is absent.
	Prime *fabriclayout.WorkspaceFolder
	// Bolt is the board's folder, nil for a hub without a board.
	Bolt *fabriclayout.WorkspaceFolder
	// Names holds the folder names the hub file uses for pairs, keyed by slug.
	Names map[string]string
	// Pairs are the listed pairs, in any order.
	Pairs []WorkspacePair
}

// BeamWorkspaceLayout is one beam's workspace file: the beam's slug and its folders in order.
type BeamWorkspaceLayout struct {
	Slug    string
	Folders []fabriclayout.WorkspaceFolder
}

// HubWorkspaceLayout is what a regeneration writes.
type HubWorkspaceLayout struct {
	// Hub is the hub file's folders in order.
	Hub []fabriclayout.WorkspaceFolder
	// Beams are the beam files, ordered by slug.
	Beams []BeamWorkspaceLayout
	// Unrecorded are the slugs of listed pairs whose origin record cannot be read;
	// a beam file of such a slug is kept when it exists.
	Unrecorded []string
}

// LayOutHubWorkspace returns the folders of the hub workspace file and of each beam file.
// The hub file lists the prime, the board and every pair in slug byte order.
// It names each pair by its entry in Names, or by its slug when it has none.
// A beam's file lists the beam, its parent pair or else the prime, the board and every pair whose parent is the beam.
// That file names each pair by its slug.
// A pair's parent is its recorded parent worktree only when that names another listed pair;
// otherwise the pair is the prime's.
func LayOutHubWorkspace(facts HubWorkspaceFacts) HubWorkspaceLayout {
	var layout HubWorkspaceLayout
	for _, pair := range facts.Pairs {
		if pair.Unrecorded {
			layout.Unrecorded = append(layout.Unrecorded, pair.Slug)
		}
	}
	pairs := slices.Clone(facts.Pairs)
	slices.SortFunc(pairs, func(a, b WorkspacePair) int { return strings.Compare(a.Slug, b.Slug) })

	listed := map[string]fabriclayout.WorkspaceFolder{}
	for _, pair := range pairs {
		listed[pair.Slug] = pair.Folder
	}
	parents := map[string]string{}
	for _, pair := range pairs {
		if _, ok := listed[pair.ParentWorktree]; ok && pair.ParentWorktree != pair.Slug {
			parents[pair.Slug] = pair.ParentWorktree
		}
	}

	if facts.Prime != nil {
		layout.Hub = append(layout.Hub, *facts.Prime)
	}
	if facts.Bolt != nil {
		layout.Hub = append(layout.Hub, *facts.Bolt)
	}
	for _, pair := range pairs {
		folder := pair.Folder
		if name := facts.Names[pair.Slug]; name != "" {
			folder.Name = name
		}
		layout.Hub = append(layout.Hub, folder)
	}
	for _, beam := range pairs {
		if !beam.Beam {
			continue
		}
		file := BeamWorkspaceLayout{Slug: beam.Slug, Folders: []fabriclayout.WorkspaceFolder{beam.Folder}}
		if parent, ok := parents[beam.Slug]; ok {
			file.Folders = append(file.Folders, listed[parent])
		} else if facts.Prime != nil {
			file.Folders = append(file.Folders, *facts.Prime)
		}
		if facts.Bolt != nil {
			file.Folders = append(file.Folders, *facts.Bolt)
		}
		for _, member := range pairs {
			if parents[member.Slug] == beam.Slug {
				file.Folders = append(file.Folders, member.Folder)
			}
		}
		layout.Beams = append(layout.Beams, file)
	}
	return layout
}

// BeamWorkspaceFile is one beam workspace file found in the hub.
type BeamWorkspaceFile struct {
	// Slug names the beam the file was written for.
	Slug string
	// Marked is true when the file carries the mark of a generated beam file.
	Marked bool
}

// StaleBeamWorkspaces returns, in the order given, the slugs of the beam files to remove:
// those that carry the generated mark and whose slug is not in kept.
func StaleBeamWorkspaces(files []BeamWorkspaceFile, kept map[string]bool) []string {
	var stale []string
	for _, file := range files {
		if file.Marked && !kept[file.Slug] {
			stale = append(stale, file.Slug)
		}
	}
	return stale
}
