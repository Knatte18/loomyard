// hostgate_integration_test.go covers the host a remote git command reaches over a real repository's remotes,
// and the refusal of a remote call whose host wait outlasts the limit the process installed.

package gitexec_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep reads the remote URLs git itself applies, push URL and rewrites included, which no stand-in reproduces
func TestRemoteHost(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "https://github.com/o/r.git"},
		{"remote", "add", "mirror", "https://gitlab.com/o/r.git"},
		{"remote", "set-url", "--push", "mirror", "https://push.example.org/o/r.git"},
	} {
		if _, err := gitexec.Run(args, repo); err != nil {
			t.Fatalf("Run(%v) = %v; want nil", args, err)
		}
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"PushToANamedRemote", []string{"push", "origin", "main"}, "github.com"},
		{"ABareFetchReachesOrigin", []string{"fetch"}, "github.com"},
		{"APushReadsThePushURL", []string{"push", "mirror", "main"}, "push.example.org"},
		{"AFetchReadsTheFetchURL", []string{"fetch", "mirror"}, "gitlab.com"},
		{"PushWithSetUpstreamTakesNoValue", []string{"push", "-u", "origin", "b"}, "github.com"},
		{"CloneSkipsItsValueOptionsAndTheSeparator", []string{"clone", "--depth", "1", "--", "https://example.org/x/y", "dest"}, "example.org"},
		{"CloneTakesAValueAfterU", []string{"clone", "-u", "git-upload-pack", "https://example.net/x", "dest"}, "example.net"},
		{"LsRemoteSkipsItsFlags", []string{"ls-remote", "--heads", "https://example.com/a"}, "example.com"},
		{"ALocalPathReachesNoHost", []string{"fetch", "/srv/repo.git"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gitexec.RemoteHostForTest(tt.args, repo); got != tt.want {
				t.Errorf("RemoteHostForTest(%v) = %q; want %q", tt.args, got, tt.want)
			}
		})
	}
}

// TestRunGit_ACallWhoseHostWaitOutlastsTheLimitRunsNoGit sets process-global state.
// Neither it nor its rows are parallel.
//
//testtiming:keep drives the real remote exec core to its refusal before any git runs, which no unit of the gate reaches
func TestRunGit_ACallWhoseHostWaitOutlastsTheLimitRunsNoGit(t *testing.T) {
	tiergate.Require(t, 1)
	tests := []struct {
		name string
		// bound installs the call's limit and returns its removal.
		bound func() (remove func())
	}{
		{name: "AnInstalledLimitBelowTheWait", bound: func() func() {
			gitexec.SetHostWaitLimit(func() time.Duration { return time.Minute })
			return func() { gitexec.SetHostWaitLimit(nil) }
		}},
		{name: "AHoldUnderALockOthersQueueOn", bound: gitexec.HoldHostWaitsUnslept},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := hostEpoch
			gate := hostwait.Gate{
				Dir: t.TempDir(),
				Now: func() time.Time { return now },
				Sleep: func(d time.Duration) {
					t.Error("the call slept out a wait past its limit")
					now = now.Add(d)
				},
			}
			if err := gate.NoteNetworkFailure(testHost, hostEpoch); err != nil {
				t.Fatalf("NoteNetworkFailure() = %v; want nil", err)
			}
			gitexec.SetHostGateForTest(t, gate)
			probes := 0
			gitexec.SetHostProbeForTest(t, func(string, string) bool {
				probes++
				return false
			})
			t.Cleanup(tt.bound())

			_, _, exitCode, err := gitexec.RunGit([]string{"ls-remote", "https://github.com/o/r.git"}, t.TempDir())

			var gitErr *gitexec.GitError
			if !errors.As(err, &gitErr) || gitErr.Timeout != 2*time.Minute || exitCode != -1 {
				t.Fatalf("RunGit() = exit %d, %v; want exit -1 and a *GitError whose Timeout is the wait still to run, 2m", exitCode, err)
			}
			if !gitexec.IsTransportFailure(err) {
				t.Errorf("IsTransportFailure(%v) = false; want true, so a caller keeps the work owed", err)
			}
			if probes != 1 {
				t.Errorf("RunGit() probed the host %d times; want 1, before the refusal", probes)
			}
			checker := hostwait.Gate{
				Dir:   gate.Dir,
				Now:   func() time.Time { return now },
				Sleep: func(d time.Duration) { now = now.Add(d) },
			}
			if waited, _, err := checker.Wait(testHost, nil, nil); err != nil || waited != 2*time.Minute {
				t.Errorf("Wait() after the refusal = %v, %v; want 2m, nil, since a refusal to wait lengthens nothing", waited, err)
			}
		})
	}
}
