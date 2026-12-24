// sshd_integration_linux_test.go holds a peer's SSH login to its forced command under a real sshd.

package farmserve_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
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

// loginWord returns what the machine name of dirs says of itself to the farm.
// It makes the machine's key for the farm.
func loginWord(t *testing.T, dirs peerengine.Dirs, name string) peerengine.Offer {
	t.Helper()
	word, err := peerengine.BuildOffer(dirs, peerengine.OfferRequest{Machine: name, Peer: testMachine, Mode: peerengine.ModeNone})
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func TestAPeersLoginIsHeldToItsForcedCommand(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	farm := loginMachine(t)
	farm.PolicyFile = filepath.Join(t.TempDir(), "policy.json")
	// The peer setup script is written beside a lym to install, and the test never runs the script.
	farm.Lym = "/unused/lym"
	join := peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: true}, FarmUser: true}
	if _, err := peerengine.Join(farm, join); err != nil {
		t.Fatal(err)
	}
	alpha := loginMachine(t)
	farmkit.LinkPeer(t, farm, true, loginWord(t, alpha, "alpha"))
	stranger := loginMachine(t)
	loginWord(t, stranger, "stranger")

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
		Files:       map[string]string{"policy.json": farm.PolicyFile, "dpkg-status": "testdata/dpkg/neve-status"},
		EntryFlags: []string{
			"-test-root", "/tmp", "-test-policy", "/opt/lymnet-test/policy.json", "-test-dpkg-status", "/opt/lymnet-test/dpkg-status",
		},
	})
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	packages := []string{peerengine.EntryPackages, "gcc", "jq"}

	tests := []struct {
		name    string
		user    string
		machine peerengine.Dirs
		options []string
		words   []string
		// wantCode is 255 where ssh itself refuses.
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"AWordOfTheEntryIsServed", netdirs.FarmUserName, alpha, nil, packages, 0, "jq\n", ""},
		{"AShellCommandIsRefusedByTheEntry", netdirs.FarmUserName, alpha, nil, []string{"echo", "ran"}, 1, "", "is neither"},
		{"NoPortForwardIsGranted", netdirs.FarmUserName, alpha,
			[]string{"-o", "ExitOnForwardFailure=yes", "-R", "localhost:42101:127.0.0.1:1"}, packages, 255, "", "forwarding failed"},
		{"AKeyThePolicyDoesNotNameIsRefused", netdirs.FarmUserName, stranger, nil, packages, 255, "", "Permission denied"},
		// Each of the drop-in's Match User block and the wrapper's user check refuses this login alone.
		{"TheLinkedKeyIsRefusedAsAnotherAccount", "nobody", alpha, nil, packages, 255, "", "Permission denied"},
	}
	for _, tt := range tests {
		// One after the other, since each login may write the known hosts file.
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), sshBound)
			defer cancel()
			options := append([]string{
				"-F", "none", "-o", "ProxyCommand=" + server.ProxyCommand(), "-o", "UserKnownHostsFile=" + knownHosts,
			}, tt.options...)
			cmd := peerengine.SSHCommand(ctx, tt.machine.KeyPath(testMachine), "ssh://"+tt.user+"@farm.test:2222", options, tt.words...)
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
