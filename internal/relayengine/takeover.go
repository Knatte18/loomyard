// takeover.go takes over the relay files the autonomy module of an older build left under its own directory:
// its relay record, its tick record and the mail waiting in its creel mailbox.

package relayengine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// takeOverWhy is the why of the hub events of the takeover.
const takeOverWhy = "the run relay took over the relay files the autonomy module of an older build left"

// takenOverRecord is the relay record of an older build's autonomy module, as the relay reads it at the takeover.
type takenOverRecord struct {
	Forwards    map[int64]relayEntry     `json:"forwards,omitempty"`
	Sent        []int64                  `json:"sent,omitempty"`
	Dropped     []int64                  `json:"dropped,omitempty"`
	FailedReads int                      `json:"failed_reads,omitempty"`
	Held        map[string]takenOverHalt `json:"held,omitempty"`
	Answerers   map[int64]answererEntry  `json:"answerers,omitempty"`
	// Offered maps the slug of each draft offer the module mailed to the key of its entries then.
	Offered map[string]string `json:"offered,omitempty"`
	// Pending maps the slug of each draft offer that waited to be mailed to the start of its wait.
	Pending map[string]takenOverOffer `json:"pending_offers,omitempty"`
	Waits   map[string]agentWait      `json:"waits,omitempty"`
}

// takenOverHalt is a held halt of an older build's record.
type takenOverHalt struct {
	heldHalt
	// Escalated marks a hold over an escalated round, and LineOwed a held line that had not reached Slack.
	Escalated bool `json:"escalated,omitempty"`
	LineOwed  bool `json:"line_owed,omitempty"`
}

// takenOverOffer is a waiting draft offer of an older build's record.
type takenOverOffer struct {
	Since time.Time `json:"since"`
}

// takeOver takes over the relay files the autonomy module of an older build left under Deps.TakeOver.
// It removes the old tick record first, since an older binary's route reads it as a live relay.
// Then it moves the old relay record's entries into the relay's own record.
// Each forward and answerer is marked as held under the old module's name.
// It hands the record's draft offers to the autonomy module through Deps.TakeOverOffers.
// A held halt over an escalated round that still owes its hold or line is left owing the orch one line.
// The relay then reads the old module's mailbox at its next read, whether or not the module left a relay record.
// It goes on reading it while a taken-over entry stands.
// It removes the old relay record last, so a takeover that fails part way is taken up again by the next tick.
// An entry already in the relay's record is kept as it stands.
func (m *Relay) takeOver() error {
	old := m.deps.TakeOver
	if old.Dir == "" {
		return nil
	}
	if err := os.Remove(old.TickPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the old module's tick record: %w", err)
	}
	record, found, err := state.ReadJSON[takenOverRecord](old.RelayPath, old.RelayLockPath)
	if err != nil {
		return fmt.Errorf("read the old module's relay record: %w", err)
	}
	if !found {
		return m.markTakenOver()
	}
	if err := m.takeOverOffers(record); err != nil {
		return err
	}
	held := takenOverHolds(record.Held)
	err = m.updateRecord(func(own *relayRecord) {
		if own.Forwards == nil {
			own.Forwards = map[int64]relayEntry{}
		}
		for id, entry := range record.Forwards {
			if _, kept := own.Forwards[id]; !kept {
				entry.TakenOver = true
				own.Forwards[id] = entry
			}
		}
		if own.Answerers == nil {
			own.Answerers = map[int64]answererEntry{}
		}
		for id, entry := range record.Answerers {
			if _, kept := own.Answerers[id]; !kept {
				entry.TakenOver = true
				own.Answerers[id] = entry
			}
		}
		if own.Held == nil {
			own.Held = map[string]heldHalt{}
		}
		for key, halt := range held {
			if _, kept := own.Held[key]; !kept {
				own.Held[key] = halt
			}
		}
		if own.Waits == nil {
			own.Waits = map[string]agentWait{}
		}
		for agent, wait := range record.Waits {
			if _, kept := own.Waits[agent]; !kept {
				own.Waits[agent] = wait
			}
		}
		own.TakenOverSent = mergeIDs(own.TakenOverSent, record.Sent)
		own.TakenOverDropped = mergeIDs(own.TakenOverDropped, record.Dropped)
		own.TakenOverFailedReads = max(own.TakenOverFailedReads, record.FailedReads)
		own.ReadTakenOver = true
		own.TookOver = true
	})
	if err != nil {
		return err
	}
	if err := os.Remove(old.RelayPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the old module's relay record: %w", err)
	}
	logger.Info("relayengine: took over the old module's relay record",
		"forwards", len(record.Forwards), "answerers", len(record.Answerers), "held", len(held), "waits", len(record.Waits))
	m.record("", fmt.Sprintf("took over %d forwards, %d answerers, %d held halts and %d waits",
		len(record.Forwards), len(record.Answerers), len(held), len(record.Waits)), takeOverWhy)
	return nil
}

// markTakenOver marks the old module's mailbox for one read on the first takeover that finds no relay record.
// Mail can wait there all the same.
func (m *Relay) markTakenOver() error {
	record, err := m.readRecord()
	if err != nil || record.TookOver {
		return err
	}
	return m.updateRecord(func(own *relayRecord) {
		own.ReadTakenOver = true
		own.TookOver = true
	})
}

// takeOverOffers hands the draft offers of record to the autonomy module, which offers none of them again.
// A relay with no seam for it, or a record holding no offer, hands nothing.
func (m *Relay) takeOverOffers(record takenOverRecord) error {
	if m.deps.TakeOverOffers == nil || (len(record.Offered) == 0 && len(record.Pending) == 0) {
		return nil
	}
	pending := make(map[string]time.Time, len(record.Pending))
	for slug, offer := range record.Pending {
		pending[slug] = offer.Since
	}
	if err := m.deps.TakeOverOffers(slices.Sorted(maps.Keys(record.Offered)), pending); err != nil {
		return fmt.Errorf("hand the old module's draft offers to the autonomy module: %w", err)
	}
	return nil
}

// takenOverHolds returns what the relay keeps of held.
// A halt over an escalated round is a stop the orch settles, so no run is held for it.
// One that still owed its hold or its line is kept as refused, owing the orch that line, and any other is left out.
func takenOverHolds(held map[string]takenOverHalt) map[string]heldHalt {
	kept := map[string]heldHalt{}
	for key, halt := range held {
		if halt.Escalated {
			if !halt.HoldOwed && !halt.LineOwed {
				continue
			}
			halt.HoldOwed, halt.NoteOwed, halt.Refused, halt.EscalationOwed = false, false, true, true
		}
		kept[key] = halt.heldHalt
	}
	return kept
}

// sendEscalatedRounds mails the orch one unrelayed line for each held halt that owes the line of its escalated round.
// With no orch strand recorded it sends nothing, and the lines stay owed.
func (m *Relay) sendEscalatedRounds() error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(record.Held)) {
		halt := record.Held[key]
		if !halt.EscalationOwed {
			continue
		}
		orch, recorded := m.deps.Orch()
		if !recorded {
			return nil
		}
		line := fmt.Sprintf("%s: an escalated round the autonomy module of an older build held for its level is a stop you settle: %s", halt.Slug, halt.Note)
		if _, err := m.deps.Creel.PostTagged(orch, line, creelengine.PostTags{Run: halt.Slug}); err != nil {
			return fmt.Errorf("send the escalated round of %s to the orch: %w", halt.Slug, err)
		}
		m.record(halt.Slug, fmt.Sprintf("sent the escalated round of %s to %s unrelayed", halt.Slug, orch), takeOverWhy)
		halt.EscalationOwed = false
		if err := m.putHeld(key, halt); err != nil {
			return err
		}
	}
	return nil
}

// mergeIDs returns own with every id of more it lacks, sorted.
func mergeIDs(own, more []int64) []int64 {
	merged := slices.Clone(own)
	for _, id := range more {
		if !slices.Contains(merged, id) {
			merged = append(merged, id)
		}
	}
	slices.Sort(merged)
	return merged
}
