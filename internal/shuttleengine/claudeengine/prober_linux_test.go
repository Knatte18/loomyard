// prober_linux_test.go covers process liveness for registry entries that name the PID namespace they were written in.

package claudeengine

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProcessLiveness_PIDNamespace(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ownNamespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	// The kernel numbers namespaces far above 1, so no reader runs in this one.
	const otherNamespace = "pid:[1]"

	tests := []struct {
		name      string
		namespace string
		alive     bool
		want      shuttleengine.Liveness
	}{
		{"a gone pid of another namespace is unproven", otherNamespace, false, shuttleengine.LivenessUnproven},
		{"a live pid of another namespace is unproven", otherNamespace, true, shuttleengine.LivenessUnproven},
		{"a gone pid of the own namespace is dead", ownNamespace, false, shuttleengine.LivenessDead},
		{"a live pid of the own namespace is alive", ownNamespace, true, shuttleengine.LivenessAlive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registryDir := t.TempDir()
			writeRegistryEntry(t, registryDir, "23.json", fmt.Sprintf(
				`{"pid":23,"sessionId":%q,"procStart":"100","pidDomain":"linux:0123456789abcdef0123456789abcdef:%s"}`,
				resumeTestID, tt.namespace))
			alive := func(int) bool { return tt.alive }
			startTime := func(int) (string, bool) { return "100", tt.alive }
			if got := processLiveness(resumeTestID, []string{registryDir}, alive, startTime); got != tt.want {
				t.Errorf("processLiveness() = %v; want %v", got, tt.want)
			}
		})
	}
}
