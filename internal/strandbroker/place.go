// place.go finds the identity record of the strand a peer's process runs in.

package strandbroker

import "fmt"

// Place finds the strand whose pane holds the connecting process.
// ancestry is the process and its parents, the peer first, and panes are the live panes of the server at socket.
// It walks ancestry to the first pid that is a pane's pid.
// It answers the one record on socket whose binding names both that pane's id and its live pid.
// A record that binds the pane with another pid is ignored.
// After a server rebirth other worktrees' records keep stale bindings until their own engine's next op.
// Pane ids repeat.
// It refuses a peer in no pane, and no record or more than one.
func Place(ancestry []int, panes []Pane, records []Record, socket string) (Record, error) {
	pane, found := paneOfAncestry(ancestry, panes)
	if !found {
		return Record{}, refuse(RulePlacement, "the caller's process is in no pane of the hub's reed server",
			"run the verb from a strand's own pane")
	}
	var matches []Record
	for _, record := range records {
		if record.Socket == socket && record.PaneID == pane.ID && record.PanePID == pane.PID {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Record{}, refuse(RulePlacement,
			fmt.Sprintf("no strand identity record binds pane %s with pid %d", pane.ID, pane.PID),
			"a strand started before identity records were kept has none, and a stale binding is rebuilt by the strand's start, so start the strand again")
	default:
		return Record{}, refuse(RulePlacement,
			fmt.Sprintf("%d strand identity records bind pane %s with pid %d", len(matches), pane.ID, pane.PID),
			"remove the strand that no longer runs there with `lym reed remove` from a host shell")
	}
}

// paneOfAncestry answers the pane of the first pid of ancestry that is a pane's pid.
func paneOfAncestry(ancestry []int, panes []Pane) (Pane, bool) {
	for _, pid := range ancestry {
		for _, pane := range panes {
			if pane.PID == pid {
				return pane, true
			}
		}
	}
	return Pane{}, false
}
