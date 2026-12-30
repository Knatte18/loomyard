// copies_test.go covers `lym gate test --copies`: the lease it takes, the copies it runs and the refusals around it.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunTierCopies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell command")
	}

	tests := []struct {
		name                         string
		poolSlots, tierSlots, copies int
		// oneRed makes exactly one copy exit 1.
		oneRed    bool
		inherited bool
		// guardStep makes the run a guard step of the call.
		guardStep bool
		wantRed   bool
		// wantRuns are the run labels of the started lines, in order.
		wantRuns []string
		// wantClamp is the clamp line the call prints, empty when it prints none.
		wantClamp string
		// wantRefusal is the text of the envelope error the call answers, empty when it runs.
		wantRefusal string
	}{
		{
			name: "TwoCopiesRunInsideOneLease", poolSlots: 2, tierSlots: 1, copies: 2,
			wantRuns: []string{"tier0 copy 1", "tier0 copy 2"},
		},
		{
			name: "CopiesAboveThePoolAreClamped", poolSlots: 2, tierSlots: 1, copies: 3,
			wantRuns: []string{"tier0 copy 1", "tier0 copy 2"}, wantClamp: copiesClampLine(3, 2, "tier0"),
		},
		{
			name: "TierWithAllSlotsRunsOneCopy", poolSlots: 2, tierSlots: 0, copies: 2,
			wantRuns: []string{"tier0 copy 1"}, wantClamp: copiesClampLine(2, 1, "tier0"),
		},
		{
			name: "RedCopyMakesTheCallRed", poolSlots: 2, tierSlots: 1, copies: 2, oneRed: true, wantRed: true,
			wantRuns: []string{"tier0 copy 1", "tier0 copy 2"},
		},
		{
			name: "InheritedSlotRefusesCopies", poolSlots: 2, tierSlots: 1, copies: 2, inherited: true,
			wantRefusal: "way forward: run the call outside a held gate slot",
		},
		{
			name: "GuardStepRunsOnceWhateverTheCopies", poolSlots: 2, tierSlots: 1, copies: 2, guardStep: true,
			wantRuns: []string{"guard tier0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			command := "exit 0"
			if tt.oneRed {
				// Do not replace the noclobber redirect with mkdir:
				// mkdir from a coreutils rewrite can succeed for two concurrent copies at once, and the test needs exactly one red.
				command = fmt.Sprintf("if (set -C; : > %q) 2>/dev/null; then exit 1; fi", filepath.Join(dir, "first"))
			}
			pool := &gateslot.Pool{
				Dir:    t.TempDir(),
				Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: tt.poolSlots}, nil },
				Poll:   time.Millisecond,
			}
			var out, stderr bytes.Buffer
			exe := &execution{
				ctx: context.Background(),
				out: &out,
				request: testRequest{
					root: dir, stderr: &stderr, copies: tt.copies, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay,
					goNotices: true,
				},
				location:  &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "work"},
				pool:      pool,
				inherited: tt.inherited,
				env:       []string{"PATH=" + os.Getenv("PATH")},
				runLogDir: t.TempDir(),
				callID:    "copies",
			}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1, Slots: tt.tierSlots},
				invocations: []invocation{{dir: dir}},
				guardStep:   tt.guardStep,
			}

			end := exe.runWithSlots(run, false, nil, func(env []string, _ slotWait) tierResult {
				return runTier(exe.ctx, io.Discard, run, env, exe.request)
			})

			if tt.wantRefusal != "" {
				if !end.halt || end.code != 1 || !strings.Contains(out.String(), tt.wantRefusal) {
					t.Errorf("runWithSlots() = %+v, out = %q; want a halt with exit 1 and an error holding %q", end, out.String(), tt.wantRefusal)
				}
				return
			}
			if (end.code != 0) != tt.wantRed {
				t.Errorf("runWithSlots() exit = %d; want red %v", end.code, tt.wantRed)
			}
			var gotRuns []string
			for _, started := range gateslot.ParseStartedLines(stderr.String()) {
				if started.Started != 0 {
					t.Errorf("started line of %q counts %d test binaries; want 0 for a command that starts none", started.Run, started.Started)
				}
				gotRuns = append(gotRuns, started.Run)
			}
			if !reflect.DeepEqual(gotRuns, tt.wantRuns) {
				t.Errorf("started lines name %q; want %q", gotRuns, tt.wantRuns)
			}
			if clamp := strings.Contains(stderr.String(), "gate test: --copies asked for"); clamp != (tt.wantClamp != "") || (clamp && !strings.Contains(stderr.String(), tt.wantClamp)) {
				t.Errorf("stderr = %q; want clamp line %q", stderr.String(), tt.wantClamp)
			}
			if tt.oneRed {
				if len(exe.failed) != 1 || !strings.HasPrefix(exe.failed[0].label, "tier0 copy ") {
					t.Errorf("failed runs = %+v; want exactly one labelled as a copy of tier0", exe.failed)
				}
			}
			if holders, err := pool.Holders(); err != nil || len(holders) != 0 {
				t.Errorf("Holders() = %v, %v after the call; want no slot held", holders, err)
			}
		})
	}

	keyTests := []struct {
		name        string
		tiers       []int
		scope       string
		unbilled    bool
		wantRefusal string
	}{
		{name: "KeyNamingTwoTiersIsRefused", tiers: []int{0, 1}, scope: "diff", wantRefusal: "set the key to one tier that is not billed with lym config gate --set from the prime"},
		{name: "KeyNamingTheBilledTierIsRefused", tiers: []int{3}, scope: "diff", wantRefusal: "set the key to one tier that is not billed with lym config gate --set from the prime"},
		{name: "KeyNamingATier3ThatIsNotBilledPasses", tiers: []int{3}, scope: "diff", unbilled: true},
		{name: "KeyOfScopeMarkedIsRefused", tiers: []int{1}, scope: gateslot.ScopeMarked, wantRefusal: "drop --copies, or name a key of scope diff, own or all"},
		{name: "KeyNamingOneLowerTierPasses", tiers: []int{1}, scope: "diff"},
	}
	for _, tt := range keyTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := gateslot.Config{
				Tiers: map[string]gateslot.Tier{"tier0": {}, "tier1": {}, "tier3": {Unbilled: tt.unbilled}},
				Gates: map[string]gateslot.GateKey{"live": {Tiers: tt.tiers, Scope: tt.scope}},
			}
			got := gateKeyRefusal(cfg, testRequest{gate: "live", copies: 2})
			if tt.wantRefusal == "" {
				if got != "" {
					t.Errorf("gateKeyRefusal() = %q; want none", got)
				}
				return
			}
			if !strings.Contains(got, `"live"`) || !strings.Contains(got, "way forward: "+tt.wantRefusal) {
				t.Errorf("gateKeyRefusal() = %q; want the key and %q", got, "way forward: "+tt.wantRefusal)
			}
		})
	}
}

func TestMergeCopies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	launch := gateslot.PackageLaunch{}
	passed := tierResult{record: gateslot.RunRecord{Launches: []gateslot.PackageLaunch{launch}}}
	failed := tierResult{record: gateslot.RunRecord{Launches: []gateslot.PackageLaunch{launch, launch}, ExitCode: 1}}
	pressured := tierResult{record: failed.record, slicePressure: true}
	tests := []struct {
		name         string
		copies       []tierResult
		wantExit     int
		wantOutcome  string
		wantLaunches int
		wantPressure bool
	}{
		{"APassedAndAFailedCopy", []tierResult{passed, failed}, 1, "failed", 3, false},
		{"EveryCopyUnderSlicePressure", []tierResult{pressured, pressured}, 1, "failed", 4, true},
		{"ASlicePressureCopyAfterAPassedOne", []tierResult{passed, pressured}, 1, "failed", 3, true},
		{"ASlicePressureCopyBesideAFailedOne", []tierResult{pressured, failed}, 1, "failed", 4, false},
		{"AFailedCopyBeforeASlicePressureOne", []tierResult{failed, pressured}, 1, "failed", 4, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			merged := mergeCopies(tt.copies)

			if got := len(merged.record.Launches); got != tt.wantLaunches {
				t.Errorf("merged launches = %d; want the copies' launches summed to %d", got, tt.wantLaunches)
			}
			if merged.record.ExitCode != tt.wantExit || merged.record.Outcome != tt.wantOutcome || len(merged.copies) != len(tt.copies) {
				t.Errorf("merged record = exit %d, outcome %q, %d copies; want exit %d, %q, and every copy kept", merged.record.ExitCode, merged.record.Outcome, len(merged.copies), tt.wantExit, tt.wantOutcome)
			}
			if merged.slicePressure != tt.wantPressure {
				t.Errorf("merged slicePressure = %v; want %v", merged.slicePressure, tt.wantPressure)
			}
		})
	}

	unread := func(packages ...string) []gateslot.MissingPeaks {
		return []gateslot.MissingPeaks{{Reason: "unread", Packages: packages}}
	}
	merged := mergeCopies([]tierResult{
		{record: gateslot.RunRecord{PackagePeaks: []gateslot.PackagePeak{{Package: "m/a", PeakMB: 5}, {Package: "m/b", PeakMB: 9}}, MissingPeaks: unread("m/c", "m/d")}},
		{record: gateslot.RunRecord{PackagePeaks: []gateslot.PackagePeak{{Package: "m/a", PeakMB: 7}, {Package: "m/c", PeakMB: 3}}, MissingPeaks: unread("m/b", "m/d")}},
	})
	want := []gateslot.PackagePeak{{Package: "m/a", PeakMB: 7}, {Package: "m/b", PeakMB: 9}, {Package: "m/c", PeakMB: 3}}
	if !reflect.DeepEqual(merged.record.PackagePeaks, want) || !reflect.DeepEqual(merged.record.MissingPeaks, unread("m/d")) {
		t.Errorf("merged peaks = %+v, missing %+v; want the highest of any copy, %+v, and only m/d missing", merged.record.PackagePeaks, merged.record.MissingPeaks, want)
	}
}

func TestTierRun_PrebuildsLymOnceAndNotesItsLoss(t *testing.T) {
	// Do not make this test or its subtests parallel:
	// a fork in a parallel test could hold the stand-in go binary's write handle open while the test runs it.
	tiergate.Require(t, 0)
	if runtime.GOOS == "windows" {
		t.Skip("the tier command and the stand-in go binary are POSIX shell scripts")
	}

	tests := []struct {
		name string
		// command exits 0 only when it sees the prebuilt-binary variable as the row expects.
		// A row that removes the binary exits non-zero instead.
		command string
		targets []string
		// copies is the number of copies run; 0 runs the tier once, outside the copies path.
		copies     int
		wantBuilds int
		// wantLost is whether the run fails and notes that its binary vanished.
		wantLost bool
	}{
		{
			name:       "BothCopiesShareOneBuild",
			command:    fmt.Sprintf(`test -e "$%s"`, gateslot.PrebuiltLymEnv),
			copies:     2,
			wantBuilds: 1,
		},
		{
			name:    "TargetsWhoseTestsDoNotUseItBuildNone",
			command: fmt.Sprintf(`test -z "$%s" && : {targets}`, gateslot.PrebuiltLymEnv),
			targets: []string{"./plain"},
			copies:  2,
		},
		{
			name:       "ARunThatLosesTheBinaryNotesIt",
			command:    fmt.Sprintf(`rm -f "$%s"; false`, gateslot.PrebuiltLymEnv),
			wantBuilds: 1,
			wantLost:   true,
		},
		{
			name:       "CopiesThatLoseTheBinaryNoteIt",
			command:    fmt.Sprintf(`rm -f "$%s"; false`, gateslot.PrebuiltLymEnv),
			copies:     2,
			wantBuilds: 1,
			wantLost:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			builds := filepath.Join(dir, "builds")
			goBinary := filepath.Join(dir, "go")
			// The build's arguments are `build -C <root> -p <n> -trimpath -o <bin> ./cmd/lym`, so $8 is the binary's path.
			script := fmt.Sprintf("#!/bin/sh\necho built >> %q\n: > \"$8\"\n", builds)
			if err := os.WriteFile(goBinary, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			// A root without cmd/lym builds nothing.
			for _, sub := range []string{filepath.Join("cmd", "lym"), "plain"} {
				if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "plain", "plain_test.go"), []byte("package plain\n\nimport \"testing\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: tt.command, Counter: counterGoJSON, TimeoutMin: 1, PrebuiltLym: true},
				invocations: []invocation{{dir: dir, targets: tt.targets}},
			}
			request := testRequest{
				root: dir, goBinary: goBinary, stderr: io.Discard, copiesRun: tt.copies, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay,
			}

			env := []string{"PATH=" + os.Getenv("PATH")}
			var result tierResult
			if tt.copies > 0 {
				result = runTierCopies(context.Background(), run, env, request)
			} else {
				result = runTierCommands(context.Background(), io.Discard, run, env, request)
			}

			if result.refusal != "" || (result.record.ExitCode != 0) != tt.wantLost || len(result.copies) != tt.copies {
				t.Fatalf("tier run = refusal %q, exit %d, %d copies, log %q; want %d copies, failed %t", result.refusal, result.record.ExitCode, len(result.copies), result.log, tt.copies, tt.wantLost)
			}
			if _, lost := gateslot.FindPrebuiltLostNotice(string(result.log)); lost != tt.wantLost || result.prebuiltLost != tt.wantLost {
				t.Errorf("tier run log = %q, prebuiltLost %t; want the prebuilt-lost notice and the mark %t", result.log, result.prebuiltLost, tt.wantLost)
			}
			content, err := os.ReadFile(builds)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if got := strings.Count(string(content), "built"); got != tt.wantBuilds {
				t.Errorf("builds = %d; want %d", got, tt.wantBuilds)
			}
		})
	}
}
