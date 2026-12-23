// startheap.go writes the start heap report of a waiting process: what it holds live once the root pre-run is done.
// A heap-profile test reads the report of every waiting command.
// The file also measures the heap report that both the start report and the report on a signal write.

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
)

// startHeapReportEnv names the file a waiting command writes its start heap report to.
// A process that finds it set writes the report once the root pre-run is done and exits 0 without running its verb.
// A process whose root pre-run reads it also unsets it, so no child of that process inherits it.
const startHeapReportEnv = "LYM_START_HEAP_REPORT"

// heapReport is what a process holds live at the moment it measures itself, after two collections.
type heapReport struct {
	// Command is the command's path, the root's name first.
	Command string `json:"command"`
	// HeapInuseBytes is the heap spans' bytes in use.
	HeapInuseBytes uint64 `json:"heap_inuse_bytes"`
	// HeapAllocBytes is the bytes of the heap objects still reachable.
	HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	// SysBytes is all the memory the Go runtime has obtained from the operating system.
	SysBytes uint64 `json:"sys_bytes"`
	// AnonymousKiB is the process's anonymous memory as the kernel counts it, or -1 where the kernel does not report it.
	AnonymousKiB int64 `json:"anonymous_kib"`
	// Profile is the heap profile in Go's legacy text form, its in-use figures as of the last collection.
	Profile string `json:"profile"`
}

// writeStartHeapReportAndExit writes the start heap report of a waiting cmd and exits.
// It does so only when startHeapReportEnv names a file.
// It returns at once for any other command, or when the variable is unset.
// A report that cannot be written is said on stderr, and the process exits 1.
func writeStartHeapReportAndExit(cmd *cobra.Command) {
	path := os.Getenv(startHeapReportEnv)
	// A child that inherited the variable would exit 0 without running its verb.
	_ = os.Unsetenv(startHeapReportEnv)
	if path == "" || cmd.Annotations[clihelp.WaitingProcessAnnotation] != clihelp.AnnotationEnabled {
		return
	}
	data, err := json.Marshal(measureHeap(cmd.CommandPath()))
	if err == nil {
		err = os.WriteFile(path, data, 0o644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "lym: write the start heap report %s: %v\n", path, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// measureHeap collects twice, so the heap profile's in-use figures describe what stays live, and reads the figures.
func measureHeap(command string) heapReport {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	var profile bytes.Buffer
	_ = pprof.Lookup("heap").WriteTo(&profile, 1)
	return heapReport{
		Command:        command,
		HeapInuseBytes: stats.HeapInuse,
		HeapAllocBytes: stats.HeapAlloc,
		SysBytes:       stats.Sys,
		AnonymousKiB:   anonymousKiB(),
		Profile:        profile.String(),
	}
}

// anonymousKiB reads the process's anonymous memory from the kernel's rollup of its mappings, or -1 when it cannot.
func anonymousKiB() int64 {
	file, err := os.Open("/proc/self/smaps_rollup")
	if err != nil {
		return -1
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 3 && fields[0] == "Anonymous:" && fields[2] == "kB" {
			if kib, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				return kib
			}
		}
	}
	return -1
}
