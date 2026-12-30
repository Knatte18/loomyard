// farmroute_test.go covers which tier runs may go to the farm, and which farm results are rerun or failed.
// It also covers what a follow-up lease answers.
// Nothing is spawned.

package gatecli

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
)

func TestFarmBar(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	extraTable, err := langtable.Parse([]byte(`languages:
  - name: extra
    files: {source_extensions: [.ex]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
`))
	if err != nil {
		t.Fatalf("Parse() error = %v; want nil", err)
	}
	const (
		unpairedRow   = "a hub with no farm token stays local"
		outsideHubRow = "a call outside a hub stays local"
	)
	farmOn := gateslot.FarmConfig{Enabled: true}
	on := gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: farmOn}
	extraHub := gateslot.Config{Scoper: "extra", Languages: extraTable, Farm: farmOn}
	pythonHub := gateslot.Config{Scoper: "python", Languages: langtable.Shipped(), Farm: farmOn}
	pythonBuildHub := pythonHub
	pythonBuildHub.Build = gateslot.BuildStep{Command: "uv venv .venv"}
	junit := gateslot.Tier{Counter: counterPytest, Results: resultsJUnit}
	goJSON := gateslot.Tier{Counter: counterGoJSON}
	noFarm := gateslot.Tier{Counter: counterGoJSON, NoFarm: true}
	farmHost := beamsetting.GateHostFarm
	none := farmcore.PeerChoice{}

	// Each row sets facts of the call, the tier, the hub, the worktree or the chosen peer,
	// and the cause `farmBar` returns for them.
	tests := []struct {
		name     string
		cfg      gateslot.Config
		args     []string
		checkout string
		// plain says the call runs in a plain git worktree of the hub's repository.
		plain       bool
		tier        gateslot.Tier
		invocations int
		// buildOnly says the run builds only, since its scope selected no test class.
		buildOnly bool
		host      string
		hostFlag  string
		// gate is the call's gate key.
		gate string
		// inherited says the call runs inside the slot an enclosing gate run holds.
		inherited bool
		// copies is the call's --copies count.
		copies int
		// toolchainErr is the failure of the call's read of the worktree's toolchain.
		toolchainErr error
		// peer is the peer the call chose; the zero choice counts as chosen.
		peer farmcore.PeerChoice
		// want is the cause; a want that opens with holds: names the text the cause must contain.
		want string
		// wantPrinted says the cause is printed on a call that does not ask for the farm.
		wantPrinted bool
	}{
		{"a go-json tier goes", on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil, none, "", false},
		{"a scoper whose row names no farm language stays local", extraHub, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil, none,
			"the extra scoper names no farm language, so its tier runs stay on this machine", false},
		{"a hub with the farm off stays local", gateslot.Config{}, nil, "", false, goJSON, 1, false, "", farmHost, "", false, 0, nil, none, "gate.farm.enabled is false", false},
		{unpairedRow, gateslot.Config{Farm: farmOn}, nil, "", false, goJSON, 1, false, "", farmHost, "", false, 0, nil, none,
			"the hub holds no farm token, which the hub's next gate call with a chosen peer makes", false},
		{"an overlay flag with its file stays local", on, []string{"-overlay=/tmp/overlay.json", "-run=^(TestA)$"}, "", false, goJSON, 1, false, "", "", "", false, 0, nil, none,
			"the call holds an -overlay flag, whose files are on this machine alone", false},
		{"an overlay flag spelled apart from its file stays local", on, []string{"--overlay", "/tmp/overlay.json"}, "", false, goJSON, 1, false, "", "", "", false, 0, nil, none,
			"the call holds an -overlay flag, whose files are on this machine alone", false},
		{"a run on a temp checkout stays local", on, nil, "/tmp/checkout", false, goJSON, 1, false, "", "", "", false, 0, nil, none, "the call runs on a temp checkout, which only this machine holds", false},
		{"a call in a plain worktree stays local", on, nil, "", true, goJSON, 1, false, "", "", "", false, 0, nil, none,
			"the call runs in a plain git worktree of the hub's repository, whose tier runs stay on this machine", false},
		{outsideHubRow, on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil, none, "the call runs outside a hub", false},
		{"a call inside an enclosing run's slot stays local", on, nil, "", false, goJSON, 1, false, "", "", "", true, 0, nil, none,
			"the call runs inside the slot an enclosing gate run holds", false},
		{"a call that runs copies stays local", on, nil, "", false, goJSON, 1, false, "", "", "", false, 1, nil, none, "the call runs --copies", false},
		{"a vstest tier with no results file goes", on, nil, "", false, gateslot.Tier{Counter: counterVSTest}, 1, false, "", "", "", false, 0, nil, none, "", false},
		{"a vstest tier with two invocations stays local", on, nil, "", false, gateslot.Tier{Counter: counterVSTest}, 2, false, "", "", "", false, 0, nil, none,
			"the run has 2 invocations, and the farm counts the output of every invocation together", false},
		{"a go-json tier with two invocations goes", on, nil, "", false, goJSON, 2, false, "", "", "", false, 0, nil, none, "", false},
		{"a vstest tier with a TRX results file stays local", on, nil, "", false, gateslot.Tier{Counter: counterVSTest, Results: resultsTRX}, 1, false, "", "", "", false, 0, nil, none,
			"gate.tiers.tier0.results asks for a results file, which no farm run can write or send back", false},
		{"a junit tier with one invocation goes", on, nil, "", false, junit, 1, false, "", "", "", false, 0, nil, none, "", false},
		{"a junit tier with two invocations stays local", on, nil, "", false, junit, 2, false, "", "", "", false, 0, nil, none,
			"the run has 2 invocations, and one results file would hold the runs of every invocation", false},
		{"a shared-build tier goes", on, nil, "", false, gateslot.Tier{Counter: counterVSTest, SharedBuild: true}, 1, false, "", "", "", false, 0, nil, none, "", false},
		{"a shared-build run of the build alone stays local", on, nil, "", false, gateslot.Tier{Counter: counterVSTest, SharedBuild: true}, 0, true, "", "", "", false, 0, nil, none,
			"the run builds only, since its scope selected no test class, and the build alone runs on this machine", false},
		{"a tier with a memory cap stays local", on, nil, "", false, gateslot.Tier{Counter: counterGoJSON, MemoryMB: 512}, 1, false, "", "", "", false, 0, nil, none,
			"gate.tiers.tier0.memory_mb is set, and a tier with a memory cap runs on this machine alone", false},
		{"a call whose host is local stays local", on, nil, "", false, goJSON, 1, false, beamsetting.GateHostLocal, "", "", false, 0, nil, none, "the call's host is local", false},
		{"a call whose host is farm goes", on, nil, "", false, goJSON, 1, false, farmHost, "", "", false, 0, nil, none, "", false},
		{"a tier kept off the farm stays local", on, nil, "", false, noFarm, 1, false, beamsetting.GateHostAuto, "", "", false, 0, nil, none,
			`gate.tiers.tier0.farm is false, which only the call's own --host farm, or the "upkeep" gate key with no --host, overrides`, false},
		{"a tier kept off the farm stays local when the setting names the farm", on, nil, "", false, noFarm, 1, false, farmHost, "", "", false, 0, nil, none,
			`gate.tiers.tier0.farm is false, which only the call's own --host farm, or the "upkeep" gate key with no --host, overrides`, false},
		{"a tier kept off the farm goes when the call's --host names the farm", on, nil, "", false, noFarm, 1, false, farmHost, farmHost, "", false, 0, nil, none, "", false},
		{"a tier kept off the farm goes on an upkeep call", on, nil, "", false, noFarm, 1, false, farmHost, "", "upkeep", false, 0, nil, none, "", false},
		{"a tier kept off the farm stays local on an upkeep call whose --host is auto", on, nil, "", false, noFarm, 1, false, beamsetting.GateHostAuto, beamsetting.GateHostAuto, "upkeep", false, 0, nil, none,
			`gate.tiers.tier0.farm is false, which only the call's own --host farm, or the "upkeep" gate key with no --host, overrides`, false},
		{"a python hub whose worktree holds no uv.lock stays local", pythonHub, nil, "", false, junit, 1, false, "", "", "", false, 0, nil, none,
			"the worktree holds no readable uv.lock (open {root}/uv.lock: no such file or directory), so the Python packages its runs need are unknown", false},
		{"a worktree with an unread toolchain stays local naming the build step", pythonBuildHub, nil, "", false, junit, 1, false, "", "", "", false, 0, errors.New("no interpreter"), none,
			"this machine's python toolchain cannot be read in the worktree {native}: no interpreter; way forward: " +
				"install a CPython with `uv python install`, then make the .venv of the worktree {native} by running the hub's build step there: `uv venv .venv`", true},
		{"a hub whose switch is on and whose record holds no peer stays local naming the join", on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil,
			farmcore.PeerChoice{Bar: farmcore.PeerNoneLinked}, "holds:run `lym peer join` on it", false},
		{"a hub on a machine that has not joined stays local naming the join here", on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil,
			farmcore.PeerChoice{Bar: farmcore.PeerNotJoined}, "holds:`lym peer join` on this machine", false},
		{"a hub on a machine that may not send stays local naming the send role here", on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil,
			farmcore.PeerChoice{Bar: farmcore.PeerNotSending}, "holds:`lym peer join --send` on this machine", false},
		{"a hub whose peer does not farm for this machine stays local naming the join there", on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil,
			farmcore.PeerChoice{Bar: farmcore.PeerNotFarming, NotFarming: []string{"rig-a"}, Machine: "neve"},
			"holds:(rig-a), so no tier run of the hub leaves it; way forward: the operator runs `lym peer join --farm-for neve` on such a peer", false},
		{"a hub whose peer blocks this machine stays local naming the unblock there", on, nil, "", false, goJSON, 1, false, "", "", "", false, 0, nil,
			farmcore.PeerChoice{Bar: farmcore.PeerBlocksUs, Blocking: []string{"rig-a"}, Machine: "neve"},
			"holds:(rig-a), so no tier run of the hub leaves it; way forward: the operator runs `lym peer block neve --remove` on such a peer", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Every row's worktree is an empty directory, so a row's dependency read never meets this package's own files.
			root := t.TempDir()
			want := strings.NewReplacer("{root}", filepath.ToSlash(root), "{native}", root).Replace(tt.want)
			exe := &execution{cfg: tt.cfg, pool: &gateslot.Pool{}, plain: tt.plain, inherited: tt.inherited, placeOn: tt.host, peer: tt.peer,
				ctx: t.Context(), location: &lymcwd.Location{AnchorRel: "."}, paired: tt.name != unpairedRow,
				request: testRequest{root: root, args: tt.args, checkoutRoot: tt.checkout, host: tt.hostFlag, gate: tt.gate, copies: tt.copies}}
			if tt.name == outsideHubRow {
				exe.pool = nil
			}
			// The call's one read of the worktree's toolchain is settled here, so no row starts a toolchain program.
			reads := exe.farmReads.of(farmLanguage(tt.cfg, tt.tier))
			reads.toolchainOnce.Do(func() {
				reads.toolchain, reads.toolchainErr = farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}, tt.toolchainErr
			})
			run := tierRun{tier: tt.tier, invocations: make([]invocation, tt.invocations), buildOnly: tt.buildOnly}

			got, printed := farmBar(tt.cfg, run, exe)
			matches := got == want
			if holds, found := strings.CutPrefix(want, "holds:"); found {
				matches = strings.Contains(got, holds)
			}
			if !matches || printed != tt.wantPrinted {
				t.Errorf("farmBar(args %q, plain %t, tier %+v, %d invocations, build only %t, host %q, --host %q, gate %q) = %q, %t; want %q, %t",
					tt.args, tt.plain, tt.tier, tt.invocations, tt.buildOnly, tt.host, tt.hostFlag, tt.gate, got, printed, want, tt.wantPrinted)
			}
		})
	}
}

// checkFarmRunsBeside judges the farm runs of a hub of every row whose tier0 is of the row named hub.
// Every row of the shipped table in turn has an unreadable toolchain and is kept off this machine.
// Only the tiers of that row's language are held back, and each lease request is of its own tier's row.
// The dependencies of every tier's language are picked by the worktree's toolchain of it.
func checkFarmRunsBeside(t *testing.T, hub string) {
	t.Helper()
	cfg, others := hubBesideEveryRow(hub)
	cfg.Farm.Enabled = true
	languageOf := func(name string) farmwire.Language {
		row, _ := cfg.Languages.Lookup(name)
		return farmwire.Language(row.Gate.FarmLanguage)
	}
	// toolchainOf is the toolchain the call reads of language in the worktree while it can be read.
	toolchainOf := func(language farmwire.Language) farmwire.Toolchain {
		return farmwire.Toolchain{Language: language, Version: "1.2.3"}
	}
	root := t.TempDir()
	filekit.WriteIn(t, root, "uv.lock", "version = 1\n\n[[package]]\nname = \"app\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\n")
	filekit.WriteIn(t, root, "package-lock.json", `{"lockfileVersion":3}`)
	filekit.WriteIn(t, root, "Cargo.lock", "version = 4\n")
	for _, broken := range cfg.Languages.Names() {
		exe := &execution{cfg: cfg, pool: &gateslot.Pool{}, ctx: t.Context(), location: &lymcwd.Location{AnchorRel: "."}, paired: true,
			keptOff: []string{broken}, request: testRequest{root: root}}
		// Each language's toolchain read is settled here, so no check starts a toolchain program.
		for _, name := range cfg.Languages.Names() {
			language := languageOf(name)
			reads := exe.farmReads.of(language)
			reads.toolchainOnce.Do(func() {
				if language == languageOf(broken) {
					reads.toolchainErr = errors.New("no program on PATH")
					return
				}
				reads.toolchain = toolchainOf(language)
			})
		}
		for _, number := range append([]int{0}, others...) {
			run := tierRun{number: number, tier: cfg.Tiers[tierName(number)], invocations: make([]invocation, 1)}
			name := run.tier.Scoper
			language, wantBar := languageOf(name), ""
			switch language {
			case "":
				wantBar = "the " + name + " scoper names no farm language"
			case languageOf(broken):
				wantBar = "this machine's " + string(language) + " toolchain cannot be read"
			}

			if bar, _ := farmBar(cfg, run, exe); (bar == "") != (wantBar == "") || !strings.Contains(bar, wantBar) {
				t.Errorf("a %s hub with the %s row broken: farmBar() of the %s tier = %q; want a cause holding %q, and none for an empty one",
					hub, broken, name, bar, wantBar)
			}
			if got := exe.noLocalCandidate(run); got != (name == broken) {
				t.Errorf("a %s hub with the %s row kept off: noLocalCandidate() of the %s tier = %t; want true for the kept-off row alone",
					hub, broken, name, got)
			}
			if request := exe.leaseRequest(run, nil); request.Language != language || request.Row != name {
				t.Errorf("a %s hub: the lease request of the %s tier is of the language %q and the row %q; want %q and its own row",
					hub, name, request.Language, request.Row, language)
			}
			if language == "" {
				continue
			}
			for _, other := range cfg.TierFarmLanguages() {
				want, unread := toolchainOf(other), other == languageOf(broken)
				if unread {
					want = farmwire.Toolchain{}
				}
				if got, err := exe.dependencyToolchain(language, other)(); got != want || (err != nil) != unread {
					t.Errorf("a %s hub with the %s row broken: the %s dependencies of the %s tier are picked by %+v, error %v; "+
						"want %+v and an error: %t", hub, broken, other, name, got, err, want, unread)
				}
			}
		}
	}
}

func TestGateHost_AnUpkeepCallWithNoHostGoesToTheFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		request testRequest
		want    string
	}{
		{"AnUpkeepCallWithNoHost", testRequest{gate: "upkeep"}, beamsetting.GateHostFarm},
		{"AnUpkeepCallWhoseHostIsLocal", testRequest{gate: "upkeep", host: beamsetting.GateHostLocal}, beamsetting.GateHostLocal},
		{"AnUpkeepCallWhoseHostIsAuto", testRequest{gate: "upkeep", host: beamsetting.GateHostAuto}, beamsetting.GateHostAuto},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// No row reads beam.gate_host, so no worktree is needed.
			if got := gateHost(nil, tt.request); got != tt.want {
				t.Errorf("gateHost(gate %q, --host %q) = %q; want %q", tt.request.gate, tt.request.host, got, tt.want)
			}
		})
	}
}

// answeringLease is a lease whose `Answer` returns `answer`.
type answeringLease struct {
	farmLease
	answer farmwire.LeaseAnswer
}

// Answer implements farmLease, returning the answer the lease holds.
func (l answeringLease) Answer() farmwire.LeaseAnswer { return l.answer }

func TestFollowUpLeaseAnswersWhatTheEarlierRunLeftOnTheFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		trees    []string
		sentBase string
		want     []string
	}{
		{"a sent tree is listed first", []string{"b", "c"}, "a", []string{"a", "b", "c"}},
		{"a sent tree already held moves first", []string{"b", "a"}, "a", []string{"a", "b"}},
		{"a whole-tree run leaves the list as it was", []string{"b"}, "", []string{"b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first := farmwire.LeaseAnswer{
				Machine: "farm", Trees: tt.trees, MissingDependencies: []farmwire.Dependency{{Name: "m"}},
				KeepsData: true, MissingData: []string{"digest"},
			}

			got := followUpLease{farmLease: answeringLease{answer: first}, sentBase: tt.sentBase}.Answer()

			if !slices.Equal(got.Trees, tt.want) || got.MissingDependencies != nil || got.Machine != "farm" {
				t.Errorf("Answer() = trees %q, missing dependencies %v, machine %q; want trees %q, no missing dependencies, machine farm",
					got.Trees, got.MissingDependencies, got.Machine, tt.want)
			}
			if !got.KeepsData || got.MissingData != nil {
				t.Errorf("Answer() = keeps data %t, missing data %q; want the farm to keep data and lack none", got.KeepsData, got.MissingData)
			}
		})
	}
}

func TestFarmRerunCauseAndFault(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failed := func(exit int) gateslot.RunRecord { return gateslot.RunRecord{ExitCode: exit} }
	onFarm := gateslot.RunRecord{ExitCode: 1, Host: "septim"}
	dotnetSkip := []toolSkip{{pkg: "example.com/p", test: "TestA", reason: "a_test.go:9: dotnet is not on PATH"}}
	tests := []struct {
		name   string
		result tierResult
		// toolSkipsStand is the call's choice to keep a pass whose tests skipped for a missing program or host capability.
		toolSkipsStand bool
		wantCause      string
		wantSignal     string
		wantPressure   bool
		// wantFault says the result, as the end of a rerun, is a farm fault.
		wantFault bool
	}{
		{"a slice-pressure stop is rerun", tierResult{slicePressure: true}, false, "memory limit other load filled", "", true, false},
		{"a slice-pressure stop on the farm is a fault", tierResult{record: onFarm, slicePressure: true}, false, "memory limit other load filled", "", true, true},
		{"an attempt with no verdict is rerun", tierResult{noVerdict: "no result"}, false, "had no verdict on the farm", "", false, true},
		{"a failed command with no results file is rerun and is no fault", tierResult{noVerdict: "no file", failedWithoutResults: true}, false, "had no verdict on the farm", "", false, false},
		{
			"a shortage that explains every failure is a fault",
			tierResult{record: onFarm, shortage: "cannot fork", log: []byte("cannot fork\n"), failures: []runFailure{{pkg: "example.com/p", lines: []string{"sh: cannot fork"}}}},
			false, "resource shortage", "", false, true,
		},
		{
			"a shortage beside a failed build is no fault",
			tierResult{record: onFarm, shortage: "cannot fork", log: []byte("cannot fork\n"), failures: []runFailure{{pkg: "example.com/p", lines: []string{"a.go:1: undefined: x"}, build: true}}},
			false, "resource shortage", "", false, false,
		},
		{
			// The shortage's own dump is then a line of the test that was running, not of the package.
			"a shortage beside a package that failed as it ran is a fault",
			tierResult{record: onFarm, shortage: "cannot fork", log: []byte("cannot fork\n"), failures: []runFailure{{pkg: "example.com/p", lines: []string{"exit status 2"}}}},
			false, "resource shortage", "", false, true,
		},
		{"a failing run holding a shortage marker is rerun", tierResult{record: failed(1), log: []byte("fork: Resource temporarily unavailable\n")}, false, "resource shortage", "", false, false},
		{
			"a failing run holding a NuGet restore error with a shortage marker's words is rerun for the package the farm lacks",
			tierResult{record: onFarm, log: []byte("/w/A.csproj : error NU1301: Unable to load the service index for source https://api.nuget.org/v3/index.json. [/w/A.sln]\n  Resource temporarily unavailable (api.nuget.org:443)\n")},
			false, "lacks dependencies of the run (NU1301: Unable to load the service index for source https://api.nuget.org/v3/index.json.)", "", false, true,
		},
		{
			"a NuGet restore message with no error mark beside a shortage marker's words is a package the farm lacks",
			tierResult{record: onFarm, log: []byte("Unable to load the service index for source https://api.nuget.org/v3/index.json.\n  Resource temporarily unavailable (api.nuget.org:443)\n")},
			false, "lacks dependencies of the run (Unable to load the service index for source https://api.nuget.org/v3/index.json.)", "", false, true,
		},
		{
			"a failing run whose vulnerability audit reached no source is rerun",
			tierResult{record: onFarm, log: []byte("/w/A.csproj : error NU1900: Warning As Error: Error occurred while getting package vulnerability data: Unable to load the service index for source https://api.nuget.org/v3/index.json. [/w/A.sln]\n")},
			false, "lacks dependencies of the run (NU1900: Warning As Error: Error occurred", "", false, true,
		},
		{
			"a failing run whose project SDK the farm lacks is rerun",
			tierResult{record: onFarm, log: []byte("/w/A.csproj : error : Unable to find package MSTest.Sdk. No packages exist with this id in source(s): nuget.org\n" +
				"/w/A.csproj : error MSB4236: The SDK 'MSTest.Sdk/3.10.4' specified could not be found.\n")},
			false, "lacks dependencies of the run (Unable to find package MSTest.Sdk. No packages exist with this id in source(s): nuget.org, " +
				"MSB4236: The SDK 'MSTest.Sdk/3.10.4' specified could not be found.)", "", false, true,
		},
		{
			"a failing run whose audit only warned stands",
			tierResult{record: onFarm, log: []byte("/w/A.csproj : warning NU1900: Error occurred while getting package vulnerability data: Unable to load the service index for source https://api.nuget.org/v3/index.json.\n")},
			false, "", "", false, false,
		},
		{
			"a failing run whose build could not read modules on the farm is rerun",
			tierResult{record: onFarm, log: []byte("main.go:7:2: example.com/two@v1.0.0: reading file:///srv/lf/gomodcache/cache/download/example.com/two/@v/v1.0.0.zip: no such file or directory\n" +
				"main.go:8:2: golang.org/x/image@v0.45.0: reading file:///srv/lf/gomodcache/cache/download/golang.org/x/image/@v/v0.45.0.zip: no such file or directory\n" +
				"FAIL\texample.com/game [setup failed]\n")},
			false, "lacks dependencies of the run (example.com/two@v1.0.0, golang.org/x/image@v0.45.0)", "", false, true,
		},
		{
			"a failing run with a failing test and a module the farm lacks stands",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, Failed: 1, Host: "septim"}, log: []byte("example.com/two@v1.0.0: reading file:///c/v1.0.0.zip: no such file or directory\n")},
			false, "", "", false, false,
		},
		{
			"a failing run with a compile error beside a module the farm lacks stands",
			tierResult{
				record: onFarm,
				log: []byte("main.go:7:2: example.com/two@v1.0.0: reading file:///c/v1.0.0.zip: no such file or directory\n" +
					"./a.go:3:9: undefined: x\n"),
				failures: []runFailure{
					{pkg: "example.com/game", lines: []string{"main.go:7:2: example.com/two@v1.0.0: reading file:///c/v1.0.0.zip: no such file or directory"}, build: true},
					{pkg: "example.com/p", lines: []string{"./a.go:3:9: undefined: x"}, build: true},
				},
			},
			false, "", "", false, false,
		},
		{"a failing run with a compile error stands", tierResult{record: onFarm, log: []byte("./a.go:3:9: undefined: x\nFAIL\texample.com/p [build failed]\n")}, false, "", "", false, false},
		{"a timed-out run holding a shortage marker stands", tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, log: []byte("cannot fork\n")}, false, "", "", false, false},
		{"a 134 exit with no failing test is rerun as a crash", tierResult{record: failed(134)}, false, "crashed its test runner", "SIGABRT", false, false},
		{"a 134 exit with a failing test stands", tierResult{record: gateslot.RunRecord{ExitCode: 134, Failed: 1}}, false, "", "", false, false},
		{
			"a run with a test skipped for a program not on the PATH is rerun",
			tierResult{toolSkips: dotnetSkip}, false,
			"skipped 1 test for a missing program or host capability (first example.com/p TestA: a_test.go:9: dotnet is not on PATH) on the farm", "", false, false,
		},
		{"a run with a test skipped for a program not on the PATH stands when such skips stand", tierResult{toolSkips: dotnetSkip}, true, "", "", false, false},
		{"an attempt with no verdict is rerun when skips for a missing program stand", tierResult{noVerdict: "no result"}, true, "had no verdict on the farm", "", false, true},
		{
			"a failing run with a test skipped for a program not on the PATH stands",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, Failed: 1}, toolSkips: dotnetSkip}, false,
			"", "", false, false,
		},
		{
			"a timed-out run with a test skipped for a program not on the PATH stands",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, toolSkips: dotnetSkip}, false,
			"", "", false, false,
		},
		{"a passing run stands", tierResult{}, false, "", "", false, false},
		{"a failing run with no marker stands", tierResult{record: failed(1), log: []byte("FAIL\n")}, false, "", "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cause, signal, pressured := farmRerunCause(tt.result, tt.toolSkipsStand)

			if (tt.wantCause == "") != (cause == "") || !strings.Contains(cause, tt.wantCause) || signal != tt.wantSignal || pressured != tt.wantPressure {
				t.Errorf("farmRerunCause() = %q, %q, %v; want a cause holding %q, signal %q, pressure %v", cause, signal, pressured, tt.wantCause, tt.wantSignal, tt.wantPressure)
			}
			if got := faultedOnFarm(tt.result); got != tt.wantFault {
				t.Errorf("faultedOnFarm() = %v; want %v", got, tt.wantFault)
			}
		})
	}
}

func TestFailOnCarriedToolSkips(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	skip := func(reason string) []toolSkip {
		return []toolSkip{{pkg: "example.com/p", test: "TestA", reason: reason}}
	}
	dotnetSkip := skip("a_test.go:9: dotnet is not on PATH")
	nodeSkip := skip("a_test.go:12: node is not on PATH")
	gotDotnet := []farmwire.Toolchain{{Language: "dotnet", Version: "10.0.115"}}
	gotNode := []farmwire.Toolchain{{Language: "typescript", Version: "v22.12.0"}}
	goHub := gateslot.Config{Scoper: "go", Languages: langtable.Shipped()}
	goHubWithDotnet := gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Toolchains: []string{"dotnet"}}}
	goHubWithTypescript := gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Toolchains: []string{"typescript"}}}
	dotnetHub := gateslot.Config{Scoper: "dotnet", Languages: langtable.Shipped()}
	tests := []struct {
		name string
		cfg  gateslot.Config
		// result is the farm attempt, whose farmExtraToolchains are those its run's result names.
		result   tierResult
		wantExit int
		// wantLine is a part of the failing line, empty when the result stands.
		wantLine string
	}{
		{
			"a pass whose test skipped for a program of a toolchain the run got fails", goHubWithDotnet, tierResult{toolSkips: dotnetSkip, farmExtraToolchains: gotDotnet}, 1,
			"tier1 skipped 1 test for a missing program or host capability (first example.com/p TestA: a_test.go:9: dotnet is not on PATH) on the farm, whose run had dotnet on PATH, so it fails",
		},
		{"a pass whose test skipped for a program the farm run lacks stands", goHub, tierResult{toolSkips: dotnetSkip}, 0, ""},
		{"a pass whose test skipped for the hub language's program fails", dotnetHub, tierResult{toolSkips: dotnetSkip}, 1, "had dotnet on PATH"},
		{"a pass whose test skipped for node fails when the run got the typescript toolchain", goHubWithTypescript, tierResult{toolSkips: nodeSkip, farmExtraToolchains: gotNode}, 1, "had node on PATH"},
		{"a pass whose test skipped for a program of a configured toolchain the run did not get stands", goHubWithTypescript, tierResult{toolSkips: nodeSkip}, 0, ""},
		{"a lookup error names its program", goHub, tierResult{toolSkips: skip(`a_test.go:3: exec: "go": executable file not found in $PATH`)}, 1, "had go on PATH"},
		{"a word between the program and not on PATH is passed over", goHub, tierResult{toolSkips: skip("a_test.go:37: go toolchain not on PATH")}, 1, "had go on PATH"},
		{"a no-binary line names its program", goHub, tierResult{toolSkips: skip("a_test.go:30: no go binary on PATH")}, 1, "had go on PATH"},
		{"a not-found-on-PATH line names its program", goHubWithDotnet, tierResult{toolSkips: skip("a_test.go:9: dotnet not found on PATH; set X to override"), farmExtraToolchains: gotDotnet}, 1, "had dotnet on PATH"},
		{"a failing run keeps its exit code", goHubWithDotnet, tierResult{record: gateslot.RunRecord{ExitCode: 2, Failed: 1}, toolSkips: dotnetSkip, farmExtraToolchains: gotDotnet}, 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, line := failOnCarriedToolSkips(tt.result, farmPrograms(tt.cfg, gateslot.Tier{}, tt.result.farmExtraToolchains), "tier1")

			if got.record.ExitCode != tt.wantExit {
				t.Errorf("failOnCarriedToolSkips() exit = %d; want %d", got.record.ExitCode, tt.wantExit)
			}
			if (tt.wantLine == "") != (line == "") || !strings.Contains(line, tt.wantLine) {
				t.Errorf("failOnCarriedToolSkips() line = %q; want one holding %q", line, tt.wantLine)
			}
			if line != "" && (!slices.Contains(got.causes, line) || got.record.Outcome != "failed") {
				t.Errorf("failOnCarriedToolSkips() causes = %q, outcome %q; want the line among the causes and outcome failed", got.causes, got.record.Outcome)
			}
		})
	}
}
