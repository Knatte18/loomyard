// cloexec_windows.go stands in where file descriptors do not pass to the programs a process starts.

package farmserve

// closeOnExec does nothing: Windows hands a started program no numbered file descriptor.
func closeOnExec(int) {}
