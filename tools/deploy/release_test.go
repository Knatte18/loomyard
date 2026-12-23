// release_test.go covers the serial and refusal of a signed release and the starting of the hubs' farm listeners.
// The tests take every fact and the start as values, and spawn nothing.

package main

import (
	"cmp"
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/lymrelease"
)

// TestSignRelease holds that a release is signed above every known serial, and refused when none can be known.
// A HEAD that left the released commit is refused as a moved checkout, whatever lym is stamped with.
func TestSignRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	connected := func(serials ...uint64) []hubFarm {
		return []hubFarm{{held: true, record: farmlisten.State{Farms: []farmlisten.Farm{{ReleaseSerials: serials}}}}}
	}
	tests := []struct {
		name   string
		commit string
		// head is set only where HEAD left the commit.
		head          string
		builtRevision string
		releaseSerial uint64
		hubs          []hubFarm
		wantSerial    uint64
		wantRefusal   string
		wantMoved     bool
	}{
		{
			name: "EmptyDirectoryWithNoConnectedFarm", commit: "c0ffee", builtRevision: "c0ffee",
			hubs: []hubFarm{
				{held: true},
				{record: farmlisten.State{Farms: []farmlisten.Farm{{ReleaseSerials: []uint64{9000}}}}},
			},
			wantRefusal: "lym gate farm pair",
		},
		{
			name: "EmptyDirectorySignsAboveTheFarmsSerials", commit: "c0ffee", builtRevision: "c0ffee",
			hubs: connected(5000, 9000, 7000), wantSerial: 9001,
		},
		{
			name: "FarmNamingNoneSignsAtTheTime", commit: "c0ffee", builtRevision: "c0ffee",
			hubs: connected(), wantSerial: 1000,
		},
		{
			name: "HeldReleaseSignsAboveItsSerial", commit: "c0ffee", builtRevision: "c0ffee",
			releaseSerial: 7000, wantSerial: 7001,
		},
		{
			name: "LymStampedWithAnotherCommit", commit: "c0ffee", builtRevision: "deadbeef", releaseSerial: 7000,
			wantRefusal: "way forward: deploy again",
		},
		{name: "LymWithNoStamp", commit: "c0ffee", releaseSerial: 7000, wantRefusal: "-buildvcs=false"},
		{
			name: "HeadMovedAfterTheStamp", commit: "c0ffee", head: "deadbeef", builtRevision: "c0ffee", releaseSerial: 7000,
			wantRefusal: "from c0ffee to deadbeef", wantMoved: true,
		},
		{
			name: "HeadMovedBeforeTheStamp", commit: "c0ffee", head: "deadbeef", builtRevision: "deadbeef", releaseSerial: 7000,
			wantRefusal: "from c0ffee to deadbeef", wantMoved: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			signed, err := signRelease(releaseInput{
				key:           key,
				commit:        tt.commit,
				head:          cmp.Or(tt.head, tt.commit),
				builtRevision: tt.builtRevision,
				now:           time.Unix(0, 1000),
				platform:      "linux/amd64",
				releaseSerial: tt.releaseSerial,
				hubs:          tt.hubs,
			})
			if tt.wantRefusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) {
					t.Fatalf("signRelease() error = %v; want one naming %q", err, tt.wantRefusal)
				}
				if got := errors.Is(err, errCheckoutMoved); got != tt.wantMoved {
					t.Errorf("errors.Is(%v, errCheckoutMoved) = %t; want %t", err, got, tt.wantMoved)
				}
				return
			}
			if err != nil {
				t.Fatalf("signRelease() error: %v", err)
			}
			manifest, err := lymrelease.Verify(signed, key.Public().(ed25519.PublicKey), "linux/amd64")
			if err != nil {
				t.Fatalf("Verify() error: %v", err)
			}
			if manifest.Serial != tt.wantSerial {
				t.Errorf("signRelease() serial = %d; want %d", manifest.Serial, tt.wantSerial)
			}
		})
	}
}

// TestStartListeners holds that every hub is started in its prime and reported, past a refused start.
func TestStartListeners(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var dirs []string
	var out strings.Builder

	startListeners(&out, []hubFarm{{primeDir: "/a"}, {primeDir: "/b"}}, func(dir string, argv []string) (string, error) {
		dirs = append(dirs, dir)
		if want := []string{"gate", "farm", "replace-listener"}; !slices.Equal(argv, want) {
			t.Errorf("start argv = %q; want %q", argv, want)
		}
		if dir == "/a" {
			return "refused the start\n", errors.New("exit status 1")
		}
		return `{"listener":"end-and-start","ok":true}` + "\n", nil
	})

	if want := []string{"/a", "/b"}; !slices.Equal(dirs, want) {
		t.Errorf("startListeners() started in %q; want %q", dirs, want)
	}
	for _, want := range []string{"exit status 1: refused the start", "end-and-start"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("startListeners() printed %q; want it to hold %q", out.String(), want)
		}
	}
}
