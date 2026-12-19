// startheap_integration_test.go heap-profiles the start of every waiting command of the built lym binary.
// Each such command, found by its annotation in one walk of newRoot(), writes its start heap report and exits.
// Its tests run at tier1 per the Test Tier Purity Invariant.

package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startHeapInuseBudget is the most heap a waiting command may hold in use at the start of its verb.
// Every waiting command held under 5 MiB when the budget was set.
const startHeapInuseBudget = 8 << 20

// startHeapRunTimeout bounds one waiting command's run to its report.
const startHeapRunTimeout = 2 * time.Minute

// startHeapTopPackages is how many packages the logged attribution of the start heap names.
const startHeapTopPackages = 15

// lymModulePrefix opens the function name of every function of this repository's modules.
const lymModulePrefix = "github.com/Knatte18/"

// TestWaitingProcesses_StartHeapStaysWithinBudget runs every waiting command of the built binary to its heap report.
// It logs each command's figures.
// It fails a command that writes no report or holds more heap in use than startHeapInuseBudget.
// Every waiting command loads the same packages at start, so one of them runs again under a profile rate of one byte.
// That run logs the packages its live heap was allocated in.
func TestWaitingProcesses_StartHeapStaysWithinBudget(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)
	dir := t.TempDir()
	commands := waitingCommandArgs(newRoot())
	var lines []string
	for i, args := range commands {
		report, err := runStartHeapReport(bin, dir, strconv.Itoa(i), args)
		if err != nil {
			t.Error(err)
			continue
		}
		if report.HeapInuseBytes > startHeapInuseBudget {
			t.Errorf("lym %s: heap in use at start = %d bytes; want at most %d", strings.Join(args, " "), report.HeapInuseBytes, startHeapInuseBudget)
		}
		lines = append(lines, fmt.Sprintf("%s: anonymous %d KiB, heap in use %d KiB, live %d KiB, runtime sys %d KiB",
			report.Command, report.AnonymousKiB, report.HeapInuseBytes>>10, report.HeapAllocBytes>>10, report.SysBytes>>10))
	}
	t.Logf("start heap of each waiting command:\n%s", strings.Join(lines, "\n"))
	profiled, err := runStartHeapReport(bin, dir, "profiled", commands[0], "GODEBUG=memprofilerate=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("live heap of %s at start by package: %s", profiled.Command, topPackages(inuseBytesByPackage(profiled.Profile), startHeapTopPackages))
}

// runStartHeapReport runs the waiting command args of bin in dir to its start heap report, with env added.
// name names the report's file in dir.
func runStartHeapReport(bin, dir, name string, args []string, env ...string) (startHeapReport, error) {
	reportPath := filepath.Join(dir, name+".json")
	output, code, err := lymbin.RunWithEnv(bin, dir, append(env, startHeapReportEnv+"="+reportPath), startHeapRunTimeout, args...)
	data, readErr := os.ReadFile(reportPath)
	if err != nil || code != 0 || readErr != nil {
		return startHeapReport{}, fmt.Errorf("lym %s: exit %d, %v, report %v; want exit 0 and a start heap report; output:\n%s", strings.Join(args, " "), code, err, readErr, output)
	}
	var report startHeapReport
	if err := json.Unmarshal(data, &report); err != nil {
		return startHeapReport{}, fmt.Errorf("lym %s: decode the start heap report: %w", strings.Join(args, " "), err)
	}
	return report, nil
}

// waitingCommandArgs returns the argument vector of every waiting command under root, each command once.
// A command's positional arguments and required flags get placeholder values its validation passes.
func waitingCommandArgs(root *cobra.Command) [][]string {
	var all [][]string
	seen := map[string]bool{}
	walkCommands(root, func(cmd *cobra.Command) {
		if cmd.Annotations[clihelp.WaitingProcessAnnotation] != clihelp.AnnotationEnabled || seen[cmd.CommandPath()] {
			return
		}
		seen[cmd.CommandPath()] = true
		all = append(all, append(append(argsFor(cmd), placeholderArgs(cmd)...), requiredFlagArgs(cmd)...))
	})
	return all
}

// placeholderArgs returns the fewest placeholder positional arguments cmd's argument validation accepts.
func placeholderArgs(cmd *cobra.Command) []string {
	var args []string
	for cmd.Args != nil && cmd.Args(cmd, args) != nil && len(args) < 4 {
		args = append(args, "placeholder")
	}
	return args
}

// requiredFlagArgs returns a flag argument with a value of the flag's type for each flag cmd marks required.
func requiredFlagArgs(cmd *cobra.Command) []string {
	values := map[string]string{"bool": "true", "int": "0", "duration": "1s"}
	var args []string
	cmd.Flags().VisitAll(func(flag *pflag.Flag) {
		if slices.Contains(flag.Annotations[cobra.BashCompOneRequiredFlag], "true") {
			args = append(args, "--"+flag.Name+"="+cmp.Or(values[flag.Value.Type()], "placeholder"))
		}
	})
	return args
}

// inuseBytesByPackage sums the in-use bytes of a legacy text heap profile by the package that allocated them.
// A record goes to its innermost frame in this repository's modules.
// A record with no such frame goes to its innermost frame outside the runtime.
func inuseBytesByPackage(profile string) map[string]int64 {
	sums := map[string]int64{}
	var inuse int64
	var attributed string
	var fallback string
	flush := func() {
		if inuse > 0 {
			sums[cmp.Or(attributed, fallback, "runtime")] += inuse
		}
		inuse, attributed, fallback = 0, "", ""
	}
	for _, line := range strings.Split(profile, "\n") {
		switch {
		case strings.HasPrefix(line, "# runtime.MemStats"):
			flush()
			return sums
		case strings.HasPrefix(line, "#\t0x"):
			fields := strings.Split(line, "\t")
			if len(fields) < 3 {
				continue
			}
			function, _, _ := strings.Cut(fields[2], "+")
			if attributed == "" && strings.HasPrefix(function, lymModulePrefix) {
				attributed = packageOfFunction(function)
			}
			if fallback == "" && !strings.HasPrefix(function, "runtime.") {
				fallback = packageOfFunction(function)
			}
		case strings.Contains(line, " @ ") && !strings.HasPrefix(line, "heap profile:"):
			flush()
			counts, _, _ := strings.Cut(line, " [")
			if _, bytesText, found := strings.Cut(counts, ": "); found {
				inuse, _ = strconv.ParseInt(strings.TrimSpace(bytesText), 10, 64)
			}
		}
	}
	flush()
	return sums
}

// packageOfFunction returns the import path of the package a fully qualified function name belongs to.
func packageOfFunction(function string) string {
	slash := strings.LastIndex(function, "/")
	dot := strings.Index(function[slash+1:], ".")
	if dot < 0 {
		return function
	}
	return function[:slash+1+dot]
}

// topPackages renders the n packages of sums holding the most bytes, largest first, each with its KiB.
func topPackages(sums map[string]int64, n int) string {
	packages := make([]string, 0, len(sums))
	for name := range sums {
		packages = append(packages, name)
	}
	slices.SortFunc(packages, func(a, b string) int { return cmp.Or(cmp.Compare(sums[b], sums[a]), cmp.Compare(a, b)) })
	var parts []string
	for _, name := range packages[:min(n, len(packages))] {
		parts = append(parts, fmt.Sprintf("%s %d KiB", strings.TrimPrefix(name, lymModulePrefix), sums[name]>>10))
	}
	return strings.Join(parts, ", ")
}
