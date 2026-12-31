// tentstart_test.go guards the gate switch of the tents: what an agent wrote runs where the switch says.
// A production file that starts a program puts each start in a tent through internal/tentrun.
// Any other such file stands in tentStartOutside with the reason its programs run outside.
// The guard counts calls per file, so it does not see a start whose Enter is that of another command in the same file.

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tentStartOutside names the files whose programs run outside a tent, by the reason they do.
var tentStartOutside = map[string][]string{
	"starts lym itself, which puts what it runs in a tent by the same switch": {
		"internal/actioncli/launch.go", "internal/battencli/cli.go", "internal/battencli/wire.go", "internal/beamcli/hubstop.go",
		"internal/beamcli/lymchild.go", "internal/boardengine/spawn.go", "internal/creelcli/spawn.go", "internal/dobbyengine/start.go",
		"internal/driftengine/spawn.go", "internal/fabriccli/anchordeps.go", "internal/fabricengine/remoteteardown.go",
		"internal/fronttask/hub.go", "internal/gatecli/detachfront.go", "internal/gatecli/farmlistenerstart.go",
		"internal/hubgeom/autonomyset.go", "internal/hubview/runaction.go", "internal/kwinplace/child.go", "internal/loomcli/drivewiring.go",
		"internal/loomcli/hardenwiring.go", "internal/loomcli/raddlewiring.go", "internal/machinecli/start.go", "internal/orchcli/spawn.go",
		"internal/pairteardown/sandboxclear.go", "internal/pusherspawn/pusherspawn.go", "internal/reedcli/remove.go",
		"internal/reedengine/spawnwatchdog.go", "internal/sandboxhub/runner.go", "internal/selfexec/identity_unix.go",
		"internal/shedverbs/loopchild.go", "internal/shedverbs/loopkeeper.go", "internal/shedverbs/loopwait.go",
		"internal/slackengine/start.go", "internal/viewcli/open.go",
		scankit.NetworkModuleDir + "/farmserve/modesownuser.go", scankit.NetworkModuleDir + "/farmserve/peerservice.go",
		scankit.NetworkModuleDir + "/farmserve/restart_linux.go",
	},
	"starts a program of the machine or of the operator's own config, which runs nothing out of a worktree": {
		"internal/cleanupcli/subordinatetree_linux.go", "internal/configengine/edit.go", "internal/desktophook/window.go",
		"internal/desktoplauncher/locate_other.go", "internal/githubclient/token.go", "internal/hibernatecli/spawn.go",
		"internal/kwinplace/runner.go", "internal/machinesetup/probe.go", "internal/proc/memorycap_linux.go",
		"internal/proc/processscope_linux.go", "internal/proc/tied.go", "internal/reedcli/attach.go", "internal/reedcli/attach_unix.go",
		"internal/reedengine/buttonclick.go", "internal/reedengine/clipboard.go", "internal/reedengine/lifecycle.go",
		"internal/reedengine/overlay.go", "internal/reedengine/proctree_windows.go", "internal/reedengine/tmuxfloor.go",
		"internal/reportcli/timing.go", "internal/termwindow/termwindow.go", "internal/viewcli/opener_linux.go",
		"internal/viewcli/opener_windows.go", "internal/vscode/launch_linux.go", "internal/vscode/launch_windows.go",
		scankit.NetworkModuleDir + "/spawn/spawn.go",
	},
	"starts git for lym, which commits, and a tent keeps the repository's `.git` locked": {
		"internal/gitexec/gitexec.go", "internal/gitexec/repoconfig.go",
	},
	"starts an agent's engine or a hook of its plugins, which `tent.agents` is for and not the gate switch": {
		"internal/claudecli/machine.go", "internal/shuttleengine/claudeengine/pluginhook.go",
		"internal/shuttleengine/codexengine/capabilities.go", "internal/shuttleengine/codexengine/sandbox.go",
	},
	"asks the go command about the source, which builds and runs none of it": {
		"internal/buildcache/buildcache.go", "internal/gatecli/green.go", "internal/gaterun/sourcekey.go",
		"internal/impactset/listing.go", "internal/impactset/mains.go",
	},
	"builds the shell command of a gate, which its caller puts in a tent": {
		"internal/gaterun/child_unix.go", "internal/gaterun/child_windows.go",
	},
	"runs `lym gate` calls alone, each of which makes its own tent": {"internal/verifytree/verify.go"},
	"runs a command the operator wrote, over landed code": {
		"internal/actionengine/runner.go", "internal/battencli/land.go",
	},
	"runs `go run ./tools/deploy -dev` over the unlanded code of a hardener run's worktree, " +
		"for the .dev-bin lym that the run's live tests start outside a tent anyway": {"internal/hardencli/cli.go"},
	"has `packages.Load` compile the worktree's packages, cgo included, for the plan check, only while the worktree has no gate tent": {
		"internal/planglyph/typesload.go",
	},
	"starts tenter": {"internal/tentengine/camp.go", "internal/tentengine/door.go", "internal/tentengine/tenter.go", "internal/tentcli/become_unix.go"},
	"is a tool or a kit for tests, which no lym command reaches": {
		"cmd/testtiming/prebuild.go", "cmd/testtiming/redundancy.go", "cmd/testtiming/resources.go", "internal/gitkit/gitkit.go",
		"internal/hubforge/hub.go", "internal/testcover/runner.go", "internal/testkit/execkit/execkit.go",
		"internal/testkit/lymbin/farm_linux.go", "internal/testkit/lymbin/lymbin.go", "internal/testkit/testmain/main.go",
		"internal/testkit/tmuxkit/tmuxkit.go", scankit.NetworkModuleDir + "/testkit/farmstart/sshdinit_linux.go",
	},
}

// The calls the guard counts: those that make a command, those that run one made elsewhere, and the one into a tent.
var (
	tentStartMakes = []string{"exec.Command", "exec.CommandContext", "syscall.Exec", "verifyrun.Run", "verifyrun.RunTied", "packages.Load"}
	tentStartRuns  = []string{"gaterun.RunTiedChild", "gaterun.RunAtLowPriority", "RunTiedChild", "RunAtLowPriority"}
)

// startsPastTent reports whether file holds more starts of a program than entries into a tent.
func startsPastTent(file *ast.File) bool {
	var makes, runs, enters int
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := ""
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			name = fun.Name
		case *ast.SelectorExpr:
			if fun.Sel.Name == "Enter" {
				enters++
			}
			if pkg, ok := fun.X.(*ast.Ident); ok {
				name = pkg.Name + "." + fun.Sel.Name
			}
		}
		if slices.Contains(tentStartMakes, name) {
			makes++
		}
		if slices.Contains(tentStartRuns, name) {
			runs++
		}
		return true
	})
	return max(makes, runs) > enters
}

//lym:guard
//lym:only darn-guards finalize
func TestTentStart_EveryStartEntersATentOrSaysWhyNot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for src, want := range map[string]bool{
		"func f() { exec.Command(\"go\", \"test\") }":                                      true,
		"func f() { cmd := exec.Command(\"go\", \"test\"); tent.Enter(ctx, cmd) }":         false,
		"func f() { verifyrun.Run(ctx, line, dir, nil, out) }":                             true,
		"func f() { packages.Load(config, patterns...) }":                                  true,
		"func f() { verifyrun.RunIn(ctx, tent, line, dir, nil, out) }":                     false,
		"func f() { gaterun.RunTiedChild(cmd, delay, nice, 0, nil) }":                      true,
		"func f() { b.tent.Enter(ctx, a); exec.Command(\"a\"); exec.CommandContext(ctx) }": true,
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "f.go", "package p\n"+src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := startsPastTent(file); got != want {
			t.Errorf("startsPastTent(%s) = %v; want %v", src, got, want)
		}
	}

	var outside []scankit.Entry
	for why, files := range tentStartOutside {
		for _, file := range files {
			outside = append(outside, scankit.Entry{Key: file, Why: why})
		}
	}
	allow := scankit.NewAllowlist(outside)
	scanned := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots()}, func(f *scankit.File) {
		if startsPastTent(f.AST(t, scankit.SharedMode)) && !allow.Allowed(f.Rel) {
			t.Errorf("%s starts a program past the tent of the gate switch, so what an agent wrote could run unconfined; "+
				"way forward: call Enter of the worktree's hubgeom.GateTent before the start and End after it, or run the line with verifyrun.RunIn; "+
				"a program that runs nothing an agent can write goes into tentStartOutside with its reason", f.Rel)
		}
	})
	scankit.RequireFloor(t, scanned, spawnObservabilityMinScannedFiles, "tent-start guard")
	allow.RequireNoStale(t)
}
