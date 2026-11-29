// requiredseams.go installs the seams fabric requires.
// Each one adapts the module that owns run records, run locks or status records.

package fabriccli

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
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

// statusCodec adapts shed's status record readers to fabric's status codec.
func statusCodec() *fabricengine.StatusCodec {
	return &fabricengine.StatusCodec{
		LastMachine: shedengine.StatusLastMachine,
		Recorded:    shedengine.StatusRecorded,
		Takeover:    takeoverEntryOf,
	}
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
	}
}
