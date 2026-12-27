// looptraces.go finds the trace files a loop's child step left and copies its lines for the stop.

package shedverbs

import (
	"bytes"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/logger"
)

// traceFilesOf lists the trace files of the child under traceID, those that can be listed.
func traceFilesOf(loop LoopSpec, traceID string) []string {
	return listTraceFiles(loop.TraceFiles, traceID)
}

// listTraceFiles returns what list finds under traceID, also beside an error, which it only logs.
// A nil list finds nothing.
func listTraceFiles(list func(traceID string) ([]string, error), traceID string) []string {
	if list == nil {
		return nil
	}
	files, err := list(traceID)
	if err != nil {
		logger.Warn("shed: loop could not list a child's trace files", "trace_id", traceID, "error", err.Error())
	}
	return files
}

// interruptedTraceFile returns the first trace file of the child under traceID.
// Without one it returns the child's captured stderr, or "" when that is empty too.
// A child that died before its logger wrote leaves no trace, and its stderr then holds what it said.
func interruptedTraceFile(loop LoopSpec, traceID string) string {
	if files := traceFilesOf(loop, traceID); len(files) > 0 {
		return files[0]
	}
	if loop.StopFiles == nil {
		return ""
	}
	_, stderrPath := loop.StopFiles(traceID)
	if info, err := os.Stat(stderrPath); err != nil || info.Size() == 0 {
		return ""
	}
	return stderrPath
}

// nameKeptTraceFile replaces the trace_file of a child's envelope when the file it names is gone.
// The new name is the first of files, the child's trace files.
// A child that succeeded may have moved its trace into a shared file after it wrote the envelope.
func nameKeptTraceFile(envelope map[string]any, files []string) {
	named, _ := envelope["trace_file"].(string)
	if named == "" || len(files) == 0 {
		return
	}
	if _, err := os.Stat(named); os.IsNotExist(err) {
		envelope["trace_file"] = files[0]
	}
}

// traceContentOf returns what files hold of the trace traceID, joined in order.
// A file that cannot be read is left out.
func traceContentOf(files []string, traceID string) []byte {
	var joined bytes.Buffer
	for _, file := range files {
		data, err := logger.TraceContent(file, traceID)
		if err != nil {
			logger.Warn("shed: loop could not read a trace file to copy", "path", file, "error", err.Error())
			continue
		}
		joined.Write(data)
	}
	return joined.Bytes()
}

// copyTraceFiles writes content, what files hold of one trace, into dest.
// It reports whether a copy was written, which it is not for an empty dest or no files.
func copyTraceFiles(files []string, content []byte, dest string) bool {
	if dest == "" || len(files) == 0 {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		logger.Warn("shed: loop could not create the trace copy directory", "path", dest, "error", err.Error())
		return false
	}
	if err := os.WriteFile(dest, content, 0o644); err != nil {
		logger.Warn("shed: loop could not write the trace copy", "path", dest, "error", err.Error())
		return false
	}
	return true
}
