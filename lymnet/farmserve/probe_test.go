// probe_test.go runs the start probes over recorded machines.
// It also runs their readers over every recording of the files they read.

package farmserve_test

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestProbeMachine(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	recordings := farmkit.Probes(t)
	missingWSLConf := filepath.Join(t.TempDir(), "wsl.conf")
	missingWSLInterop := filepath.Join(t.TempDir(), "WSLInterop")
	presentWSLInterop := filepath.Join(t.TempDir(), "WSLInterop")
	if err := os.WriteFile(presentWSLInterop, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	// swapping are the probes of a native Linux machine with swap on, whose server lies in the cgroups below root.
	swapping := func(cgroups farmkit.Cgroups) farmserve.Probes {
		return farmserve.Probes{
			Swaps: recordings.NeveSwaps, Cgroup: cgroups.Listing, CgroupRoot: cgroups.Root, Mounts: recordings.NeveMounts,
			WSLConf: missingWSLConf, KernelRelease: recordings.NeveKernelRelease, WSLInterop: missingWSLInterop,
			EffectiveUID: os.Getuid,
		}
	}
	limited, unlimited := farmkit.WriteCgroups(t, "0", "cpu memory pids"), farmkit.WriteCgroups(t, "max", "cpu pids")
	ownUser := &farmserve.OwnUser{IDs: farmserve.SubordinateIDs{
		UIDs: []farmserve.IDRange{{First: 100000, Count: 1}}, GIDs: []farmserve.IDRange{{First: 100000, Count: 1}},
	}}
	const swapRefusal = "lists the swap /swapfile"
	tests := []struct {
		name        string
		probes      farmserve.Probes
		ownUser     *farmserve.OwnUser
		aheadOfUnit bool
		// want are parts of the refusal; wantAbsent are parts it must not hold.
		want, wantAbsent []string
	}{
		{name: "RootIsRefused", probes: farmserve.Probes{EffectiveUID: func() int { return 0 }},
			want: []string{"runs as root", netdirs.FarmUserName}},
		{name: "TheFarmUserIsNotRefusedAsRoot", probes: farmserve.Probes{EffectiveUID: func() int { return 1000 }},
			wantAbsent: []string{"runs as root"}},
		{
			name: "ANativeLinuxMachineWithSwapAndNoWSLSettingsIsRefusedForItsSwapAlone",
			probes: farmserve.Probes{
				Swaps: recordings.NeveSwaps, Mounts: recordings.NeveMounts, WSLConf: missingWSLConf,
				KernelRelease: recordings.NeveKernelRelease, WSLInterop: missingWSLInterop,
				EffectiveUID: func() int { return 1000 },
			},
			want: []string{
				"lists the swap /swapfile; way forward: run `sudo swapoff -a` and remove what turns each swap on at boot",
			},
			wantAbsent: []string{".wslconfig", "interop", "Windows drive", "kernel's release"},
		},
		{
			name: "AWSLDistributionWithSwapAndNoWSLSettingsIsRefusedForBoth",
			probes: farmserve.Probes{
				Swaps: recordings.NeveSwaps, Mounts: recordings.SeptimMounts, WSLConf: missingWSLConf,
				KernelRelease: recordings.SeptimKernelRelease, EffectiveUID: func() int { return 1000 },
			},
			want: []string{
				"lists the swap /swapfile; way forward: set swap=0 under [wsl2] in the Windows user's .wslconfig",
				"lacks [interop] enabled=false",
			},
			wantAbsent: []string{"swapoff", "Windows drive"},
		},
		{
			name: "AMachineWithTheWSLInteropFileIsWSLWhateverItsKernelsReleaseNames",
			probes: farmserve.Probes{
				Swaps: recordings.NoSwaps, Mounts: recordings.SeptimMounts, WSLConf: missingWSLConf,
				KernelRelease: recordings.NeveKernelRelease, WSLInterop: presentWSLInterop,
				EffectiveUID: func() int { return 1000 },
			},
			want: []string{"lacks [interop] enabled=false"},
		},
		{name: "AClosedPortThatAcceptsIsRefused",
			probes: farmserve.Probes{ClosedPort: listener.Addr().String(), EffectiveUID: func() int { return 1000 }},
			want:   []string{"was accepted"}},
		{name: "SwapThatACgroupAboveTheServersKeepsItOutOfPasses", probes: swapping(limited), ownUser: ownUser,
			wantAbsent: []string{swapRefusal}},
		{name: "SwapWithNoLimitIsRefusedInOwnUserModeNamingTheUnit", probes: swapping(unlimited), ownUser: ownUser,
			want: []string{swapRefusal, "run `lym peer start`", "sudo swapoff -a"}},
		{name: "SwapAheadOfAUnitPassesWithTheMemoryController", probes: swapping(limited), ownUser: ownUser, aheadOfUnit: true,
			wantAbsent: []string{swapRefusal}},
		{name: "SwapAheadOfAUnitIsRefusedWithoutTheMemoryController", probes: swapping(unlimited), ownUser: ownUser, aheadOfUnit: true,
			want: []string{swapRefusal, "names no memory controller", "sudo swapoff -a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The runner binary is unset, so the namespace probe fails in every row,
			// and each row tells its probes' part by the lines the refusal holds and lacks.
			err := farmserve.ProbeMachine(farmserve.Options{Probes: tt.probes, OwnUser: tt.ownUser, AheadOfUnit: tt.aheadOfUnit})
			if err == nil {
				t.Fatal("ProbeMachine() error = nil; want the namespace probe to fail")
			}
			for _, part := range tt.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("ProbeMachine() = %v; want it to name %q", err, part)
				}
			}
			for _, part := range tt.wantAbsent {
				if strings.Contains(err.Error(), part) {
					t.Errorf("ProbeMachine() = %v; want it not to name %q", err, part)
				}
			}
		})
	}
}

func TestProbeReaders(t *testing.T) {
	tiercheck.Require(t, 0)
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
		{
			"NevesKernelRelease",
			func() (any, error) { return farmserve.ReadKernelRelease(recordings.NeveKernelRelease) },
			"7.3.0-1007-oem",
		},
		{
			"SeptimsKernelRelease",
			func() (any, error) { return farmserve.ReadKernelRelease(recordings.SeptimKernelRelease) },
			"6.6.87.2-microsoft-standard-WSL2",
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
