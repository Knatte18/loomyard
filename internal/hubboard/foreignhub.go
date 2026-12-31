// foreignhub.go resolves the hub that a dependency on another hub's board entry names, and reads its board.

package hubboard

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// setForeignHubSeams gives cfg the judge and the board reader of the hubs that dependencies name,
// so the board's writes take a wait on an entry of another hub that this machine has recorded.
func setForeignHubSeams(cfg *boardengine.Config) {
	cfg.ForeignHub, cfg.ForeignEntries = listedHub, hubEntries
}

// CheckForeignDependency reports whether dependency names an entry of another hub's board.
// Such a dependency is written `<hub shortname>:<slug>`.
// For one it returns an error when the form is malformed or `lym creel hubs` does not list the hub.
// When requireEntry is set, it also returns one when the hub's board does not read or holds no entry of the slug.
// A caller clears requireEntry to accept a wait on an entry that may since have been removed from that board.
func CheckForeignDependency(dependency string, requireEntry bool) (foreign bool, err error) {
	hub, slug, foreign := boardengine.ParseForeignRef(dependency)
	if !foreign {
		return false, nil
	}
	if hub == "" || slug == "" || boardengine.ValidateStoredSlug(slug) != nil {
		return true, fmt.Errorf("a dependency on another hub's entry is written <hub shortname>%s<slug>", boardengine.ForeignRefSeparator)
	}
	hubPath, err := hubPathOf(hub)
	if err != nil {
		return true, fmt.Errorf("hub %s does not resolve against lym creel hubs: %w", hub, err)
	}
	if !requireEntry {
		return true, nil
	}
	entries, err := boardengine.ReadTasks(fabriclayout.BoardDir(hubPath))
	if err != nil {
		return true, fmt.Errorf("the board of hub %s does not read: %w", hub, err)
	}
	if !slices.ContainsFunc(entries, func(entry boardengine.Task) bool { return entry.Slug == slug }) {
		return true, fmt.Errorf("the board of hub %s holds no entry %q", hub, slug)
	}
	return true, nil
}

// listedHub refuses a hub shortname that `lym creel hubs` does not list:
// one no hub of this machine recorded, one several hubs recorded, or one whose hub's Bolt record no longer reads it.
func listedHub(shortname string) error {
	_, err := hubPathOf(shortname)
	return err
}

// hubEntries reads the entries of the board of the listed hub that shortname names.
func hubEntries(shortname string) ([]boardengine.Task, error) {
	hubPath, err := hubPathOf(shortname)
	if err != nil {
		return nil, err
	}
	return boardengine.ReadTasks(fabriclayout.BoardDir(hubPath))
}

// hubPathOf returns the path of the one hub of this machine that recorded shortname.
func hubPathOf(shortname string) (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("the per-user state directory cannot be read: %w", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return "", err
	}
	return records.Lookup(shortname)
}
