// dobbyfarm.go fills the dobby's read of the thread counts the farms name in the hub's gate records.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// farmThreadCounts returns the read of each farm's newest thread count in the gate records of the hub of prime.
// A record that names no count says nothing of its farm.
func farmThreadCounts(prime *lymcwd.Location) func() ([]dobbyengine.FarmThreads, error) {
	return func() ([]dobbyengine.FarmThreads, error) {
		records, err := gateslot.ReadRunRecords(gateslot.RunLogDir(hubgeom.GateDir(prime)))
		if err != nil {
			return nil, err
		}
		newest := map[string]dobbyengine.FarmThreads{}
		for _, record := range records {
			if record.Host == "" || record.FarmCPUs.Allowed == 0 || record.Start.Before(newest[record.Host].At) {
				continue
			}
			newest[record.Host] = dobbyengine.FarmThreads{Farm: record.Host, Threads: record.FarmCPUs.Allowed, At: record.Start}
		}
		counts := make([]dobbyengine.FarmThreads, 0, len(newest))
		for _, count := range newest {
			counts = append(counts, count)
		}
		return counts, nil
	}
}
