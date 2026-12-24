// sshd_integration_linux_test.go holds the farm user's login to the machine's own key and its forced command.
// It runs a real sshd.

package farmserve_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// sshBound bounds one ssh run against the container.
const sshBound = time.Minute

// loginMachine returns the peer directories of a machine of its own that trusts the tests' release key.
func loginMachine(t *testing.T) peerengine.Dirs {
	t.Helper()
	keys := t.TempDir()
	release := lymrelease.Dirs{State: keys, Credential: filepath.Join(keys, netdirs.CredentialDirName)}
	netkit.OwnKey(t, lymrelease.Machine{Dirs: release}, netkit.Signer(1))
	return peerengine.Dirs{Release: release, State: t.TempDir()}
}

func TestTheFarmUsersLoginTakesTheMachinesOwnKeyAlone(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	farm := loginMachine(t)
	farm.PolicyFile = filepath.Join(t.TempDir(), "policy.json")
	// The peer setup script is written beside a lym to install,
	// and the test never runs the script.
	farm.Lym = "/unused/lym"
	join := peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: true}, FarmUser: true}
	if _, err := peerengine.Join(farm, join); err != nil {
		t.Fatal(err)
	}
	alpha := loginMachine(t)
	word, err := peerengine.BuildOffer(alpha, peerengine.OfferRequest{Machine: "alpha", Peer: testMachine, Mode: peerengine.ModeNone})
	if err != nil {
		t.Fatal(err)
	}
	farmkit.LinkPeer(t, farm, true, word)

	if _, err := peerengine.WriteRootSteps(farm, peerengine.RootSteps{Port: "2222", FarmUser: true}); err != nil {
		t.Fatal(err)
	}
	settings, keysCommand, loginScript := farmkit.SetupSSHD(t, farm)
	// The farm user's authorized keys stay empty: sshd asks the keys command, which sshd runs as the farm user.
	// The keys mode refuses to run as root, so every login below also holds that sshd runs it as that user.
	server := farmstart.StartSSHD(t, farmstart.SSHD{
		Settings:    settings,
		KeysCommand: keysCommand,
		Login:       loginScript,
		Files:       map[string]string{"policy.json": farm.PolicyFile},
		EntryFlags:  []string{"-test-root", "/tmp", "-test-policy", "/opt/lymnet-test/policy.json"},
	})
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	ownKey, stop := farm.FarmLoginKeyPath(), peerengine.EntryStop

	tests := []struct {
		name    string
		user    string
		key     string
		options []string
		word    string
		// wantCode is 255 where ssh itself refuses.
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"AWordOfTheEntryIsServed", netdirs.FarmUserName, ownKey, nil, stop, 0, "no farm server runs\n", ""},
		{"AShellCommandIsRefusedByTheEntry", netdirs.FarmUserName, ownKey, nil, "echo ran", 1, "", "is neither"},
		{"NoPortForwardIsGranted", netdirs.FarmUserName, ownKey,
			[]string{"-o", "ExitOnForwardFailure=yes", "-R", "localhost:42101:127.0.0.1:1"}, stop, 255, "", "forwarding failed"},
		{"ALinkedPeersKeyIsRefused", netdirs.FarmUserName, alpha.KeyPath(testMachine), nil, stop, 255, "", "Permission denied"},
		// Each of the drop-in's Match User block and the wrapper's user check refuses this login alone.
		{"TheKeyIsRefusedAsAnotherAccount", "nobody", ownKey, nil, stop, 255, "", "Permission denied"},
	}
	for _, tt := range tests {
		// One after the other, since each login may write the known hosts file.
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), sshBound)
			defer cancel()
			cmd := peerengine.FarmLoginCommand(ctx, farm, "2222", tt.word)
			// The container's loopback lies behind a proxy command,
			// and each row may name another key or account.
			cmd.Args[slices.Index(cmd.Args, "-i")+1] = tt.key
			destination := slices.Index(cmd.Args, "--") + 1
			cmd.Args[destination] = strings.Replace(cmd.Args[destination], netdirs.FarmUserName, tt.user, 1)
			options := append([]string{
				"-o", "ProxyCommand=" + server.ProxyCommand(), "-o", "UserKnownHostsFile=" + knownHosts,
			}, tt.options...)
			cmd.Args = slices.Insert(cmd.Args, 1, options...)
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr

			err := spawn.Run(cmd, "ssh")

			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				t.Fatal(err)
			}
			code := cmd.ProcessState.ExitCode()
			if code != tt.wantCode || stdout.String() != tt.wantStdout || !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("ssh = exit %d, stdout %q, stderr %q; want exit %d, stdout %q and stderr naming %q",
					code, stdout.String(), stderr.String(), tt.wantCode, tt.wantStdout, tt.wantStderr)
			}
		})
	}
}
