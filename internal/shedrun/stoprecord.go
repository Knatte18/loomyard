// stoprecord.go declares the Go driver's stop record.
// It holds the identity of a run's newest stop and the halt facts its hand-back recorded.

package shedrun

import "github.com/Knatte18/loomyard/internal/shedengine"

// StopRecord is the Go driver's record of a run's newest stop.
// The driver opens a stop when a step ends in it and closes it before it steps the run again.
// A restarted driver that finds the stop open at the run's stop key takes its identity over,
// so a stop keeps one identity across a driver restart.
type StopRecord struct {
	// Stop is the newest stop the driver opened, the zero value before the first.
	Stop RecordedStop `json:"stop"`
	// Open is true from the stop's opening until the driver steps the run again.
	Open bool `json:"open"`
	// Opened counts the identities the driver opened for the run, so each new identity is distinct.
	Opened int `json:"opened"`
}

// RecordedStop is one stop of a run as the stop record holds it.
// Its halt facts are empty until the driver hands the stop back.
type RecordedStop struct {
	// ID is the stop's identity, unique within the run.
	ID string `json:"id"`
	// StopKey is the status's stop key at the stop.
	StopKey StopKey `json:"stop_key"`
	// HistoryIndex is the index of the stop's halt entry in the status history, nil for a stop that left none.
	HistoryIndex *int `json:"history_index,omitempty"`
	// Class is the settlement table's class of the stop, empty for a stop outside the table.
	Class string `json:"class,omitempty"`
	// Facts are the halt facts the stop's hand-back recorded.
	Facts shedengine.HaltFacts `json:"facts"`
}

// HaltKey returns the key of the halt at the stop key with identity id: the row's producer and the identity, joined.
// The identity makes every stop's key distinct, so a halt that folds into the same history entry gets a key of its own.
// Readers treat the key as an opaque string.
func HaltKey(key StopKey, id string) string {
	return key.CurrentProducer + "/" + id
}
