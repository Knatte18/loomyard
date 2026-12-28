// set_test.go covers `lym machine name <name>` over fake hubs.
// It checks the refusals, the machine file written and the sweep requests sent.

package machinecli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	hubA = "/hubs/a"
	hubB = "/hubs/b"
)

// fakeHubs stands in for the hub seams of deps, keyed by board directory.
// It records each registration and owner write request and answers what its fields hold.
// A hub it holds nothing for gets the zero value.
// registry is the machine record's list of hubs, and machines is each hub's board registry.
type fakeHubs struct {
	mu          sync.Mutex
	registry    []string
	registryErr error
	// onHubs runs when the hubs are listed, which is after the machine file's read; nil runs nothing.
	onHubs func()
	// cwd is the hub the cwdHub seam answers, none when empty.
	cwd         string
	skip        map[string]fabriclayout.BoltSkip
	pullErr     map[string]error
	unpushedErr map[string]error
	ahead       map[string]bool
	owners      map[string]boardengine.Owners
	machines    map[string]boardengine.Registry
	readErr     map[string]error
	writeErr    map[string]error
	write       map[string]boardengine.OwnerWrite
	requests    map[string][]boardengine.OwnerRequest
	// registerErr fails a hub's registration,
	// and registered is whether a hub's registration writes.
	registerErr   map[string]error
	registered    map[string]bool
	registrations map[string][]boardengine.Registration
	// references and referencesErr answer a hub's references seam, keyed by hub path.
	references    map[string][]formerReference
	referencesErr map[string]error
}

// freshID is the id the fake draws for a machine file with none or a copied one.
const freshID = "fresh-id"

// newFakeHubs returns a fakeHubs whose machine record lists registry.
func newFakeHubs(registry ...string) *fakeHubs {
	return &fakeHubs{
		registry:    registry,
		skip:        map[string]fabriclayout.BoltSkip{},
		pullErr:     map[string]error{},
		unpushedErr: map[string]error{},
		ahead:       map[string]bool{},
		owners:      map[string]boardengine.Owners{},
		machines:    map[string]boardengine.Registry{},
		readErr:     map[string]error{},
		writeErr:    map[string]error{},
		write:       map[string]boardengine.OwnerWrite{},
		requests:    map[string][]boardengine.OwnerRequest{},

		registerErr:   map[string]error{},
		registered:    map[string]bool{},
		registrations: map[string][]boardengine.Registration{},
		references:    map[string][]formerReference{},
		referencesErr: map[string]error{},
	}
}

// registrationsFor returns the registrations the hub received.
func (f *fakeHubs) registrationsFor(hub string) []boardengine.Registration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.registrations[f.board(hub)]
}

// registrationTotal returns how many registrations every hub received.
func (f *fakeHubs) registrationTotal() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, registrations := range f.registrations {
		total += len(registrations)
	}
	return total
}

// board returns the board directory the seams are keyed by for hub.
func (f *fakeHubs) board(hub string) string {
	return fabriclayout.BoardDir(hub)
}

// requestsFor returns the owner write requests the hub received.
func (f *fakeHubs) requestsFor(hub string) []boardengine.OwnerRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[f.board(hub)]
}

// requestTotal returns how many owner write requests every hub received.
func (f *fakeHubs) requestTotal() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, requests := range f.requests {
		total += len(requests)
	}
	return total
}

// attach returns d with its hub seams answered by f.
func (f *fakeHubs) attach(d deps) deps {
	d.hubs = func() ([]string, error) {
		if f.onHubs != nil {
			f.onHubs()
		}
		return f.registry, f.registryErr
	}
	d.cwdHub = func(string) (string, bool) { return f.cwd, f.cwd != "" }
	d.pull = func(boardDir string) (fabriclayout.BoltSkip, string, error) {
		return f.skip[boardDir], "skip detail", f.pullErr[boardDir]
	}
	d.unpushed = func(boardDir string) (bool, error) { return f.ahead[boardDir], f.unpushedErr[boardDir] }
	d.readOwners = func(boardDir string) (boardengine.Owners, error) {
		owners := f.owners[boardDir]
		owners.Registry = f.machines[boardDir]
		return owners, f.readErr[boardDir]
	}
	d.setOwners = func(boardDir string, req boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests[boardDir] = append(f.requests[boardDir], req)
		return f.write[boardDir], f.writeErr[boardDir]
	}
	d.register = func(boardDir string, reg boardengine.Registration) (bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.registrations[boardDir] = append(f.registrations[boardDir], reg)
		return f.registered[boardDir], f.registerErr[boardDir]
	}
	d.newID = func() (string, error) { return freshID, nil }
	d.references = func(hub, _ string) ([]formerReference, error) { return f.references[hub], f.referencesErr[hub] }
	return d
}

// seams is the machine file and hostname side of a deps a test builds.
type seams struct {
	// path is the machine file's path;
	// the locate seam resolves no directory when noDirectory is set.
	path        string
	noDirectory bool
	locateErr   error
	host        string
	hostErr     bool
}

// deps returns the deps over s and f.
func (s seams) deps(f *fakeHubs) deps {
	d := deps{
		locate: func() (string, string, bool, error) {
			if s.locateErr != nil {
				return "", "", false, s.locateErr
			}
			if s.noDirectory {
				return "", "", false, nil
			}
			return s.path, s.path + ".lock", true, nil
		},
		hostName: func() (string, error) {
			if s.hostErr {
				return "", errors.New("hostname unreadable")
			}
			return s.host, nil
		},
	}
	return f.attach(d)
}

// machineFileAt writes content to a new machine file under a temporary directory and returns its path.
// Empty content writes no file,
// and dirAtPath makes the path a directory.
func machineFileAt(t *testing.T, content string, dirAtPath bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "machine.json")
	switch {
	case dirAtPath:
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	case content != "":
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return path
}

// machineOf returns the `machine` object of an envelope.
func machineOf(t *testing.T, envelope map[string]any) map[string]any {
	t.Helper()
	machine, ok := envelope["machine"].(map[string]any)
	if !ok {
		t.Fatalf("envelope %v carries no machine object", envelope)
	}
	return machine
}

// hubOutcomes returns the per-hub outcomes of an envelope's machine object.
func hubOutcomes(t *testing.T, envelope map[string]any) []map[string]any {
	t.Helper()
	var outcomes []map[string]any
	for _, raw := range machineOf(t, envelope)["hubs"].([]any) {
		outcomes = append(outcomes, raw.(map[string]any))
	}
	return outcomes
}

// requireSweepRequest fails the test unless hub received exactly one registration of name.
// That registration has replace among its former names.
// It also fails unless hub received exactly one owner write that sweeps replace for name and carries that identity.
func requireSweepRequest(t *testing.T, f *fakeHubs, hub, name string, replace []string) {
	t.Helper()
	registrations := f.registrationsFor(hub)
	if len(registrations) != 1 {
		t.Fatalf("hub %s received %d registrations; want 1", hub, len(registrations))
	}
	identity := registrations[0].Identity
	if identity.ID == "" || identity.Name != name || !slices.Equal(identity.Former, replace) {
		t.Errorf("hub %s registration = %+v; want an id, name %q and former names %v", hub, identity, name, replace)
	}
	requests := f.requestsFor(hub)
	if len(requests) != 1 {
		t.Fatalf("hub %s received %d owner writes; want 1", hub, len(requests))
	}
	req := requests[0]
	if req.Machine != name || !slices.Equal(req.Replace, replace) {
		t.Errorf("hub %s request = Machine %q, Replace %v; want %q, %v", hub, req.Machine, req.Replace, name, replace)
	}
	if req.Identity.ID != identity.ID || req.Identity.Name != name {
		t.Errorf("hub %s request identity = %+v; want the registered identity %+v", hub, req.Identity, identity)
	}
	if req.Takeover || req.Prime || req.Claim != "" || len(req.Slugs) != 0 {
		t.Errorf("hub %s request = %+v; want no takeover, prime, claim or slugs", hub, req)
	}
}

// requireRecoveries fails the test unless the envelope's machine object lists recoveries.
func requireRecoveries(t *testing.T, envelope map[string]any) {
	t.Helper()
	if recoveries, _ := machineOf(t, envelope)["recoveries"].([]any); len(recoveries) == 0 {
		t.Errorf("machine.recoveries = %v; want a non-empty list", machineOf(t, envelope)["recoveries"])
	}
}

// wantNoDirectoryVariable returns the variable the refusal of a missing directory names on this platform.
func wantNoDirectoryVariable() string {
	if runtime.GOOS == "windows" {
		return "LOCALAPPDATA"
	}
	return "XDG_CONFIG_HOME"
}

// The test and its cases are not parallel, since each sets the environment that the id's writer reads.
func TestName_KeepsTheIdEnsureIdentityWritesAfterTheRead(t *testing.T) {
	tiergate.Require(t, 0)
	const newName = "wrk-z9q7"
	tests := []struct {
		name string
		// content is the machine file the verb reads; empty means no file.
		content string
		args    []string
		// wantNames reports whether the written names must be checked.
		// former is the name they keep; empty means the name the identity carries.
		wantNames bool
		former    string
	}{
		{name: "SetOverAFileWithNoId", content: `{"name":"box","names":["box"]}`, args: []string{newName}, wantNames: true, former: "box"},
		{name: "SetWithNoFile", args: []string{newName}, wantNames: true},
		{name: "ForgetOverAFileWithNoId", content: `{"name":"osl46","names":["neve","osl46"]}`, args: []string{"--forget-former", "neve"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("LOCALAPPDATA", t.TempDir())
			path, _, ok, err := machinename.FilePath()
			if err != nil || !ok {
				t.Fatalf("FilePath() = ok %v, error %v; want a path", ok, err)
			}
			if tt.content != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("mkdir for %s: %v", path, err)
				}
				if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			f := newFakeHubs(hubA)
			var identity machinename.Identity
			f.onHubs = func() {
				var err error
				if identity, err = boardengine.EnsureIdentity(); err != nil {
					t.Errorf("EnsureIdentity() error = %v; want nil", err)
				}
				if tt.content == "" {
					f.machines[f.board(hubA)] = boardengine.Registry{identity.ID: {Name: identity.Name}}
				}
			}
			d := f.attach(deps{locate: machinename.FilePath, hostName: machinename.FromThisHost})

			code, envelope := runName(t, d, t.TempDir(), tt.args...)

			if code != 0 || identity.ID == "" {
				t.Fatalf("exit %d, envelope %v, identity %+v; want ok and an id written", code, envelope, identity)
			}
			file, _, err := machinename.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile(%s) error = %v; want nil", path, err)
			}
			if file.ID != identity.ID {
				t.Errorf("written id = %q; want %q", file.ID, identity.ID)
			}
			registrations := f.registrationsFor(hubA)
			if len(registrations) != 1 || registrations[0].Identity.ID != identity.ID {
				t.Errorf("registrations = %+v; want one with id %q", registrations, identity.ID)
			}
			if !tt.wantNames {
				return
			}
			former := tt.former
			if former == "" {
				former = identity.Name
			}
			if len(file.Names) == 0 || file.Names[len(file.Names)-1] != newName || !slices.Contains(file.Names, former) {
				t.Errorf("written names = %v; want %q kept and %q last", file.Names, former, newName)
			}
		})
	}
}

func TestName_Set(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	collidingOwners := func(f *fakeHubs) {
		f.owners[f.board(hubA)] = boardengine.Owners{Entries: map[string]boardengine.OwnerEntry{"x": {Owner: "osl46", IsProject: true, Beam: true}}}
	}
	tests := []struct {
		name    string
		content string
		// secondSet is the name a second set writes, with the id id1, after this set has read the machine file;
		// empty means no second set.
		secondSet   string
		dirAtPath   bool
		noDirectory bool
		locateErr   error
		host        string
		hostErr     bool
		arg         string
		setup       func(f *fakeHubs)
		// wantRefusal lists substrings of the refusal's message;
		// empty means the set succeeds.
		wantRefusal []string
		wantNames   []string
		wantWritten bool
		// wantDropped is how many empty entries the output says were dropped.
		wantDropped        int
		wantInvalidDropped bool
		wantNamesLost      bool
		// wantID is the id the written file holds;
		// empty asserts none.
		wantID string
		// wantForgotten is the forgotten names the written file holds.
		wantForgotten []string
	}{
		{name: "InvalidNameIsRefusedAndWritesNothing", arg: "Bad_Name", wantRefusal: []string{"is invalid"}},
		{name: "NoDirectoryIsRefusedNamingTheVariables", noDirectory: true, wantRefusal: []string{wantNoDirectoryVariable(), "absolute path"}},
		{name: "RelativeVariableIsRefused", locateErr: errors.New("XDG_CONFIG_HOME is relative"), wantRefusal: []string{"XDG_CONFIG_HOME is relative"}},
		{name: "UnreadableFileIsRefusedNamingItsPath", dirAtPath: true, wantRefusal: []string{"machine.json", "remove the file or fix its permissions"}},
		{
			name:        "RegistryReadFailureIsRefusedBeforeAnyWrite",
			setup:       func(f *fakeHubs) { f.registryErr = errors.New("registry boom") },
			wantRefusal: []string{"registry boom"},
		},
		{
			name: "UnreadableBoardIsRefusedBeforeAnyWrite",
			setup: func(f *fakeHubs) {
				f.registry = []string{hubA, hubB}
				f.readErr[f.board(hubB)] = errors.New("board boom")
			},
			wantRefusal: []string{hubB, "board boom", "lym machine name osl46"},
		},
		{
			name: "CollisionIsRefusedNamingHubAndOwner", setup: collidingOwners,
			wantRefusal: []string{hubA, "x", `"osl46"`, "by hand", "lym adopt"},
		},
		{
			name: "PrimeCollisionIsRefusedNamingHubAndPrime",
			setup: func(f *fakeHubs) {
				f.owners[f.board(hubA)] = boardengine.Owners{Prime: "osl46"}
			},
			wantRefusal: []string{hubA, boardengine.OwnerWritePrime, `"osl46"`, "lym adopt"},
		},
		{
			name: "NoFileTakesTheHostnameNameAsOld", host: "osl-1046",
			wantNames: []string{"osl-1046", "osl46"}, wantWritten: true,
		},
		{
			name: "AlreadySetWritesNothing", content: `{"name":"osl46","names":["box","osl46"],"id":"id1"}`,
			wantNames: []string{"box", "osl46"},
		},
		{
			name: "ANewNameAnotherMachineHoldsAsItsCurrentNameIsRefusedNamingItAndTheRename", arg: "neve",
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"id2": {Name: "neve"}}
			},
			wantRefusal: []string{hubA, "neve", "lym machine name <new>"},
		},
		{
			name: "ANewNameAnotherMachineHoldsAsAFormerNameIsRefusedNamingItAndTheRename",
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"id2": {Name: "other", Former: []string{"osl46"}}}
			},
			wantRefusal: []string{hubA, "other", "lym machine name <new>"},
		},
		{
			name: "ARefusedCurrentNameIsKeptOutOfTheWrittenNamesWhenALaterFreeNameLands", content: `{"name":"neve","names":["neve"],"id":"id1"}`,
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"id2": {Name: "neve"}}
			},
			wantNames: []string{"box", "osl46"}, wantWritten: true, wantID: "id1",
		},
		{
			name: "ARefusedHostnameNameOnAMachineWithNoFileIsKeptOutAndTheRegistrationLands",
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"id2": {Name: "box"}}
			},
			wantNames: []string{"osl46"}, wantWritten: true, wantID: freshID,
		},
		{
			name: "AForgottenNameIsNotAddedBack", content: `{"name":"neve","names":["neve"],"id":"id1","forgotten":["box"]}`,
			wantNames: []string{"neve", "osl46"}, wantWritten: true, wantID: "id1", wantForgotten: []string{"box"},
		},
		{
			name: "ACopiedIdIsReplacedAndTheVerbIsNotRefusedAsACopy", content: `{"name":"osl45","names":["osl45"],"id":"copied"}`,
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"copied": {Name: "box"}}
			},
			wantNames: []string{"osl45", "osl46"}, wantWritten: true, wantID: freshID,
		},
		{
			name: "AKeptIdIsWrittenBack", content: `{"name":"box","names":["box"],"id":"id1"}`,
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"id1": {Name: "box"}}
			},
			wantNames: []string{"box", "osl46"}, wantWritten: true, wantID: "id1",
		},
		{
			name: "AFileWithNoIdGetsOne", content: `{"name":"box","names":["box"]}`,
			wantNames: []string{"box", "osl46"}, wantWritten: true, wantID: freshID,
		},
		{
			name: "TheNameAndIdOfASecondSetAfterTheReadAreKept", content: `{"name":"box","names":["box"]}`, secondSet: "foo",
			setup: func(f *fakeHubs) {
				f.machines[f.board(hubA)] = boardengine.Registry{"id1": {Name: "foo", Former: []string{"box"}}}
			},
			wantNames: []string{"box", "foo", "osl46"}, wantWritten: true, wantID: "id1",
		},
		{
			name: "NoHostnameAddsNone", content: `{"name":"neve","names":["neve"]}`, hostErr: true,
			wantNames: []string{"neve", "osl46"}, wantWritten: true,
		},
		{
			name: "SetNameOutOfOrderMovesToTheEnd", content: `{"name":"osl46","names":["osl46","neve"]}`, host: "osl46",
			wantNames: []string{"neve", "osl46"}, wantWritten: true,
		},
		{
			name: "OwnFormerNamePassesTheCollisionCheck", content: `{"name":"BAD","names":["neve","osl46"]}`, setup: collidingOwners,
			wantNames: []string{"neve", "box", "osl46"}, wantWritten: true, wantInvalidDropped: true,
		},
		{
			name: "UndecodableFileLosesItsNamesAndSaysSo", content: "not json",
			wantNames: []string{"box", "osl46"}, wantWritten: true, wantNamesLost: true,
		},
		{
			name: "HandWrittenNameSweepsTheHostnameName", content: `{"name":"osl46"}`,
			wantNames: []string{"box", "osl46"}, wantWritten: true,
		},
		{
			name: "HostnameNamePassesTheCollisionCheck", arg: "box", host: "box",
			setup: func(f *fakeHubs) {
				f.owners[f.board(hubA)] = boardengine.Owners{Prime: "box"}
			},
			wantNames: []string{"box"}, wantWritten: true,
		},
		{
			name: "EmptyEntryDropIsReported", content: `{"name":"box","names":["","box"]}`,
			wantNames: []string{"box", "osl46"}, wantWritten: true, wantDropped: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			arg, host := tt.arg, tt.host
			if arg == "" {
				arg = "osl46"
			}
			if host == "" {
				host = "box"
			}
			path := machineFileAt(t, tt.content, tt.dirAtPath)
			f := newFakeHubs(hubA)
			if tt.setup != nil {
				tt.setup(f)
			}
			if tt.secondSet != "" {
				f.onHubs = func() {
					second := seams{path: path, host: host}.deps(newFakeHubs(hubA))
					second.newID = func() (string, error) { return "id1", nil }
					if code, envelope := runName(t, second, t.TempDir(), tt.secondSet); code != 0 {
						t.Errorf("second set exit %d, envelope %v; want ok", code, envelope)
					}
				}
			}
			d := seams{path: path, noDirectory: tt.noDirectory, locateErr: tt.locateErr, host: host, hostErr: tt.hostErr}.deps(f)
			before := fileState(t, path)

			code, envelope := runName(t, d, t.TempDir(), arg)

			after := fileState(t, path)
			if len(tt.wantRefusal) > 0 {
				if code == 0 || envelope["ok"] != false {
					t.Fatalf("set exit %d, envelope %v; want a refusal", code, envelope)
				}
				message, _ := envelope["error"].(string)
				for _, want := range tt.wantRefusal {
					if !strings.Contains(message, want) {
						t.Errorf("refusal %q; want it to name %q", message, want)
					}
				}
				if after != before {
					t.Errorf("machine file after a refusal = %q; want it unchanged from %q", after, before)
				}
				if total := f.requestTotal() + f.registrationTotal(); total != 0 {
					t.Errorf("a refused set sent %d registrations and owner writes; want none", total)
				}
				return
			}
			if code != 0 || envelope["ok"] != true {
				t.Fatalf("set exit %d, envelope %v; want ok", code, envelope)
			}
			machine := machineOf(t, envelope)
			if written, _ := machine["written"].(bool); written != tt.wantWritten {
				t.Errorf("machine.written = %v; want %v", machine["written"], tt.wantWritten)
			}
			if tt.wantWritten {
				var file machinename.File
				if err := json.Unmarshal([]byte(strings.TrimPrefix(after, "file:")), &file); err != nil {
					t.Fatalf("decode the written file %q: %v", after, err)
				}
				if file.Name != arg || !slices.Equal(file.Names, tt.wantNames) {
					t.Errorf("written file = name %q, names %v; want %q, %v", file.Name, file.Names, arg, tt.wantNames)
				}
				if tt.wantID != "" && file.ID != tt.wantID || !slices.Equal(file.Forgotten, tt.wantForgotten) {
					t.Errorf("written file = id %q, forgotten %v; want %q, %v", file.ID, file.Forgotten, tt.wantID, tt.wantForgotten)
				}
			} else if after != before {
				t.Errorf("machine file = %q; want it unchanged from %q", after, before)
			}
			if dropped, _ := machine["dropped_empty_entries"].(float64); int(dropped) != tt.wantDropped {
				t.Errorf("dropped empty entries = %v; want %d", machine["dropped_empty_entries"], tt.wantDropped)
			}
			if invalid, _ := machine["invalid_name_dropped"].(bool); invalid != tt.wantInvalidDropped {
				t.Errorf("invalid name dropped = %v; want %v", invalid, tt.wantInvalidDropped)
			}
			if lost, _ := machine["names_lost"].(bool); lost != tt.wantNamesLost {
				t.Errorf("names lost = %v; want %v", lost, tt.wantNamesLost)
			}
			requireSweepRequest(t, f, hubA, arg, tt.wantNames[:len(tt.wantNames)-1])
			if registered := f.registrationsFor(hubA)[0].Identity.ID; tt.wantID != "" && registered != tt.wantID {
				t.Errorf("registered id = %q; want %q", registered, tt.wantID)
			}
			requireRecoveries(t, envelope)
		})
	}

	t.Run("PullSkipOrErrorIsCheckedLocally", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA, hubB)
		f.skip[f.board(hubA)] = fabriclayout.BoltSkip("dirty")
		f.pullErr[f.board(hubB)] = errors.New("pull boom")
		path := machineFileAt(t, "", false)

		code, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if code != 0 {
			t.Fatalf("set exit %d, envelope %v; want ok", code, envelope)
		}
		outcomes := hubOutcomes(t, envelope)
		if len(outcomes) != 2 || !strings.Contains(outcomes[0]["checked_locally"].(string), "skip detail") || outcomes[1]["checked_locally"] != "pull boom" {
			t.Errorf("hub outcomes = %v; want both hubs marked checked locally with their detail", outcomes)
		}
		for _, hub := range []string{hubA, hubB} {
			requireSweepRequest(t, f, hub, "osl46", []string{"box"})
		}
	})

	t.Run("UnpushedReadErrorIsNotedAndSwept", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		f.unpushedErr[f.board(hubA)] = errors.New("unpushed boom")
		path := machineFileAt(t, "", false)

		code, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if code != 0 {
			t.Fatalf("set exit %d, envelope %v; want ok", code, envelope)
		}
		outcome := hubOutcomes(t, envelope)[0]
		if !strings.Contains(outcome["unpushed_read_note"].(string), "unpushed boom") || outcome["checked_locally"] != nil || outcome["outcome"] != outcomeNothing {
			t.Errorf("hub outcome = %v; want the unpushed error noted, not checked locally, and nothing to sweep", outcome)
		}
		requireSweepRequest(t, f, hubA, "osl46", []string{"box"})
	})

	t.Run("FailedHubIsReportedAndOthersSweep", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA, hubB)
		f.writeErr[f.board(hubA)] = errors.New("push boom; way forward: run lym board sync")
		f.write[f.board(hubB)] = boardengine.OwnerWrite{Recorded: []string{"x"}}
		path := machineFileAt(t, "", false)
		d := seams{path: path, host: "box"}.deps(f)

		code, envelope := runName(t, d, t.TempDir(), "osl46")

		if code == 0 || envelope["ok"] != false || !strings.Contains(envelope["error"].(string), "lym machine name osl46") {
			t.Fatalf("set exit %d, envelope %v; want a non-zero exit naming the re-run", code, envelope)
		}
		outcomes := hubOutcomes(t, envelope)
		if outcomes[0]["outcome"] != outcomeFailed || !strings.Contains(outcomes[0]["error"].(string), "push boom") ||
			!strings.Contains(outcomes[0]["way_forward"].(string), "lym machine name osl46") {
			t.Errorf("failed hub outcome = %v; want the write error and the re-run", outcomes[0])
		}
		if outcomes[1]["outcome"] != outcomeSwept {
			t.Errorf("second hub outcome = %v; want swept despite the first hub's failure", outcomes[1])
		}
		afterFirst := fileState(t, path)

		delete(f.writeErr, f.board(hubA))
		code, envelope = runName(t, d, t.TempDir(), "osl46")

		if code != 0 {
			t.Fatalf("re-run exit %d, envelope %v; want ok", code, envelope)
		}
		requests := f.requestsFor(hubA)
		if len(requests) != 2 || requests[1].Machine != "osl46" || !slices.Equal(requests[1].Replace, requests[0].Replace) {
			t.Errorf("hub requests = %+v; want the re-run to send the same Machine and Replace", requests)
		}
		if after := fileState(t, path); after != afterFirst {
			t.Errorf("machine file after the re-run = %q; want it unchanged from %q", after, afterFirst)
		}
	})

	t.Run("FailedRegistrationIsReportedWithTheRerunAndTheOtherHubsRegister", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA, hubB)
		f.registerErr[f.board(hubA)] = errors.New("push boom")
		f.registered[f.board(hubB)] = true
		path := machineFileAt(t, "", false)

		code, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if code == 0 || envelope["ok"] != false || !strings.Contains(envelope["error"].(string), "lym machine name osl46") {
			t.Fatalf("set exit %d, envelope %v; want a non-zero exit naming the re-run", code, envelope)
		}
		outcomes := hubOutcomes(t, envelope)
		if outcomes[0]["outcome"] != outcomeFailed || !strings.Contains(outcomes[0]["error"].(string), "push boom") ||
			!strings.Contains(outcomes[0]["way_forward"].(string), "lym machine name osl46") {
			t.Errorf("failed hub outcome = %v; want the registration error and the re-run", outcomes[0])
		}
		if registered, _ := outcomes[1]["registered"].(bool); !registered {
			t.Errorf("second hub outcome = %v; want it registered despite the first hub's failure", outcomes[1])
		}
		if swept := f.requestsFor(hubA); len(swept) != 0 {
			t.Errorf("hub %s received owner writes %+v after its failed registration; want none", hubA, swept)
		}
		requireSweepRequest(t, f, hubB, "osl46", []string{"box"})
	})

	t.Run("LostEntryIsReportedPerEntry", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		f.write[f.board(hubA)] = boardengine.OwnerWrite{Recorded: []string{"s1"}, Lost: map[string]string{"s2": "far", "s3": "other"}}
		path := machineFileAt(t, "", false)

		code, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if code == 0 {
			t.Fatalf("set exit 0, envelope %v; want a non-zero exit for a lost entry", envelope)
		}
		lost := hubOutcomes(t, envelope)[0]["lost"].([]any)
		if len(lost) != 2 {
			t.Fatalf("lost entries = %v; want one per entry", lost)
		}
		for i, want := range []struct{ slug, owner string }{{"s2", "far"}, {"s3", "other"}} {
			entry := lost[i].(map[string]any)
			forward := entry["way_forward"].(string)
			if entry["slug"] != want.slug || entry["owner"] != want.owner || !strings.Contains(forward, "lym machine name osl46") || !strings.Contains(forward, "lym adopt") {
				t.Errorf("lost entry %d = %v; want %s under %s with the re-run and lym adopt", i, entry, want.slug, want.owner)
			}
		}
	})

	t.Run("UnpushedBeforeReportsPushed", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		f.ahead[f.board(hubA)] = true
		path := machineFileAt(t, "", false)

		_, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if outcome := hubOutcomes(t, envelope)[0]["outcome"]; outcome != outcomePushed {
			t.Errorf("hub outcome = %v; want %q for a board that was ahead of origin", outcome, outcomePushed)
		}
	})

	t.Run("LostOnlyHubReportsKeptNotNothingToSweep", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		f.ahead[f.board(hubA)] = true
		f.write[f.board(hubA)] = boardengine.OwnerWrite{Lost: map[string]string{"s2": "far"}}
		path := machineFileAt(t, "", false)

		code, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if code == 0 {
			t.Fatalf("set exit 0, envelope %v; want a non-zero exit for a lost entry", envelope)
		}
		if outcome := hubOutcomes(t, envelope)[0]["outcome"]; outcome != outcomeKept {
			t.Errorf("hub outcome = %v; want %q for a hub whose every selected entry stayed with another owner", outcome, outcomeKept)
		}
	})

	t.Run("MachineFileWriteFailureIsRefusedNamingTheFileAndTheRerun", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("a read-only directory does not stop a write on this platform or user")
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "machine.json")
		// The lock file exists already, so the read finds no machine file and the write is what fails.
		if err := os.WriteFile(path+".lock", nil, 0o644); err != nil {
			t.Fatalf("write the lock file: %v", err)
		}
		permkit.Chmod(t, dir, 0o555)

		code, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if code == 0 || envelope["ok"] != false {
			t.Fatalf("set exit %d, envelope %v; want a refusal", code, envelope)
		}
		message, _ := envelope["error"].(string)
		for _, want := range []string{"write the machine file " + path, "lym machine name osl46"} {
			if !strings.Contains(message, want) {
				t.Errorf("refusal %q; want it to name %q", message, want)
			}
		}
		if total := f.requestTotal(); total != 0 {
			t.Errorf("a refused set sent %d owner writes; want none", total)
		}
	})

	t.Run("NothingRecordedReportsNothingToSweep", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		path := machineFileAt(t, "", false)

		_, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if outcome := hubOutcomes(t, envelope)[0]["outcome"]; outcome != outcomeNothing {
			t.Errorf("hub outcome = %v; want %q", outcome, outcomeNothing)
		}
	})

	t.Run("CwdHubInTheRegistryIsSweptOnce", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA, hubB)
		f.cwd = hubB
		path := machineFileAt(t, "", false)

		_, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		if len(hubOutcomes(t, envelope)) != 2 {
			t.Errorf("hub outcomes = %v; want each hub once", hubOutcomes(t, envelope))
		}
		requireSweepRequest(t, f, hubB, "osl46", []string{"box"})
	})

	t.Run("CwdHubOutsideTheRegistryIsSweptLast", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs(hubA)
		f.cwd = "/hubs/c"
		path := machineFileAt(t, "", false)

		_, envelope := runName(t, seams{path: path, host: "box"}.deps(f), t.TempDir(), "osl46")

		outcomes := hubOutcomes(t, envelope)
		if len(outcomes) != 2 || outcomes[0]["hub"] != hubA || outcomes[1]["hub"] != "/hubs/c" {
			t.Errorf("hub outcomes = %v; want the registry's hub, then the working directory's", outcomes)
		}
	})

	t.Run("CwdContainerDirectoryIsSwept", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs()
		container := t.TempDir()
		if err := os.MkdirAll(fabriclayout.BoltDir(container), 0o755); err != nil {
			t.Fatalf("make the container's Bolt directory: %v", err)
		}
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(container), "tst"); err != nil {
			t.Fatalf("record a shortname: %v", err)
		}
		d := seams{path: machineFileAt(t, "", false), host: "box"}.deps(f)
		d.cwdHub = hubOfDir

		code, envelope := runName(t, d, container, "osl46")

		if code != 0 {
			t.Fatalf("set exit %d, envelope %v; want ok", code, envelope)
		}
		requireSweepRequest(t, f, container, "osl46", []string{"box"})
	})

	t.Run("PlainCwdAddsNoHub", func(t *testing.T) {
		t.Parallel()
		f := newFakeHubs()
		d := seams{path: machineFileAt(t, "", false), host: "box"}.deps(f)
		d.cwdHub = hubOfDir

		code, envelope := runName(t, d, t.TempDir(), "osl46")

		if code != 0 || len(hubOutcomes(t, envelope)) != 0 {
			t.Errorf("set exit %d, hub outcomes %v; want ok with no hub swept", code, envelope["machine"])
		}
	})
}
