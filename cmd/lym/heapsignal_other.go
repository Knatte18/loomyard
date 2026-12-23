//go:build !unix

// heapsignal_other.go holds the heap report signal's stand-in on a system with no SIGUSR1.

package main

import "github.com/spf13/cobra"

// installHeapReportSignal does nothing: the system has no SIGUSR1 to ask a process for its heap report.
func installHeapReportSignal(*cobra.Command) {}
