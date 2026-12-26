// ramroot_test.go covers how the farm's RAM root is sized from the memory, the slots and the size the operator set.
// It also covers the bound of the farm's disk root.

package peerengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// writeMemInfo writes content as a file in the form of /proc/meminfo and returns its path.
func writeMemInfo(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meminfo")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRAMRootSizing(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("DefaultSlotsAndDiskBound", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct{ threads, want int }{{1, 1}, {8, 1}, {16, 2}, {24, 3}, {32, 4}} {
			if got := peerengine.DefaultSlots(tt.threads); got != tt.want {
				t.Errorf("DefaultSlots(%d) = %d; want %d", tt.threads, got, tt.want)
			}
		}
		// The default bound on a large disk, half of a small one, and a set bound in place of both.
		for _, tt := range []struct{ setMB, availableMB, want int64 }{
			{0, 900000, 204800}, {0, 100000, 50000}, {300000, 100000, 300000},
		} {
			if got := (peerengine.DiskRootSettings{SetBoundMB: tt.setMB}).BoundMB(tt.availableMB); got != tt.want {
				t.Errorf("BoundMB(%d) with %d set = %d; want %d", tt.availableMB, tt.setMB, got, tt.want)
			}
		}
	})

	t.Run("SizeAndNeed", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                string
			memoryMB            int64
			slots               int
			overrideMB, wantMB  int64
			wantNeedOfLeastRoot int64
		}{
			// 65536 less 12 slots of 2048 and 4096 for the machine.
			{"ALargeMachineTakesWhatTheSlotsLeave", 65536, 12, 0, 36864, 45056},
			{"ASmallMachineKeepsTheLeastSize", 32768, 12, 0, 16384, 45056},
			{"ASetSizeStands", 65536, 12, 20000, 20000, 45056},
			{"ASetSizeUnderTheLeastTakesTheLeast", 65536, 12, 8192, 16384, 45056},
			{"OneSlot", 49152, 1, 0, 43008, 22528},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := peerengine.RAMRootMB(tt.memoryMB, tt.slots, tt.overrideMB); got != tt.wantMB {
					t.Errorf("RAMRootMB(%d, %d, %d) = %d; want %d", tt.memoryMB, tt.slots, tt.overrideMB, got, tt.wantMB)
				}
				if got := peerengine.MemoryNeedMB(peerengine.FarmRAMRootLeastMB, tt.slots); got != tt.wantNeedOfLeastRoot {
					t.Errorf("MemoryNeedMB(%d, %d) = %d; want %d", peerengine.FarmRAMRootLeastMB, tt.slots, got, tt.wantNeedOfLeastRoot)
				}
			})
		}
	})

	t.Run("MachineMemory", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			content string
			want    int64
			// wantErr is what the error holds, "" for none.
			wantErr string
		}{
			{"TheMemTotalLineInMB", "MemTotal:       65863212 kB\nMemFree:        1000 kB\n", 64319, ""},
			{"NoMemTotalLine", "MemFree:        1000 kB\n", 0, "holds no MemTotal line"},
			{"AMemTotalThatIsNoNumber", "MemTotal:       lots kB\n", 0, "is no number"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := peerengine.MachineMemoryMB(writeMemInfo(t, tt.content))
				if got != tt.want || (tt.wantErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("MachineMemoryMB() = %d, %v; want %d and an error holding %q", got, err, tt.want, tt.wantErr)
				}
			})
		}
	})

	t.Run("ASetSizeIsRecordedAndDropped", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		// 48 GB.
		dirs.MemInfo = writeMemInfo(t, "MemTotal:       50331648 kB\n")
		// Two peers share the recorded pool of 6, which sizes the root: 49152 less 12288 and 4096.
		// The 32 threads would size it beside 4 slots while no pool is set.
		const threads = 32
		farmkit.LinkPeer(t, dirs, true, peerWord(t, "alpha"))
		farmkit.LinkPeer(t, dirs, true, peerWord(t, "beta"))
		if _, _, _, err := peerengine.SetSlots(dirs, 6, false); err != nil {
			t.Fatalf("SetSlots(6) failed: %v", err)
		}
		for _, step := range []struct {
			setMB int64
			want  peerengine.RAMRootSize
		}{
			{40000, peerengine.RAMRootSize{MB: 40000, MemoryMB: 49152, Slots: 6, OverrideMB: 40000}},
			{0, peerengine.RAMRootSize{MB: 32768, MemoryMB: 49152, Slots: 6}},
		} {
			record, err := peerengine.SetRAMRoot(dirs, step.setMB)
			if err != nil {
				t.Fatalf("SetRAMRoot(%d) failed: %v", step.setMB, err)
			}
			read, err := peerengine.ReadRecord(dirs)
			if err != nil {
				t.Fatalf("ReadRecord() failed: %v", err)
			}
			if read.RAMRootMB != step.setMB || record.RAMRootMB != step.setMB {
				t.Errorf("after SetRAMRoot(%d) the record holds %d and returned %d; want %d", step.setMB, read.RAMRootMB, record.RAMRootMB, step.setMB)
			}
			got, err := peerengine.SizeRAMRoot(dirs, read, threads)
			if err != nil || got != step.want {
				t.Errorf("SizeRAMRoot() after SetRAMRoot(%d) = %+v, %v; want %+v", step.setMB, got, err, step.want)
			}
		}
	})
}
