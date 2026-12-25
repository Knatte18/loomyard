// farmroute_enforcement_test.go enforces `PATTERN-gate-farm`:
// a gate tier run reaches a farm only through the farm's server and the hub's listener, which speak one protocol,
// and a farm runner masks /run and owns copies of ssh's included config files.

package main

import (
	"path"
	"slices"
	"strconv"
	"testing"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
)

// TestFarmRunRoute verifies that only the packages of the farm route import the farm protocol,
// and that a farm runner's default mount steps mask /run, where the host's daemons keep their sockets.
// They also copy /etc/ssh/ssh_config.d, so the run's user owns the config files ssh includes.
// It holds the protocol's spellings of the JUnit results format and the gate process variable to lym's own.
//
//lym:guard
//lym:only darn-guards finalize
func TestFarmRunRoute(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	protocol := scankit.NetworkModulePath + "/farmwire"
	allowed := scankit.NewAllowlist([]scankit.Entry{
		{Key: "cmd/lym/", Why: "runs the farm's modes"},
		{Key: "internal/creelcli/", Why: "hands the peer service creel's machine mail in farmwire's letter type and carries no tier run"},
		{Key: "internal/gatecli/", Why: "asks for a farm run"},
		{Key: "internal/gateslot/", Why: "weighs the farm's queue reports for the hub's slots and names the variables a farm run sets"},
		{Key: "lymnet/farmcaller/", Why: "provisions a farm from the calling machine"},
		{Key: "lymnet/farmjob/", Why: "declares the job a run's commands go in as"},
		{Key: "lymnet/farmlang/", Why: "lays out the dependencies the messages name"},
		{Key: "lymnet/farmlisten/", Why: "the hub's listener and its lease client"},
		{Key: "lymnet/farmserve/", Why: "the farm's server"},
		{Key: "lymnet/peerservice/", Why: "the peer service exchanges what two machines say of themselves and releases over farmwire and carries no tier run"},
		{Key: "lymnet/testkit/farmkit/", Why: "drives both ends in tests"},
		{Key: "lymnet/testkit/farmstart/", Why: "starts the farm's modes and stands in for its jobs in tests"},
		{Key: "lymnet/testkit/netkit/", Why: "stands in for creel's machine mail in tests of the peer service"},
	})
	scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots("tools")}, func(f *scankit.File) {
		for _, spec := range f.AST(t, scankit.SharedMode).Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("unquote the import %s of %s: %v", spec.Path.Value, f.Rel, err)
			}
			if imported == protocol && !allowed.Allowed(path.Dir(f.Rel)+"/") {
				t.Errorf("`PATTERN-gate-farm` violated: %s imports %s; a gate tier run reaches a farm only through its route",
					f.Rel, protocol)
			}
		}
	})
	allowed.RequireNoStale(t)

	if masks := farmserve.DefaultMountSteps().Masks; !slices.Contains(masks, "/run") {
		t.Errorf("`PATTERN-gate-farm` violated: the farm runner's masks %q leave /run, and its host sockets, open", masks)
	}
	if copies := farmserve.DefaultMountSteps().OwnedCopies; !slices.Contains(copies, "/etc/ssh/ssh_config.d") {
		t.Errorf("`PATTERN-gate-farm` violated: the farm runner's owned copies %q leave /etc/ssh/ssh_config.d to its host owner,"+
			" and ssh refuses an included config file it does not find owned by the running user", copies)
	}
	if farmwire.ResultsJUnit != langtable.ResultsJUnit.String() {
		t.Errorf("farmwire.ResultsJUnit = %q; want %q", farmwire.ResultsJUnit, langtable.ResultsJUnit.String())
	}
	if farmwire.GateProcessEnv != gaterun.EnclosingGateEnv {
		t.Errorf("farmwire.GateProcessEnv = %q; want %q", farmwire.GateProcessEnv, gaterun.EnclosingGateEnv)
	}
}
