// gather.go puts a hub's open windows into free tiles of one named desktop, which becomes their home.

package kwinplace

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// RetileTo puts the open windows of the hub into free tiles of the desktop named desktop, which becomes their home.
// It moves no other window, and no tiling changes.
// A window already in a tile of that desktop stays in it.
// The others take the free tiles in the order of their homes and their order keys.
// A window that no tile is left for stays where it is.
// A window that is minimized or whose placement is still running keeps its home and its place.
// So does one whose worktree's mode is off or cannot be read.
// Every new home is recorded before the first window moves.
// The report comes back with an error, holding what was done before it.
func (f Flow) RetileTo(ctx context.Context, req RetileRequest, desktop string) (RetileReport, error) {
	run, err := f.beginTiling(ctx, req.BoltDir)
	if err != nil {
		return RetileReport{}, err
	}
	defer run.release()
	to, err := run.snap.desktopNamed(desktop)
	if err != nil {
		return RetileReport{}, err
	}

	gathered := homedOn(run.snap, ReadPlaces(run.path), to)
	inPlace, going, unplaced := planRetile(run.snap, gathered, run.tilingOutput, req.Mode)
	var homed []string
	for _, window := range inPlace {
		homed = append(homed, window.Worktree)
	}
	for _, member := range going {
		homed = append(homed, member.worktree)
	}
	for _, window := range unplaced {
		if window.Reason == reasonFull {
			homed = append(homed, window.Worktree)
		}
	}
	if err := recordGathered(run.path, run.snap, gathered, homed); err != nil {
		return RetileReport{}, err
	}

	report := newRetileReport(inPlace, unplaced)
	retiled, left, err := run.takeHome(ctx, going)
	report.Retiled = retiled
	report.NotPlaced = append(report.NotPlaced, left...)
	return report, err
}

// desktopNamed returns the snapshot's first desktop called name.
// For a name no desktop has, the error lists the names there are.
func (s Snapshot) desktopNamed(name string) (Desktop, error) {
	var names []string
	for _, desktop := range s.orderedDesktops() {
		if desktop.Name == name {
			return desktop, nil
		}
		names = append(names, strconv.Quote(desktop.Name))
	}
	return Desktop{}, fmt.Errorf("kwinplace: KWin has no desktop named %q; way forward: name one of %s", name, strings.Join(names, ", "))
}

// homedOn returns places with the desktop to as the home of every window snap shows open.
// The windows newly homed there are ordered after those already homed there.
// Among them, the position of the former home decides, then the order key.
func homedOn(snap Snapshot, places Places, to Desktop) Places {
	gathered := maps.Clone(places)
	var rehoming []string
	position := map[string]int{}
	desktops := snap.orderedDesktops()
	for worktree, entry := range places {
		home := snap.homeOf(entry)
		if home != "" {
			setHome(&entry, home, desktops)
			gathered[worktree] = entry
		}
		if _, open := windowIn(snap, entry.PID, entry.Title); !open || home == to.ID {
			continue
		}
		rehoming = append(rehoming, worktree)
		position[worktree] = slices.IndexFunc(desktops, func(d Desktop) bool { return d.ID == home })
		if position[worktree] < 0 {
			position[worktree] = len(desktops)
		}
	}
	slices.SortFunc(rehoming, func(a, b string) int {
		return cmp.Or(cmp.Compare(position[a], position[b]), cmp.Compare(places[a].OrderKey, places[b].OrderKey), cmp.Compare(a, b))
	})
	for _, worktree := range rehoming {
		entry := gathered[worktree]
		rehome(gathered, &entry, to.ID, desktops)
		gathered[worktree] = entry
	}
	return gathered
}

// recordGathered records the home and order key that gathered holds for each worktree of homed,
// and the desktop its window is on in snap as the last one, so the window is not taken for one moved by hand since.
// A window that already awaited this home, and has not moved since, still does.
// An entry that has since taken a newer window is left unchanged.
func recordGathered(path string, snap Snapshot, gathered Places, homed []string) error {
	return writePlaces(path, func(places Places) Places {
		for _, worktree := range homed {
			from := gathered[worktree]
			entry, found := places[worktree]
			if !found || entry.PID != from.PID {
				continue
			}
			window, _ := windowIn(snap, entry.PID, entry.Title)
			desktop := desktopOf(window)
			awaited := entry.AwaitsHome && desktop != "" && desktop == entry.LastDesktop && snap.homeOf(entry) == from.Home
			entry.Home, entry.HomeName, entry.HomeNumber, entry.OrderKey = from.Home, from.HomeName, from.HomeNumber, from.OrderKey
			entry.LastDesktop = cmp.Or(desktop, entry.LastDesktop)
			entry.AwaitsHome = awaited && desktop != entry.Home
			places[worktree] = entry
		}
		return places
	})
}
