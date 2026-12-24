// runsettingsrule_test.go tests the judgement of which session may change an entry's run_settings, profile or account.

package boardcli

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJudgeRunSettingsCaller(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const taskSession, beamOrch = "ly:task-a:loom", "ly:area:orch"
	quiet := &profileWrite{name: "light", profile: runprofile.Profile{"darn": {"beam": map[string]any{"pull_request": "review"}}}}
	loud := &profileWrite{name: "wild", profile: runprofile.Profile{"darn": {"beam": map[string]any{"autonomy": "full"}}}}
	const refused = "a run_settings, profile or account change is refused from the session ly:task-a:loom, which is no orch of the entry's beam; " +
		"way forward: the operator, the hub orch or the orch of the entry's beam makes the change"
	const outside = "a run_settings, profile or account change is refused from the session ly:area:orch: a beam's orch writes only under its own beam \"area\"; " +
		"way forward: pass the wish, what to make and why, to the beam's parent orch with `lym creel post ly:outer:orch --expect-reply \"<wish>\"`, and it decides where the work goes"

	tests := []struct {
		name     string
		facts    callerFacts
		wantRead callerRead
		// wantErr is the whole refusal.
		// Empty means none.
		wantErr string
	}{
		{"NoSlugPasses", callerFacts{strandName: "ly:orch", links: []string{""}}, callerReadNothing, ""},
		{"TheOperatorPasses", callerFacts{links: []string{""}}, callerReadNothing, ""},
		{"TriagePasses", callerFacts{strandName: "ly:area:triage", links: []string{""}}, callerReadNothing, ""},
		{"TaskSessionRefused", callerFacts{strandName: taskSession, links: []string{""}}, callerReadNothing, refused},
		{"ProfileAloneAsksForTheSandboxCheck", callerFacts{strandName: taskSession, profileAlone: quiet}, callerReadSandbox, ""},
		{"ProfileAloneOnASandboxPasses", callerFacts{strandName: taskSession, profileAlone: quiet, sandboxRead: true, sandboxPermitted: true}, callerReadNothing, ""},
		{"AutonomyProfileOnASandboxRefused", callerFacts{strandName: taskSession, profileAlone: loud, sandboxRead: true, sandboxPermitted: true}, callerReadNothing,
			`the profile "wild" is refused from the session ly:task-a:loom: its darn block sets beam.autonomy, which a run session never sets; ` +
				"way forward: name a profile that sets no beam.autonomy, or the operator or this hub's orch sets the profile"},
		{"FailedSandboxCheckRefused", callerFacts{strandName: taskSession, profileAlone: quiet, sandboxRead: true, sandboxErr: errors.New("no hubs")}, callerReadNothing,
			"a profile change is refused from the session ly:task-a:loom: whether the session's hub owns this hub as a sandbox cannot be settled: no hubs; " +
				"way forward: resolve the cause above, or the operator, the hub orch or the orch of the entry's beam makes the change"},
		{"NoSandboxRefused", callerFacts{strandName: taskSession, profileAlone: quiet, sandboxRead: true}, callerReadNothing, refused},
		{"OrchAsksForTheFirstLink", callerFacts{strandName: beamOrch, links: []string{"sub", "old"}}, callerReadLinkBeam, ""},
		{"OrchAsksForTheNextLink", callerFacts{strandName: beamOrch, links: []string{"sub", "old"}, beams: []string{"area"}}, callerReadLinkBeam, ""},
		{"OrchWithinItsBeamPasses", callerFacts{strandName: beamOrch, links: []string{"sub", "old"}, beams: []string{"area", "area"}}, callerReadNothing, ""},
		{"LinkOutsideTheBeamAsksForTheParent", callerFacts{strandName: beamOrch, links: []string{"elsewhere", "old"}, beams: []string{""}}, callerReadParentBeam, ""},
		{"LinkOutsideTheBeamRefused", callerFacts{strandName: beamOrch, links: []string{"elsewhere"}, beams: []string{""}, parentRead: true, parentBeam: "outer"}, callerReadNothing, outside},
		{"StoredProjectLeavingTheBeamRefused", callerFacts{strandName: beamOrch, links: []string{"sub", "old"}, beams: []string{"area", "other"}, parentRead: true, parentBeam: "outer"}, callerReadNothing, outside},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read, err := judgeRunSettingsCaller(tt.facts)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if read != tt.wantRead || got != tt.wantErr {
				t.Errorf("judgeRunSettingsCaller() = %d, %q; want %d, %q", read, got, tt.wantRead, tt.wantErr)
			}
		})
	}
}
