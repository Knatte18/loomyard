// hostcpus.go builds the reports of a Windows host on its CPUs.

package farmkit

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/peerengine"
)

// TwoCacheHost names the CPUs of a host with 32 threads as its report does:
// two threads to a core, numbered beside each other, and two last-level caches of 16 threads.
func TwoCacheHost() string {
	cpus := make([]string, 32)
	for number := range cpus {
		cpus[number] = fmt.Sprintf("%d:%d:%d", number, number/2, number/16)
	}
	return strings.Join(cpus, ",")
}

// HostReport returns the report of a host with cpus on which the listed program runs, "" for none.
// held lists the CPUs the farm has, as in `8-31`.
func HostReport(t *testing.T, program, cpus, held string) peerengine.GamingReport {
	t.Helper()
	data, err := json.Marshal(map[string]string{"program": program, "cpus": cpus, "held": held, "fault": ""})
	if err != nil {
		t.Fatal(err)
	}
	report, err := peerengine.ParseGamingReport(data)
	if err != nil {
		t.Fatal(err)
	}
	return report
}
