//go:build unix

// heapsignal_unix.go makes a waiting process write its heap report beside its trace file each time it gets SIGUSR1,
// so an operator can see what a live long-lived process keeps.

package main

import (
	"encoding/json"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// installHeapReportSignal makes a waiting cmd write its heap report on each SIGUSR1.
// Each report replaces the one before it.
// Any other command keeps the signal's default action.
func installHeapReportSignal(cmd *cobra.Command) {
	if cmd.Annotations[clihelp.WaitingProcessAnnotation] != clihelp.AnnotationEnabled {
		return
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1)
	command := cmd.CommandPath()
	go func() {
		for range signals {
			writeHeapReportBesideTrace(command)
		}
	}()
}

// writeHeapReportBesideTrace writes the process's heap report beside its trace file.
// A process with no trace file, or one whose report cannot be written, logs a warning and writes nothing.
func writeHeapReportBesideTrace(command string) {
	trace := logger.TraceFile()
	if trace == "" {
		logger.Warn("lym: the process has no trace file, so its heap report is not written")
		return
	}
	path := trace + logger.HeapReportFileSuffix
	data, err := json.Marshal(measureHeap(command))
	if err == nil {
		err = fsx.AtomicWriteBytes(path, data)
	}
	if err != nil {
		logger.Warn("lym: could not write the heap report", "path", path, "cause", err)
		return
	}
	logger.Info("lym: wrote the heap report", "path", path)
}
