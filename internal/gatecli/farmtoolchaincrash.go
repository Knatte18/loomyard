// farmtoolchaincrash.go tells a crash of a Go toolchain program in a farm run, which judges no code, from a failed run.

package gatecli

import (
	"cmp"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/lymnet/farmwire"
)

// goFaultMarkers are the lines the Go runtime prints as a program it runs dies on a fault or a fatal signal.
var goFaultMarkers = []string{
	"unexpected fault address",
	"fatal error: fault",
	"unexpected signal during runtime execution",
	"[signal SIGSEGV",
	"[signal SIGBUS",
	"panic: ",
}

// compilerPanic finds the error the Go compiler reports at a source position when it panicked while compiling there.
// An internal compiler error that names no panic is the compiler's own refusal of the code.
var compilerPanic = regexp.MustCompile(`internal compiler error: [^\n]*\bpanic\b`)

// toolchainFrames are fragments of the stack frames of the Go compiler, linker, assembler and vet tool.
// Their packages are internal to the Go distribution, so no frame of the code under test holds one.
// The vet tool's is the distribution's vendored copy of the analysis packages:
// code under test may import `go/types` and the analysis module itself, whose frames lack the `cmd/vendor/` prefix.
var toolchainFrames = []string{
	"cmd/compile/internal/", "cmd/link/internal/", "cmd/asm/internal/", "cmd/internal/obj",
	"cmd/vendor/golang.org/x/tools/go/analysis/",
}

// toolchainCrash returns the fault marker of a run that failed because a Go toolchain program crashed.
// Such a run failed without timing out and failed no test,
// and its log holds a panic the compiler reports of itself,
// or a Go runtime fault or panic line whose own trace holds a stack frame of the compiler, linker, assembler or vet tool.
// Such a crash on one machine says nothing of the code under test.
// It returns "" for any other result, a test binary's own fault included.
func toolchainCrash(result tierResult) string {
	if result.refusal != "" || result.record.ExitCode == 0 || result.record.TimedOut || result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	log := string(result.log)
	if panicked := compilerPanic.FindString(log); panicked != "" {
		return panicked
	}
	for _, marker := range goFaultMarkers {
		for offset := 0; ; {
			found := strings.Index(log[offset:], marker)
			if found < 0 {
				break
			}
			start := offset + found
			trace := faultTrace(log[start:])
			if slices.ContainsFunc(toolchainFrames, func(frame string) bool { return strings.Contains(trace, frame) }) {
				return marker
			}
			offset = start + len(marker)
		}
	}
	return ""
}

// faultTrace returns the start of text, up to the first line that opens a package header or a package result.
// A package header is a go build "# " line, and a package result is a go test "FAIL" or "ok" line.
// It returns all of text when no such line follows.
func faultTrace(text string) string {
	end := len(text)
	for _, opener := range []string{"\n# ", "\nFAIL\t", "\nok  "} {
		if at := strings.Index(text, opener); at >= 0 && at < end {
			end = at
		}
	}
	return text[:end]
}

// markToolchainCrash turns farm into a result that judged no code, whose record carries ToolchainCrash and no test count.
// farm is a run of tier on the farm machine machine in which a program of the Go toolchain toolchain crashed.
// An empty toolchain version is the machine's own.
// marker is the crash line its log holds.
// The line naming the machine and the toolchain goes to stderr, the log and the causes.
func markToolchainCrash(farm *tierResult, stderr io.Writer, tier, machine string, toolchain farmwire.Toolchain, marker string) {
	line := fmt.Sprintf("gate test: %s on the farm has no verdict: a Go toolchain program crashed on the farm machine %s under the toolchain %s (%q in its output), "+
		"which one machine alone does not show to be a fault of the code under test", tier, machine, cmp.Or(toolchain.Version, "that machine has on its PATH"), marker)
	printLine(stderr, line)
	farm.log = append(farm.log, line+"\n"...)
	farm.causes = append(farm.causes, line)
	farm.noVerdict = line
	farm.record.Outcome = gateslot.OutcomeNoVerdict
	farm.record.ToolchainCrash = true
	farm.record.Discovered, farm.record.Passed, farm.record.Failed, farm.record.Skipped = 0, 0, 0, 0
	farm.record.Launches, farm.record.PackagePeaks = nil, nil
	farm.record.MissingPeaks = []gateslot.MissingPeaks{{Reason: peakNoVerdict}}
}
