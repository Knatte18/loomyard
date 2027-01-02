// daemonwakeups_test.go forbids unexcused sub-second duration literals and `MS`/`Ms` constants in unboundedWaitFiles,
// and `time.NewTicker` and `time.Tick` in production files outside them.
// A computed period, or a sleep loop in a file outside the list, is left to review.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// unboundedWaitFiles lists the module-relative, slash-separated files holding an unbounded wait or its driving loop.
var unboundedWaitFiles = []string{
	"internal/reedengine/watchloop.go",
	"internal/reedengine/namerepair.go",
	"internal/reedcli/watchdog.go",
	"internal/reedcli/barpush.go",
	"internal/orchengine/watchloop.go",
	"internal/orchengine/dobbywatch.go",
	"internal/orchcli/dobbywatch.go",
	"internal/dobbyengine/loop.go",
	"internal/hubview/run.go",
	"internal/battenshed/land.go",
	"internal/battenshed/primelockwait.go",
	"internal/battenshed/primewaits.go",
	"internal/actionengine/runner.go",
	"internal/actioncli/hub.go",
	"internal/pawlengine/beamawait.go",
	"internal/parentlock/acquire.go",
	"internal/sheddriver/drive.go",
	"internal/gaterun/watchdog.go",
	"internal/gaterun/memoryguard.go",
	"internal/gatecli/detachrun.go",
	"internal/gatecli/detachfront.go",
	"internal/gatecli/farmchoice.go",
	"internal/gatecli/farmthrottle.go",
	"internal/gatecli/farmlistenerstart.go",
	"internal/gatecli/tempspace.go",
	"internal/hibernateengine/watch.go",
	"internal/driftengine/wait.go",
	"internal/driftengine/spawn.go",
	"internal/pauserecord/hold.go",
	"internal/shuttleengine/wait.go",
	"internal/shuttleengine/gateboundary.go",
	"internal/shuttleengine/startup.go",
	"internal/shuttleengine/liveness.go",
	"internal/shuttleengine/turnendpoll.go",
	"internal/shuttleengine/shellwait.go",
	"internal/shuttleengine/finalize.go",
	"internal/shuttleengine/clock.go",
	"internal/shuttleengine/loadturn.go",
	"internal/shuttleengine/accountroom.go",
	"internal/verifytree/verify.go",
	"internal/verifytree/farmwait.go",
	"internal/runpusher/run.go",
	"internal/hostwait/hostwait.go",
	"internal/shedverbs/status.go",
	"internal/shedverbs/loopwait.go",
	"internal/shedverbs/loop.go",
	"internal/shedverbs/loopwatchdog.go",
	"internal/statuspane/pane.go",
	"internal/creelengine/deliver.go",
	"internal/creelengine/sweep.go",
	"internal/creelengine/machinemail.go",
	"internal/creelengine/chase.go",
	"internal/creelengine/outbound.go",
	"internal/creelengine/server.go",
	"internal/creelengine/client.go",
	"internal/slackengine/relay.go",
	"internal/slackengine/bridgepoll.go",
	"internal/slackengine/holder.go",
	"internal/landingshed/finalize_hold.go",
	"internal/landingshed/finalize_outage.go",
	"internal/landingshed/finalize_stand.go",
	"internal/loomcli/parkwait.go",
	"internal/loomcli/validateprogress.go",
	"lymnet/farmwire/heartbeat.go",
	"lymnet/farmserve/connection.go",
	"lymnet/farmserve/entry.go",
	"lymnet/farmserve/farmsocket.go",
	"lymnet/farmserve/peerservice.go",
	"lymnet/farmserve/freespace.go",
	"lymnet/farmserve/gamingfollow.go",
	"lymnet/farmlisten/accept.go",
	"lymnet/farmlisten/drain.go",
	"lymnet/farmlisten/socket.go",
	"lymnet/farmserve/installedrelease.go",
	"lymnet/peerservice/discovery.go",
	"lymnet/peerservice/farmkeep.go",
	"lymnet/peerservice/link.go",
	"lymnet/peerservice/multicast.go",
	"lymnet/peerservice/sshlink.go",
	"internal/viewcli/open.go",
	"internal/fabriccli/anchor.go",
	"internal/testkit/costkit/costkit.go",
}

// oneShotMarker opens the comment that lets a sub-second literal through on its own line, followed by the reason.
const oneShotMarker = "//lym:one-shot"

// subSecondWakeFindings returns one message per unexcused sub-second value in the Go source data:
// a duration literal, or a `MS` or `Ms` integer constant, on a line without a reasoned `//lym:one-shot` marker.
func subSecondWakeFindings(filename string, data []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, data, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	reasons := map[int]string{}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if _, reason, ok := strings.Cut(comment.Text, oneShotMarker); ok {
				reasons[fset.Position(comment.Slash).Line] = strings.TrimSpace(reason)
			}
		}
	}

	var findings []string
	report := func(pos token.Pos, what string) {
		position := fset.Position(pos)
		reason, annotated := reasons[position.Line]
		switch {
		case annotated && reason != "":
		case annotated:
			findings = append(findings, fmt.Sprintf("%s: %s carries %s with no reason; a reason is required", position, what, oneShotMarker))
		default:
			findings = append(findings, fmt.Sprintf("%s: sub-second %s; raise it to a second or more, or annotate the line with `%s <reason>`", position, what, oneShotMarker))
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.BinaryExpr:
			if node.Op != token.MUL {
				return true
			}
			literal, scale, ok := splitLiteralAndScale(node.X, node.Y)
			selector, isSelector := scale.(*ast.SelectorExpr)
			if !ok || !isSelector {
				return true
			}
			pkg, isIdent := selector.X.(*ast.Ident)
			nanos := scaleInNanoseconds(selector.Sel.Name)
			count, parseErr := strconv.ParseFloat(literal.Value, 64)
			if isIdent && pkg.Name == "time" && nanos > 0 && parseErr == nil && count*nanos < 1e9 {
				report(node.Pos(), fmt.Sprintf("duration %s * time.%s", literal.Value, selector.Sel.Name))
			}
		case *ast.GenDecl:
			if node.Tok != token.CONST {
				return true
			}
			for _, spec := range node.Specs {
				valueSpec := spec.(*ast.ValueSpec)
				for i, name := range valueSpec.Names {
					if !strings.HasSuffix(name.Name, "MS") && !strings.HasSuffix(name.Name, "Ms") {
						continue
					}
					if i >= len(valueSpec.Values) {
						continue
					}
					literal, isLiteral := valueSpec.Values[i].(*ast.BasicLit)
					if !isLiteral || literal.Kind != token.INT {
						continue
					}
					if value, parseErr := strconv.Atoi(literal.Value); parseErr == nil && value < 1000 {
						report(name.Pos(), fmt.Sprintf("millisecond constant %s = %s", name.Name, literal.Value))
					}
				}
			}
		}
		return true
	})
	return findings, nil
}

// tickerCallPositions returns the position of every time.NewTicker and time.Tick call in file.
func tickerCallPositions(fset *token.FileSet, file *ast.File) []string {
	var positions []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, isIdent := selector.X.(*ast.Ident); isIdent && pkg.Name == "time" && (selector.Sel.Name == "NewTicker" || selector.Sel.Name == "Tick") {
			positions = append(positions, fset.Position(call.Pos()).String())
		}
		return true
	})
	return positions
}

//lym:guard
//lym:only darn-guards finalize
func TestDaemonWakeups_UnboundedWaitsStayAboveTheFloor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("detector", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			src  string
			// want is a substring of the one expected finding; empty means none.
			want string
		}{
			{"millisecond literal below a second", "const d = 200 * time.Millisecond\n", "sub-second duration 200 * time.Millisecond"},
			{"millisecond literal reversed", "const d = time.Millisecond * 200\n", "sub-second duration"},
			{"microsecond multiple", "const d = 5 * time.Microsecond\n", "sub-second duration 5 * time.Microsecond"},
			{"nanosecond multiple", "const d = 5 * time.Nanosecond\n", "sub-second duration 5 * time.Nanosecond"},
			{"a thousand milliseconds", "const d = 1000 * time.Millisecond\n", ""},
			{"seconds", "const d = 2 * time.Second\n", ""},
			{"computed milliseconds", "func f(n int) time.Duration { return time.Duration(n) * time.Millisecond }\n", ""},
			{"MS constant below a thousand", "const pollMS = 250\n", "sub-second millisecond constant pollMS = 250"},
			{"Ms constant below a thousand", "const pollMs = 999\n", "sub-second millisecond constant pollMs = 999"},
			{"MS constant at a thousand", "const pollMS = 1000\n", ""},
			{"name not ending in MS", "const forms = 5\n", ""},
			{"annotated with a reason", "const d = 200 * time.Millisecond //lym:one-shot bounded retry\n", ""},
			{"bare annotation", "const d = 200 * time.Millisecond //lym:one-shot\n", "a reason is required"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				findings, err := subSecondWakeFindings(tt.name+".go", []byte("package p\n\nimport \"time\"\n\n"+tt.src))
				if err != nil {
					t.Fatal(err)
				}
				if tt.want == "" {
					if len(findings) != 0 {
						t.Errorf("findings = %q; want none", findings)
					}
					return
				}
				if len(findings) != 1 || !strings.Contains(findings[0], tt.want) {
					t.Errorf("findings = %q; want one containing %q", findings, tt.want)
				}
			})
		}
	})

	t.Run("declared files hold no unannounced sub-second wake", func(t *testing.T) {
		t.Parallel()
		root := scankit.Root(t)
		for _, rel := range unboundedWaitFiles {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				t.Errorf("declared unbounded-wait file %s is unreadable: %v; fix the list in cmd/lym/daemonwakeups_test.go", rel, err)
				continue
			}
			findings, err := subSecondWakeFindings(rel, data)
			if err != nil {
				t.Errorf("%s: %v", rel, err)
			}
			for _, finding := range findings {
				t.Errorf("an unbounded wait wakes at most once a second: %s", finding)
			}
		}
	})

	t.Run("tickers stay in declared files", func(t *testing.T) {
		t.Parallel()
		var failures []string
		scanned := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots()}, func(f *scankit.File) {
			if slices.Contains(unboundedWaitFiles, f.Rel) {
				return
			}
			file := f.AST(t, scankit.SharedMode)
			for _, position := range tickerCallPositions(f.FileSet(), file) {
				failures = append(failures, fmt.Sprintf("%s: time.NewTicker or time.Tick outside the declared unbounded-wait files; list the loop in unboundedWaitFiles in cmd/lym/daemonwakeups_test.go, or explain it there, in the same commit", position))
			}
		})
		scankit.RequireFloor(t, scanned, 200, "daemon wakeups ticker scan")
		if len(failures) > 0 {
			t.Errorf("undeclared unbounded waits:\n%s", strings.Join(failures, "\n"))
		}
	})
}
