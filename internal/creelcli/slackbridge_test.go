// slackbridge_test.go pins which orchs the machine bridge lets post to another machine, over a peer link or Slack.
// It pins the refusal of each other orch, with the Slack and peer-link steps it names.
// It also pins which senders the bridge lets post to the hub's relay program, with whether the relay runs.

package creelcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

func TestSlackBridge_RelayPostReady(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		sender string
		// buttonOrch is the orch whose slack button is on, none when empty.
		buttonOrch string
		// relayLive is whether the relay runs during the row.
		relayLive bool
		wantLive  bool
		wantErr   string
	}{
		{"AnOrchWithItsButtonOnWhileTheRelayRunsIsLive", "ly:orch", "ly:orch", true, true, ""},
		{"AnOrchWithItsButtonOnWhileTheRelayIsDownIsNotLive", "ly:orch", "ly:orch", false, false, ""},
		{"AnOrchThreadCountsAsTheOrchOfItsBeam", "ly:pay:orch-2", "ly:pay:orch", true, true, ""},
		{"AnOrchWhoseButtonIsOffIsRefusedNamingTheStatusBar", "ly:orch", "", true, false, "press the button on its status bar"},
		{"APairsOrchIsRefusedNamingTheHubsOrch", "ly:zz:orch", "ly:zz:orch", true, false, "ask the hub's orch or a beam's orch to post it"},
		{"AStrandThatIsNoOrchIsRefusedNamingItsOrch", "ly:pay:driver", "ly:pay:orch", true, false, "ask your orch to post it"},
		{"AnExternalSenderIsRefusedNamingItsOrch", "ly:EXTERNAL", "ly:orch", true, false, "ask your orch to post it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			geom := slackengine.Geometry{
				Shortname:      "ly",
				ForwardingPath: filepath.Join(dir, "forwarding.json"),
				LockPath:       filepath.Join(dir, "relay.lock"),
			}
			if tt.buttonOrch != "" {
				if _, err := slackengine.WriteForwarding(geom.ForwardingPath, tt.buttonOrch, true, time.Unix(0, 0)); err != nil {
					t.Fatalf("WriteForwarding() = %v", err)
				}
			}
			if tt.relayLive {
				held, acquired, err := lock.TryAcquireWriteLock(geom.LockPath)
				if err != nil || !acquired {
					t.Fatalf("TryAcquireWriteLock(%s) = %v, %v; want the relay's lock held", geom.LockPath, acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
			}
			bridge := &slackBridge{
				geometry: func() (slackengine.Geometry, error) { return geom, nil },
				beams:    func() ([]string, error) { return []string{"pay"}, nil },
			}

			live, err := bridge.RelayPostReady(tt.sender)

			if tt.wantErr == "" {
				if err != nil || live != tt.wantLive {
					t.Errorf("RelayPostReady(%q) = %v, %v; want %v, nil", tt.sender, live, err, tt.wantLive)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("RelayPostReady(%q) = %v, %v; want an error containing %q", tt.sender, live, err, tt.wantErr)
			}
		})
	}

	t.Run("AFailedReadIsRefusedWithAWayForward", func(t *testing.T) {
		t.Parallel()
		failure := errors.New("no geometry")
		bridge := &slackBridge{geometry: func() (slackengine.Geometry, error) { return slackengine.Geometry{}, failure }}

		live, err := bridge.RelayPostReady("ly:orch")

		if live || !errors.Is(err, failure) || !strings.Contains(err.Error(), "way forward: run lym slack status") {
			t.Errorf("RelayPostReady() = %v, %v; want not live and an error wrapping the geometry's with a way forward", live, err)
		}
	})
}

func TestSlackBridge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		short = "ly"
		// receiver is the machine every row posts to.
		receiver = "osl"
	)
	linked := &peerservice.Meeting{Machine: receiver, Linked: true, Mail: true}
	slackReady := slackSetup{buttonOn: true, appToken: "xapp-1", setup: true}
	tests := []struct {
		name  string
		orch  string
		beams []string
		slack slackSetup
		// meeting is the one meeting the row records, none when nil.
		meeting *peerservice.Meeting
		// unreadable is whether the row's meeting record cannot be read.
		unreadable bool
		// lookupErr is what the lookup of the hub's shortname fails with, nil when it finds the hub.
		lookupErr error
		wantErr   []string
		// forbid is a phrase the refusal must not hold, none when empty.
		forbid string
	}{
		{name: "PrimeOrchWithButtonTokensAndSetupIsReady", orch: "ly:orch", slack: slackReady},
		{name: "BeamOrchWithButtonTokensAndSetupIsReady", orch: "ly:pay:orch", beams: []string{"pay"}, slack: slackReady},
		{
			name: "PairsOrchIsRefusedNamingTheHubsOrchAndNoSlackButton", orch: "ly:zz:orch", beams: []string{"pay"}, slack: slackReady,
			wantErr: []string{"ask the hub's orch or a beam's orch to post it"}, forbid: "slack button",
		},
		{
			name: "ButtonOffWithNoMeetingIsRefusedNamingTheStatusBarAndPeerJoin", orch: "ly:orch",
			slack:   slackSetup{appToken: "xapp-1", setup: true},
			wantErr: []string{"press the button on its status bar", "`lym peer join` on this machine and on osl", "`lym peer list`"},
		},
		{
			name: "MissingAppTokenIsRefusedNamingLogin", orch: "ly:orch", slack: slackSetup{buttonOn: true, setup: true},
			wantErr: []string{"lym slack login"},
		},
		{
			name: "MissingSetupIsRefusedNamingSetup", orch: "ly:orch", slack: slackSetup{buttonOn: true, appToken: "xapp-1"},
			wantErr: []string{"lym slack setup --operator <user-id>"},
		},
		{name: "ALinkCarryingMailToTheMachineIsReadyWithNoSlackAndTheButtonOff", orch: "ly:orch", meeting: linked},
		{name: "ALinkCarryingMailLetsABeamOrchPostWithoutSlack", orch: "ly:pay:orch", beams: []string{"pay"}, meeting: linked},
		{
			name: "ALinkCarryingMailLetsNoPairsOrchPost", orch: "ly:zz:orch", meeting: linked,
			wantErr: []string{"ask the hub's orch or a beam's orch to post it"}, forbid: "slack button",
		},
		{
			name: "ALinkTakingNoMailIsRefusedNamingTheLymUpdate", orch: "ly:orch",
			meeting: &peerservice.Meeting{Machine: receiver, Linked: true},
			wantErr: []string{"press the button on its status bar", "update lym on both machines", "runs `lym peer start`"},
		},
		{
			name: "ALinkCarryingMailToAnotherMachineOnlyIsRefusedNamingPeerJoin", orch: "ly:orch",
			meeting: &peerservice.Meeting{Machine: "sto", Linked: true, Mail: true},
			wantErr: []string{"press the button on its status bar", "`lym peer join` on this machine and on osl"},
		},
		{
			name: "AMeetingNotLinkedIsRefusedNamingThePeerStarts", orch: "ly:orch",
			meeting: &peerservice.Meeting{Machine: receiver},
			wantErr: []string{"press the button on its status bar", "`lym peer start` there", "`lym peer list` then shows"},
		},
		{
			name: "AMeetingWithACauseIsRefusedNamingIt", orch: "ly:orch",
			meeting: &peerservice.Meeting{Machine: receiver, Cause: peerservice.CauseBlocked},
			wantErr: []string{"press the button on its status bar", "no link to osl stands (blocked on this machine)", "run `lym peer list`"},
		},
		{
			name: "AnUnreadableMeetingRecordIsRefusedNamingItsError", orch: "ly:orch", unreadable: true,
			wantErr: []string{"press the button on its status bar", "the peer link's meeting record does not read: peerservice: read the meetings"},
		},
		{
			name: "AHubThatSharesItsShortnameIsRefusedWithTheLookupsRefusal", orch: "ly:orch", slack: slackReady, meeting: linked,
			lookupErr: fmt.Errorf("two hubs read ly: %w", hubregistry.ErrSharedShortname), wantErr: []string{"two hubs read ly"},
		},
		{
			name: "ALookupThatFailsForAnotherCauseStopsNoPost", orch: "ly:orch", slack: slackReady,
			lookupErr: errors.New("the record does not read"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			geom := slackengine.Geometry{
				Shortname:      short,
				TokenPath:      filepath.Join(dir, "slack.json"),
				SetupPath:      filepath.Join(dir, "setup.json"),
				ForwardingPath: filepath.Join(dir, "forwarding.json"),
			}
			if tt.slack.appToken != "" || tt.slack.setup {
				if err := slackengine.WriteCredentials(geom.TokenPath, slackengine.Credentials{BotToken: "xoxb-1", AppToken: tt.slack.appToken, AppID: "A1"}); err != nil {
					t.Fatalf("WriteCredentials() = %v", err)
				}
			}
			if tt.slack.setup {
				if err := slackengine.WriteSetup(geom.SetupPath, slackengine.Setup{OperatorID: "U1"}); err != nil {
					t.Fatalf("WriteSetup() = %v", err)
				}
			}
			if _, err := slackengine.WriteForwarding(geom.ForwardingPath, tt.orch, tt.slack.buttonOn, time.Unix(0, 0)); err != nil {
				t.Fatalf("WriteForwarding() = %v", err)
			}
			peerDirs := peerengine.UserDirs(t.TempDir())
			if tt.meeting != nil {
				if err := peerservice.RecordMeeting(peerDirs, *tt.meeting); err != nil {
					t.Fatalf("RecordMeeting() = %v", err)
				}
			}
			if tt.unreadable {
				// A directory where the record file belongs makes its read fail.
				record := filepath.Join(peerDirs.State, netdirs.PeersDirName, netdirs.PeerServiceStateName)
				if err := os.MkdirAll(record, 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v", record, err)
				}
			}
			bridge := &slackBridge{
				geometry:  func() (slackengine.Geometry, error) { return geom, nil },
				beams:     func() ([]string, error) { return tt.beams, nil },
				names:     func() (string, []string, error) { return "neve", []string{"old"}, nil },
				peerDirs:  func() (peerengine.Dirs, error) { return peerDirs, nil },
				hubPathOf: func(string) (string, error) { return dir, tt.lookupErr },
			}

			err := bridge.SendReady(tt.orch, receiver)
			if len(tt.wantErr) == 0 && err != nil {
				t.Errorf("SendReady(%q, %q) = %v; want nil", tt.orch, receiver, err)
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("SendReady(%q, %q) = %v; want an error containing %q", tt.orch, receiver, err, want)
				}
			}
			if tt.forbid != "" && err != nil && strings.Contains(err.Error(), tt.forbid) {
				t.Errorf("SendReady(%q, %q) = %v; want an error without %q", tt.orch, receiver, err, tt.forbid)
			}
			if current, former, err := bridge.Names(); err != nil || current != "neve" || len(former) != 1 || former[0] != "old" {
				t.Errorf("Names() = %q, %v, %v; want neve with the former name old", current, former, err)
			}
		})
	}

	t.Run("AFailedGeometryReadIsReturnedAsItIs", func(t *testing.T) {
		t.Parallel()
		failure := errors.New("no geometry")
		bridge := &slackBridge{geometry: func() (slackengine.Geometry, error) { return slackengine.Geometry{}, failure }}
		if err := bridge.SendReady("ly:orch", receiver); !errors.Is(err, failure) {
			t.Errorf("SendReady() = %v; want the geometry's own error", err)
		}
	})
}

// slackSetup is what one row holds of Slack.
// It holds the orch's button, the machine's app token and the hub's setup.
// The zero value is a machine with no Slack at all.
type slackSetup struct {
	buttonOn bool
	appToken string
	setup    bool
}
