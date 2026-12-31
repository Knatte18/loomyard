// digest.go builds the hub digest: a span of the hub's event record beside the board's entries, grouped by entry.
// It sorts each group's events into what landed, what halted, what was chosen and why,
// and what waits for the operator.

package reportengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// DigestEvent is one event of the span as the digest shows it.
type DigestEvent struct {
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"`
	Actor string    `json:"actor"`
	What  string    `json:"what"`
	Why   string    `json:"why,omitempty"`

	// Class is the event's class, empty for an event that has none.
	Class string `json:"class,omitempty"`
}

// DigestDelivery counts one event class's events of the span by how they reached the orch.
// Wakes counts the events that woke the orch at once.
// Batched counts those left for a later report.
// Reported counts the batched events that a report in the span names.
type DigestDelivery struct {
	Class    string `json:"class"`
	Wakes    int    `json:"wakes"`
	Batched  int    `json:"batched"`
	Reported int    `json:"reported"`
}

// DigestWait is a post of the span that waits on the operator: Wait names what it waits for, such as `held`.
type DigestWait struct {
	Wait string `json:"wait"`
	DigestEvent
}

// DigestRun is an entry's run as the board shows it now: its state, such as running or halted, and the row it stands at.
type DigestRun struct {
	State string `json:"state"`
	Row   string `json:"row"`
}

// DigestGroup is the digest of one board entry, or of the events that concern no entry.
// Handle, Slug and Title are empty for the group of events with no entry.
// Title is also empty for an entry the board no longer holds.
// Handle is empty for an entry the board does not hold open.
// Run is nil when the board shows no run for the entry.
// Other counts the span's events of the group that no other part shows.
type DigestGroup struct {
	Handle  string        `json:"handle,omitempty"`
	Slug    string        `json:"slug,omitempty"`
	Title   string        `json:"title,omitempty"`
	Run     *DigestRun    `json:"run,omitempty"`
	Landed  []DigestEvent `json:"landed"`
	Halted  []DigestEvent `json:"halted"`
	Chosen  []DigestEvent `json:"chosen"`
	Waiting []DigestWait  `json:"waiting"`
	Other   int           `json:"other"`
}

// Digest is the summary of a span of the hub's event record.
// RecordStart is the time of the record's earliest event, zero for an empty record.
// PredatesRecord is true when the span opens before that event,
// or the record is empty, so the digest shows only what the record still holds.
// Entries holds one group per entry, in slug order;
// NoEntry holds the events that concern no entry.
// Deliveries holds one count per event class the span holds, in class order, over every event of the span.
type Digest struct {
	Since          time.Time        `json:"since"`
	RecordStart    time.Time        `json:"record_start,omitzero"`
	PredatesRecord bool             `json:"predates_record"`
	Deliveries     []DigestDelivery `json:"deliveries"`
	Entries        []DigestGroup    `json:"entries"`
	NoEntry        DigestGroup      `json:"no_entry"`
}

// BoardTasks returns the board's entries at the snapshot's board tip.
// A tip holding no board holds none.
func BoardTasks(src Sources) ([]boardengine.Task, error) {
	data, found, err := boardFileAt(src.Board, src.BoardTip)
	if err != nil || !found {
		return nil, err
	}
	tasks, err := boardengine.ParseBoardTasks(data)
	if err != nil {
		return nil, fmt.Errorf("reportengine: read the board at %s: %w", src.BoardTip, err)
	}
	return tasks, nil
}

// ComputeDigest returns the digest of span's events from since on, grouped by the entry each concerns,
// beside board's entries.
// An event goes to the entry its slug names, or else to the board entry with its handle,
// following renames and merges of the span.
// A group shows its entry's handle only while the board holds the entry open.
// An entry with a run on the board gets a group even with no event in the span.
// A landing goes to Landed.
// A halt or knock-off post goes to Halted.
// A settle, a triage, an event lym settled alone or any other event with a why goes to Chosen.
// When importantOnly is set, only the important events are grouped, though the board's run groups still show;
// the delivery counts still cover every event of the span.
// A Slack post opening with an operator wait waits on the operator while its entry stays on the board and is not done.
// For each wait only the entry's latest such post is kept.
// It reads no clock.
func ComputeDigest(span hubevents.Span, board []boardengine.Task, since time.Time, importantOnly bool) Digest {
	bySlug := map[string]boardengine.Task{}
	slugOfHandle := map[string]string{}
	for _, task := range board {
		bySlug[task.Slug] = task
		if task.Handle != "" {
			slugOfHandle[task.Handle] = task.Slug
		}
	}

	groups := map[string]*DigestGroup{}
	group := func(slug string) *DigestGroup {
		if existing := groups[slug]; existing != nil {
			return existing
		}
		created := newDigestGroup()
		created.Slug = slug
		if task, onBoard := bySlug[slug]; onBoard {
			created.Title, created.Run = task.Title, digestRun(task.Status)
			if !boardengine.IsDoneStatus(task.Status) {
				created.Handle = task.Handle
			}
		}
		groups[slug] = created
		return created
	}
	for _, task := range board {
		if digestRun(task.Status) != nil {
			group(task.Slug)
		}
	}

	noEntry := newDigestGroup()
	slugs := slugsAfterRenamesAndMerges(span.Events)
	for i, event := range span.Events {
		if importantOnly && !hubevents.Important(event) {
			continue
		}
		slug := slugs[i]
		if slug == "" {
			slug = slugOfHandle[event.Entry.Handle]
		}
		target, open := noEntry, true
		if slug != "" {
			target = group(slug)
			task, onBoard := bySlug[slug]
			open = onBoard && !boardengine.IsDoneStatus(task.Status)
		}
		target.add(event, open)
	}

	digest := Digest{Since: since, RecordStart: span.Start, Deliveries: digestDeliveries(span.Events), NoEntry: *noEntry, Entries: []DigestGroup{}}
	digest.PredatesRecord = span.Start.IsZero() || since.Before(span.Start)
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		digest.Entries = append(digest.Entries, *groups[key])
	}
	return digest
}

// digestDeliveries counts the wakes, batched events and reported batched events of each event class in events.
// An event with no class is not counted.
// The result is sorted by class and never nil.
func digestDeliveries(events []hubevents.Event) []DigestDelivery {
	reported := map[string]bool{}
	for _, event := range events {
		for _, id := range hubevents.ReportFlushIDs(event) {
			reported[id] = true
		}
	}
	byClass := map[string]*DigestDelivery{}
	for _, event := range events {
		if event.Class == "" {
			continue
		}
		counts := byClass[event.Class]
		if counts == nil {
			counts = &DigestDelivery{Class: event.Class}
			byClass[event.Class] = counts
		}
		switch event.Delivery {
		case hubevents.DeliveryWake:
			counts.Wakes++
		case hubevents.DeliveryBatched:
			counts.Batched++
			if reported[event.ID] {
				counts.Reported++
			}
		}
	}
	deliveries := []DigestDelivery{}
	for _, class := range slices.Sorted(maps.Keys(byClass)) {
		deliveries = append(deliveries, *byClass[class])
	}
	return deliveries
}

// slugsAfterRenamesAndMerges returns the slug each of events names after the later renames and merges.
// The events come in time order.
// A merged slug leads to the entry the merge folded it into.
// The slug is empty for an event naming none.
// Only a recorded rename or merge links two slugs, never a handle:
// an event of an older board can carry a handle that was later given to another entry.
func slugsAfterRenamesAndMerges(events []hubevents.Event) []string {
	slugs := make([]string, len(events))
	renamedTo := map[string]string{}
	for i, event := range slices.Backward(events) {
		slug := event.Entry.Slug
		// A post's recorded slug can keep the colon that follows it in the text, so the text is read instead.
		if event.Kind == hubevents.KindSlackPost {
			if wait, named := operatorWait(event.What); wait != "" {
				slug = named
			}
		}
		if later, renamed := renamedTo[slug]; renamed {
			slug = later
		}
		slugs[i] = slug
		if event.Kind != hubevents.KindBoardWrite {
			continue
		}
		if from, to, renamed := boardengine.RenameInWriteText(event.What); renamed {
			final, again := renamedTo[to]
			if !again {
				final = to
			}
			// Before this rename the new slug was not this entry's, so its later renames do not reach further back.
			delete(renamedTo, to)
			renamedTo[from] = final
		}
		if merged, into := boardengine.MergesInWriteText(event.What); len(merged) > 0 {
			final, again := renamedTo[into]
			if !again {
				final = into
			}
			for _, slug := range merged {
				renamedTo[slug] = final
			}
		}
	}
	return slugs
}

// newDigestGroup returns a group whose parts are empty lists, so each part encodes as a list.
func newDigestGroup() *DigestGroup {
	return &DigestGroup{Landed: []DigestEvent{}, Halted: []DigestEvent{}, Chosen: []DigestEvent{}, Waiting: []DigestWait{}}
}

// add files event into the group's part its kind and why pick.
// open reports whether the event's entry is still open on the board.
func (g *DigestGroup) add(event hubevents.Event, open bool) {
	shown := DigestEvent{Time: event.Time, Kind: event.Kind, Actor: event.Actor, What: event.What, Why: event.Why, Class: event.Class}
	wait, _ := operatorWait(event.What)
	switch {
	case event.Class == hubevents.ClassLymSettle:
		g.Chosen = append(g.Chosen, shown)
	case event.Kind == hubevents.KindLanding:
		g.Landed = append(g.Landed, shown)
	case event.Kind == hubevents.KindHalt || event.Kind == hubevents.KindKnockOff:
		g.Halted = append(g.Halted, shown)
	case event.Kind == hubevents.KindSettle || event.Kind == hubevents.KindTriage || event.Why != "":
		g.Chosen = append(g.Chosen, shown)
	case event.Kind == hubevents.KindSlackPost && open && wait != "":
		g.addWait(DigestWait{Wait: wait, DigestEvent: shown})
	default:
		g.Other++
	}
}

// addWait keeps wait as the group's one wait of its kind, replacing an earlier one, which then counts under Other.
// The span's events come in time order, so the wait kept is the latest.
func (g *DigestGroup) addWait(wait DigestWait) {
	for i, existing := range g.Waiting {
		if existing.Wait == wait.Wait {
			g.Waiting[i] = wait
			g.Other++
			return
		}
	}
	g.Waiting = append(g.Waiting, wait)
}

// operatorWait returns the operator wait a post's text opens with and the slug the post names after it.
// A knock-off under its earlier phrase is a knock-off wait.
// Both are empty when the text opens with no operator wait.
func operatorWait(text string) (wait, slug string) {
	header, ok := creelengine.ParseKnockOffHeader(text)
	if !ok {
		return "", ""
	}
	if header.IsKnockOff() {
		return creelengine.KnockOffPhrase, header.Slug
	}
	return header.Kind, header.Slug
}

// digestRun returns the run a board status shows, nil for a status that is no run status.
// A run status opens with the run's state, one word, and names the row after it.
func digestRun(status *string) *DigestRun {
	row, isRun := boardengine.RunStatusProducer(status)
	if !isRun {
		return nil
	}
	state, _, _ := strings.Cut(*status, " ")
	return &DigestRun{State: state, Row: row}
}
