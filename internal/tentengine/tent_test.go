// tent_test.go pins which camp is a hub's, the command line of a start and what a camp inherits.
// It also pins which packs a gate's tent lacks.
// It runs no tenter.

package tentengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordedCamps and recordedUnreadCamp hold what `tenter camps --json` of tenter v1.5.0 printed on 2026-12-30.
// The entries are of one camp that `tenter up` started over a throwaway folder, with only the paths made neutral.
// They show it running, crashed after its daemon was killed, and unread after its camp.json was made unreadable.
// The tier6 flow of this package reads the real output.
const (
	recordedCamps = `[
  {
    "path": "/home/user/shop-LYMHUB",
    "state": "running",
    "tents": 0,
    "started": "2026-12-30T15:34:59Z",
    "policy": "/home/user/shop-LYMHUB/_tenter"
  },
  {
    "path": "/home/user/toys-LYMHUB",
    "state": "crashed",
    "tents": 0,
    "started": "2026-12-30T15:34:59Z",
    "policy": "/home/user/toys-LYMHUB/_tenter"
  }
]`
	recordedUnreadCamp = `[
  {
    "path": null,
    "state": null,
    "tents": 0,
    "started": null,
    "policy": null,
    "fault": "not all is known about a camp: /run/user/1000/tenter/0123456789ab/camp.json cannot be read: Permission denied (os error 13): end every tenter run of that camp, delete the folder /run/user/1000/tenter/0123456789ab, and run tenter up for that camp"
  }
]`
)

func TestTheStartOfATentIsBuiltFromWhatTenterLists(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// What `tenter camps --json` of tenter v1.7.0 printed on 2027-01-02, over a camp whose policy names a missing pack.
	laterCamps, err := os.ReadFile(filepath.Join("testdata", "camps-v1.7.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, camps, hub string
		want             campState
		wantErr          bool
	}{
		{name: "running", camps: recordedCamps, hub: "/home/user/shop-LYMHUB", want: campRunning},
		{name: "running, as tenter v1.7.0 lists it", camps: string(laterCamps), hub: "/home/user/shop-LYMHUB", want: campRunning},
		{name: "crashed", camps: recordedCamps, hub: "/home/user/toys-LYMHUB", want: campCrashed},
		{name: "the camp of the path a hub left is not used", camps: recordedCamps, hub: "/srv/shop-LYMHUB", want: campNone},
		{name: "no camps", camps: "[]", hub: "/home/user/shop-LYMHUB", want: campNone},
		{name: "a camp that may be the hub's does not read", camps: recordedUnreadCamp, hub: "/home/user/shop-LYMHUB", wantErr: true},
	} {
		var camps []camp
		if err := json.Unmarshal([]byte(tt.camps), &camps); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if _, state, err := findCamp(camps, tt.hub+"/"+policyDirName); state != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%s: findCamp() = %q, %v; want %q, error %v", tt.name, state, err, tt.want, tt.wantErr)
		}
	}

	// A running camp is renewed when its door is gone, and when tenter was replaced after the camp's last start.
	scratch, tenter := Geometry{ScratchDir: t.TempDir()}, filepath.Join(t.TempDir(), "tenter")
	install := func(content string) {
		t.Helper()
		if err := os.WriteFile(tenter, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	doorState := func(state campState) *string { return (*string)(&state) }
	install("one")
	for _, step := range []struct {
		name    string
		before  func()
		door    *string
		renewed bool
	}{
		{name: "a camp whose start lym did not see", before: func() {}},
		{name: "the same tenter", before: func() {}, door: doorState(campRunning)},
		{name: "a door that is gone", before: func() {}, door: doorState(campCrashed), renewed: true},
		{name: "another tenter", before: func() { install("second") }, renewed: true},
		{name: "a camp started with that tenter", before: func() { recordTenter(scratch, tenter) }},
	} {
		step.before()
		if got := needsRenewal(scratch, tenter, camp{Door: step.door}); got != step.renewed {
			t.Errorf("%s: needsRenewal() = %v; want %v", step.name, got, step.renewed)
		}
	}

	start := Start{Program: []string{"go", "test", "--write"}, Writable: []string{"/w/a", "/w/b"}, WithoutPacks: []string{"claude"}, Label: "ly:a-task:darn"}
	want := []string{"run", "--write", "/w/a", "--write", "/w/b", "--without", "claude", "--label", "ly:a-task:darn", "go", "test", "--write"}
	if got := runArguments(start); !slices.Equal(got, want) {
		t.Errorf("runArguments() = %q; want %q", got, want)
	}

	env := campEnv([]string{"HOME=/home/user", "LYM_STRAND_NAME=ly:orch", "TMUX=/tmp/s,1,0", "TMUX_PANE=%1", "CLAUDECODE=1", "TENTER_CONFIG_DIR=/x"})
	if want := []string{"HOME=/home/user"}; !slices.Equal(env, want) {
		t.Errorf("campEnv() = %q; want %q", env, want)
	}

	hub := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(hub, policyDirName, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(policyFileName, "path: ..\nwrite: [.]\npacks: [go, claude, dotnet, lym, deploy]\n")
	write("packs/go.yaml", "commands: [go]\n")
	write("packs/deploy.yaml", "outside:\n  deploy: /usr/bin/deploy\n")
	without, err := PacksNoGateGets(Geometry{HubPath: hub}, []string{"claude"})
	if want := []string{"claude", "lym", "deploy"}; err != nil || !slices.Equal(without, want) {
		t.Errorf("PacksNoGateGets() = %q, %v; want %q, nil", without, err, want)
	}
	write(policyFileName, "path: ..\npacks: [go]\noutside:\n  deploy: /usr/bin/deploy\n")
	if without, err := PacksNoGateGets(Geometry{HubPath: hub}, nil); err == nil {
		t.Errorf("PacksNoGateGets() of a policy with a door = %q, nil; want an error", without)
	}
	// Every tent has the default pack, so a door in it counts though the policy does not list it.
	write(policyFileName, "path: ..\npacks: [go]\n")
	write("packs/default.yaml", "outside:\n  deploy: /usr/bin/deploy\n")
	if without, err := PacksNoGateGets(Geometry{HubPath: hub}, nil); err == nil {
		t.Errorf("PacksNoGateGets() of a default pack with a door = %q, nil; want an error", without)
	}
}
