// probe.go names the command line that probes a new lym binary and the key of its answer.

package lymrelease

// The probe runs as `lym <ProbeGroup> <ProbeVerb>`.
const (
	// ProbeGroup is the command group that holds the probe.
	ProbeGroup = "quarry"
	// ProbeVerb is the probe's verb inside its group.
	ProbeVerb = "probe"
	// ProbeCommitKey is the key of the probe's answer that holds the probed build's commit.
	ProbeCommitKey = "commit"
)
