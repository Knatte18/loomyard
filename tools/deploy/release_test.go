// release_test.go covers the serial and refusal of a signed release and the starting of the hubs' farm listeners.
// The tests take every fact and the start as values, and spawn nothing.

package main

import (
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
func TestSignRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	connected := func(serials ...uint64) []hubFarm {
		return []hubFarm{{held: true, record: farmlisten.State{Farms: []farmlisten.Farm{{ReleaseSerials: serials}}}}}
	}
	tests := []struct {
		name          string
		releaseSerial uint64
		hubs          []hubFarm
		wantSerial    uint64
		wantRefusal   string
	}{
		{
			name: "EmptyDirectoryWithNoConnectedFarm",
			hubs: []hubFarm{
				{held: true},
				{record: farmlisten.State{Farms: []farmlisten.Farm{{ReleaseSerials: []uint64{9000}}}}},
			},
			wantRefusal: "run any gate call in a hub whose farm is on",
		},
		{name: "EmptyDirectorySignsAboveTheFarmsSerials", hubs: connected(5000, 9000, 7000), wantSerial: 9001},
		{name: "FarmNamingNoneSignsAtTheTime", hubs: connected(), wantSerial: 1000},
		{name: "HeldReleaseSignsAboveItsSerial", releaseSerial: 7000, wantSerial: 7001},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			signed, err := signRelease(releaseInput{
				key:           key,
				commit:        "c0ffee",
				now:           time.Unix(0, 1000),
				platform:      "linux/amd64",
				releaseSerial: tt.releaseSerial,
				hubs:          tt.hubs,
			})
			if tt.wantRefusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) {
					t.Fatalf("signRelease() error = %v; want one naming %q", err, tt.wantRefusal)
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

func TestCheckStamp_RefusesALymNotStampedWithTheCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		revision    string
		wantRefusal string
	}{
		{"StampedWithTheCommit", "c0ffee", ""},
		{"StampedWithAnotherCommit", "deadbeef", "way forward: deploy again"},
		{"NoStamp", "", "-buildvcs=false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkStamp(tt.revision, "c0ffee")
			if tt.wantRefusal == "" && err != nil {
				t.Fatalf("checkStamp() error: %v", err)
			}
			if tt.wantRefusal != "" && (err == nil || !strings.Contains(err.Error(), tt.wantRefusal)) {
				t.Errorf("checkStamp() error = %v; want one naming %q", err, tt.wantRefusal)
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
