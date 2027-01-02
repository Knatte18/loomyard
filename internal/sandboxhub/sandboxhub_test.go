// sandboxhub_test.go covers the permit to write another hub, hubs read from disk and the reading of a child's end.

package sandboxhub_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPermits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	listUnreadable := errors.New("creel.yaml does not read")
	tests := []struct {
		name       string
		strandName string
		target     string
		// sandboxes is the list the session's hub answers; listErr fails the read instead.
		sandboxes []string
		listErr   error
		want      bool
		// wantRead says whether the session hub's list is read at all.
		wantRead bool
		wantErr  error
	}{
		{name: "RunOfOwnerWritesListedSandbox", strandName: "ly:some-task:darn", target: "lyt", sandboxes: []string{"cs", "lyt"}, want: true, wantRead: true},
		{name: "OrchThreadOfOwnerWritesListedSandbox", strandName: "ly:some-task:orch", target: "lyt", sandboxes: []string{"lyt"}, want: true, wantRead: true},
		{name: "RunOfOwnerOnUnlistedHub", strandName: "ly:some-task:darn", target: "other", sandboxes: []string{"lyt"}, wantRead: true},
		{name: "RunOnItsOwnHubListedAsSandbox", strandName: "ly:some-task:darn", target: "ly", sandboxes: []string{"ly"}},
		{name: "SlugFreeSession", strandName: "ly:orch", target: "lyt", sandboxes: []string{"lyt"}},
		{name: "OperatorWithNoStrandName", strandName: "", target: "lyt", sandboxes: []string{"lyt"}},
		{name: "HubWithNoShortname", strandName: "ly:some-task:darn", target: "", sandboxes: []string{"lyt"}},
		{name: "ListUnreadable", strandName: "ly:some-task:darn", target: "lyt", listErr: listUnreadable, wantRead: true, wantErr: listUnreadable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read := false
			sandboxesOf := func(owner string) ([]string, error) {
				read = true
				if owner != "ly" {
					t.Errorf("sandboxesOf(%q); want the session's hub ly", owner)
				}
				return tt.sandboxes, tt.listErr
			}

			got, err := sandboxhub.Permits(tt.strandName, tt.target, sandboxesOf)

			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("Permits(%q, %q) = %v, %v; want %v, %v", tt.strandName, tt.target, got, err, tt.want, tt.wantErr)
			}
			if read != tt.wantRead {
				t.Errorf("Permits(%q, %q) read the list = %v; want %v", tt.strandName, tt.target, read, tt.wantRead)
			}
		})
	}
}

func TestChildStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const read = "check with the row's read"
	tests := []struct {
		name    string
		writes  bool
		started bool
		ctxErr  error
		runErr  error
		// wantErr is a fragment of the error; an empty one wants none.
		wantErr  string
		wantRead bool
	}{
		{name: "ChildThatEndedOnItsOwn", writes: true, started: true},
		{name: "WriteThatExitedCleanlyAfterTheSignal", writes: true, started: true, ctxErr: context.Canceled, runErr: context.Canceled, wantErr: "was asked to end", wantRead: true},
		{name: "ReadThatWasAskedToEnd", started: true, ctxErr: context.Canceled, runErr: context.Canceled, wantErr: "was asked to end"},
		{name: "WriteThatNeverStarted", writes: true, ctxErr: context.Canceled, runErr: context.Canceled, wantErr: "way forward: re-run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			admission := sandboxhub.Admission{Target: "lyt", Row: sandboxhub.Row{ID: "board upsert", Writes: tt.writes}}

			status, err := sandboxhub.ChildStatus(admission, tt.started, tt.ctxErr, tt.runErr)

			got := ""
			if err != nil {
				got = err.Error()
			}
			if status != 0 || (err != nil) != (tt.wantErr != "") || !strings.Contains(got, tt.wantErr) {
				t.Errorf("childStatus() = %d, %q; want status 0 and an error holding %q", status, got, tt.wantErr)
			}
			if strings.Contains(got, read) != tt.wantRead {
				t.Errorf("childStatus() = %q; want it to say %q: %v", got, read, tt.wantRead)
			}
		})
	}
}

func TestRunMayWrite(t *testing.T) {
	// Not parallel: it sets the per-user state directory through the environment, and the process's build channel.
	tiergate.Require(t, 0)

	stateDir := t.TempDir()
	t.Setenv(standalonestate.StateHomeEnv, stateDir)
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() = %v; want nil", err)
	}
	// newHub makes a hub whose Bolt record reads shortname and whose creel.yaml holds creel, when it is not empty.
	newHub := func(shortname, creel string) string {
		t.Helper()
		hub := t.TempDir()
		bolt := fabriclayout.BoltDir(hub)
		if err := os.MkdirAll(configengine.ConfigDir(bolt), 0o755); err != nil {
			t.Fatalf("MkdirAll(config dir) = %v; want nil", err)
		}
		if err := fabricengine.WriteShortname(bolt, shortname); err != nil {
			t.Fatalf("WriteShortname(%q) = %v; want nil", shortname, err)
		}
		if creel != "" {
			if err := os.WriteFile(configengine.ConfigFile(bolt, "creel"), []byte(creel), 0o644); err != nil {
				t.Fatalf("write creel.yaml = %v; want nil", err)
			}
		}
		return hub
	}
	owner := newHub("ly", "sandbox_hubs:\n  - lyt\n  - lyu\n  - ly\n")
	sandbox := newHub("lyt", "")
	secondClone := newHub("lyt", "")
	unrecorded := newHub("lyu", "")
	other := newHub("other", "")
	records, err := hubregistry.Open(userStateDir)
	if err != nil {
		t.Fatalf("hubregistry.Open() = %v; want nil", err)
	}
	for _, entry := range []hubregistry.Entry{{HubPath: owner, Shortname: "ly"}, {HubPath: sandbox, Shortname: "lyt"}} {
		if err := records.Record(entry); err != nil {
			t.Fatalf("Record(%s) = %v; want nil", entry.Shortname, err)
		}
	}

	tests := []struct {
		name       string
		strandName string
		hubPath    string
		// deferral asks MayDefer instead of RunMayWrite.
		deferral bool
		want     bool
		// wantErr is a text the error holds, its way forward for a refusal; empty for no error.
		wantErr string
	}{
		{name: "RunOfOwnerWritesListedSandbox", strandName: "ly:some-task:darn", hubPath: sandbox, want: true},
		{name: "RunOfOwnerDefersInListedSandbox", strandName: "ly:some-task:darn", hubPath: sandbox, deferral: true, want: true},
		{name: "OrchOfOwnerDefersInListedSandbox", strandName: "ly:orch", hubPath: sandbox, deferral: true, want: true},
		{name: "OrchOfOwnerWritesListedSandbox", strandName: "ly:orch", hubPath: sandbox},
		{name: "PrimeStrandOfOwnerThatIsNoOrchDefers", strandName: "ly:planner", hubPath: sandbox, deferral: true},
		{name: "OrchOfOwnerDefersInUnlistedHub", strandName: "ly:orch", hubPath: other, deferral: true},
		{name: "RunOfOwnerOnUnlistedHub", strandName: "ly:some-task:darn", hubPath: other},
		{
			name: "SecondCloneOfAListedSandbox", strandName: "ly:some-task:darn", hubPath: secondClone,
			wantErr: "way forward: write the hub at " + sandbox + " instead; or, to keep " + secondClone +
				", the operator deletes or moves the directory " + sandbox + " from a shell outside any lym session and runs lym creel inbox once in a worktree of " +
				secondClone + ", since no lym verb removes a hub or changes a recorded shortname",
		},
		{name: "ListedSandboxTheRecordLacks", strandName: "ly:some-task:darn", hubPath: unrecorded, wantErr: "way forward: run lym creel inbox in that hub once"},
		{name: "HubWithNoShortnameRecord", strandName: "ly:some-task:darn", hubPath: filepath.Join(t.TempDir(), "bare")},
		{name: "RunOfHubTheRecordLacks", strandName: "zz:some-task:darn", hubPath: sandbox, wantErr: "way forward: run lym creel inbox in that hub once"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check, checkName := sandboxhub.RunMayWrite, "RunMayWrite"
			if tt.deferral {
				check, checkName = sandboxhub.MayDefer, "MayDefer"
			}

			got, err := check(tt.strandName, tt.hubPath)

			if got != tt.want || (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("%s(%q, %s) = %v, %v; want %v and an error holding %q", checkName, tt.strandName, tt.hubPath, got, err, tt.want, tt.wantErr)
			}
		})
	}

	checkout := filepath.Join(owner, "worktree")
	unreadable := newHub("lyx", "sandbox_hubs: {\n")
	hardenHub := filepath.Join(hardenshed.SandboxRoot(checkout), "hub-1", "throwaway")
	if err := os.MkdirAll(hardenHub, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", hardenHub, err)
	}
	channel, builtIn := buildinfo.Channel, buildinfo.Checkout
	t.Cleanup(func() { buildinfo.Channel, buildinfo.Checkout = channel, builtIn })
	builds := []struct {
		name     string
		channel  string
		checkout string
		hubPath  string
		// testHubs is the directory the environment names for a test run's hubs; empty names none.
		testHubs string
		refused  bool
	}{
		{name: "DevBuildInAListedHub", channel: buildinfo.ChannelDev, checkout: checkout, hubPath: sandbox},
		{name: "DevBuildInAHardenSandboxOfItsWorktree", channel: buildinfo.ChannelDev, checkout: checkout, hubPath: hardenHub},
		{name: "DevBuildInAnUnlistedHub", channel: buildinfo.ChannelDev, checkout: checkout, hubPath: other, refused: true},
		{name: "DevBuildInASecondCloneOfAListedHub", channel: buildinfo.ChannelDev, checkout: checkout, hubPath: secondClone, refused: true},
		{name: "DevBuildInTheHubItWasMadeInThatListsItself", channel: buildinfo.ChannelDev, checkout: checkout, hubPath: owner, refused: true},
		{name: "DevBuildWhoseListDoesNotRead", channel: buildinfo.ChannelDev, checkout: filepath.Join(unreadable, "worktree"), hubPath: sandbox, refused: true},
		{name: "DevBuildThatNamesNoWorktree", channel: buildinfo.ChannelDev, hubPath: sandbox, refused: true},
		{name: "ProductionBuildInAnUnlistedHub", channel: buildinfo.ChannelProduction, hubPath: other},
		{name: "DevBuildInAHubOfATestRun", channel: buildinfo.ChannelDev, checkout: checkout, hubPath: other, testHubs: filepath.Dir(other), refused: true},
		{name: "BuildWithNoChannelInAnUnlistedHub", hubPath: other, refused: true},
		{name: "BuildWithNoChannelInAListedHub", hubPath: sandbox, refused: true},
		{name: "BuildWithNoChannelInAHubOfATestRun", hubPath: other, testHubs: filepath.Dir(other)},
		{name: "BuildWithNoChannelOutsideTheHubsOfATestRun", hubPath: other, testHubs: stateDir, refused: true},
	}
	for _, tt := range builds {
		buildinfo.Channel, buildinfo.Checkout = tt.channel, tt.checkout
		t.Setenv(lymtemp.TestHubsEnv, tt.testHubs)

		err := sandboxhub.RefuseDevBuild(tt.hubPath)

		if (err != nil) != tt.refused {
			t.Errorf("%s: RefuseDevBuild(%s) = %v; want a refusal: %v", tt.name, tt.hubPath, err, tt.refused)
			continue
		}
		if tt.refused && (!strings.Contains(err.Error(), "way forward: run the installed lym") || !strings.Contains(err.Error(), "creel.sandbox_hubs")) {
			t.Errorf("%s: RefuseDevBuild(%s) = %v; want it to name the installed lym and creel.sandbox_hubs", tt.name, tt.hubPath, err)
		}
		if got := sandboxhub.DevBuildLeaves(tt.hubPath); got != tt.refused {
			t.Errorf("%s: DevBuildLeaves(%s) = %v; want %v", tt.name, tt.hubPath, got, tt.refused)
		}
	}
}
