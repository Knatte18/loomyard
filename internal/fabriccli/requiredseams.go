// requiredseams.go installs the seams fabric requires.
// Each one adapts the module that owns run records, run locks or status records.

package fabriccli

import (
	"encoding/json"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// InstallRequiredSeams installs fabric's run-records paths, run locks and status codec for the whole process.
// Every process that runs fabric on a hub needs them before its first verb.
func InstallRequiredSeams() {
	fabricengine.SetRunRecordPaths(runRecordPaths())
	fabricengine.SetRunLocks(runLocks())
	fabricengine.SetStatusCodec(statusCodec())
}

// runLocks adapts shed's run locks to fabric's.
func runLocks() *fabricengine.RunLocks {
	return &fabricengine.RunLocks{
		PrimeRunLock: shedrun.PrimeRunLock,
		StatusLock:   shedrun.StatusLock,
	}
}

// statusCodec adapts shed's status record readers and writer to fabric's status codec.
func statusCodec() *fabricengine.StatusCodec {
	return &fabricengine.StatusCodec{
		LastMachine: shedengine.StatusLastMachine,
		Recorded:    shedengine.StatusRecorded,
		Takeover:    takeoverEntryOf,
		Unfinished:  statusUnfinished,
		Rows:        statusRows,
		Rewind:      rewindStatus,
	}
}

// statusUnfinished reports whether the status record in data names a state other than done.
func statusUnfinished(data []byte) (bool, error) {
	var status shedengine.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return false, err
	}
	return status.State != shedengine.StateDone, nil
}

// statusRows returns the current producer, state and history producers of the status record in data.
// It decodes those keys alone and tolerates every other.
func statusRows(data []byte) (fabriclayout.RunStatusRows, error) {
	var status struct {
		CurrentProducer string `json:"current_producer"`
		State           string `json:"state"`
		History         []struct {
			Producer string `json:"producer"`
		} `json:"history"`
	}
	if err := json.Unmarshal(data, &status); err != nil {
		return fabriclayout.RunStatusRows{}, err
	}
	rows := fabriclayout.RunStatusRows{CurrentProducer: status.CurrentProducer, State: status.State}
	for _, entry := range status.History {
		rows.HistoryProducers = append(rows.HistoryProducers, entry.Producer)
	}
	return rows, nil
}

// rewindStatus writes the status record data holds at statusPath under the lock at lockPath.
// The write goes through shed's status type, so a key the file holds that the type does not declare is kept.
func rewindStatus(data []byte, statusPath, lockPath string) (parseErr, writeErr error) {
	status, err := shedengine.ParseStatusTolerant(data)
	if err != nil {
		return err, nil
	}
	return nil, state.WriteJSON(statusPath, lockPath, status)
}

// takeoverEntryOf decodes a status record and returns its takeover entry as fabric's own.
// found is false when the record holds none.
func takeoverEntryOf(data []byte) (fabriclayout.TakeoverEntry, bool, error) {
	status, err := shedengine.ParseStatusTolerant(data)
	if err != nil || status.Takeover == nil {
		return fabriclayout.TakeoverEntry{}, false, err
	}
	taken := status.Takeover
	return fabriclayout.TakeoverEntry{Machine: taken.Machine, Subject: taken.Subject, At: taken.At}, true, nil
}

// runRecordPaths adapts shed's run directories to fabric's run-records paths.
func runRecordPaths() *fabricengine.RunRecordPaths {
	return &fabricengine.RunRecordPaths{
		RunsRoot:   shedrun.RunsRoot,
		Reserved:   shedrun.IsReserved,
		StatusFile: shedrun.StatusFile,
		TreeStatusRel: func(runID string) (string, error) {
			_, statusRel, err := shedrun.TreeRunFileRels(runID)
			return statusRel, err
		},
		RunsRootRel: shedrun.RunsRootRel,
		RunDirRel:   shedrun.RunDirRel,
		SelfRunID:   shedrun.SelfRunID,
	}
}
