// probe_test.go runs the readers of the start probes over every recording of the files they read.

package farmserve_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProbeMachineRefusesRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		uid         int
		wantRefusal bool
	}{
		{"RootIsRefused", 0, true},
		{"TheFarmUserIsNotRefusedAsRoot", 1000, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Every other probe fails on these empty options, so only the refusal's own text tells the root probe's part.
			err := farmserve.ProbeMachine(farmserve.Options{Probes: farmserve.Probes{EffectiveUID: func() int { return tt.uid }}})
			if err == nil {
				t.Fatal("ProbeMachine() error = nil; want the other probes to fail")
			}
			refused := strings.Contains(err.Error(), "runs as root") && strings.Contains(err.Error(), lymdirs.FarmUserName)
			if refused != tt.wantRefusal {
				t.Errorf("ProbeMachine() with uid %d refused as root = %v; want %v\n%v", tt.uid, refused, tt.wantRefusal, err)
			}
		})
	}
}

func TestProbeReaders(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	recordings := farmkit.Probes(t)
	tests := []struct {
		name string
		read func() (any, error)
		want any
	}{
		{
			"NevesSwapTableListsItsSwapFile",
			func() (any, error) { return farmserve.ReadSwaps(recordings.NeveSwaps) },
			[]string{"/swapfile"},
		},
		{
			"AHeaderAloneListsNoSwap",
			func() (any, error) { return farmserve.ReadSwaps(recordings.NoSwaps) },
			[]string(nil),
		},
		{
			"SeptimsDriversMountIs9pWithNoDrive",
			func() (any, error) { return farmserve.ReadMounts(recordings.SeptimMounts) },
			[]farmserve.Mount{{
				Source: "drivers", Target: "/usr/lib/wsl/drivers", Type: "9p",
				Options: []string{
					"ro", "nosuid", "nodev", "noatime", "aname=drivers;fmask=222;dmask=222", "cache=5", "access=client",
					"msize=65536", "trans=fd", "rfd=8", "wfd=8",
				},
			}},
		},
		{
			"SeptimsWSLSettingsTurnInteropOff",
			func() (any, error) { return farmserve.ReadWSLConf(recordings.SeptimWSLConf) },
			map[string]string{
				"boot.systemd": "true", "user.default": "henri", "automount.enabled": "false",
				"interop.enabled": "false", "interop.appendwindowspath": "false",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.read()
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("read = %#v, %v; want %#v", got, err, tt.want)
			}
		})
	}

	t.Run("NevesMountTableKeepsEveryLine", func(t *testing.T) {
		t.Parallel()
		got, err := farmserve.ReadMounts(recordings.NeveMounts)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 48 {
			t.Fatalf("ReadMounts() = %d mounts; want 48", len(got))
		}
		want := map[int]farmserve.Mount{
			5:  {Source: "/dev/nvme0n1p2", Target: "/", Type: "ext4", Options: []string{"rw", "relatime"}},
			46: {Source: "/dev/loop22", Target: "/snap/code/282", Type: "squashfs", Options: []string{"ro", "nodev", "relatime", "errors=continue", "threads=single"}},
		}
		for index, mount := range want {
			if !reflect.DeepEqual(got[index], mount) {
				t.Errorf("ReadMounts()[%d] = %#v; want %#v", index, got[index], mount)
			}
		}
	})
}
