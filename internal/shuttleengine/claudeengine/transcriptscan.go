// transcriptscan.go finds and reads a session's transcript files:
// the transcript a hook payload names, its lines from the newest back, and the transcripts of its subagents.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// transcriptPathOf returns the transcript_path of a hook or status line payload.
// It is empty when the payload names none or does not decode.
func transcriptPathOf(payload []byte) string {
	var named struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if json.Unmarshal(payload, &named) != nil {
		return ""
	}
	return named.TranscriptPath
}

// openTranscript opens the transcript at path, which the caller closes, and returns its file information.
// It reports false for a file that does not open or stat, and so for an empty path.
func openTranscript(path string) (*os.File, fs.FileInfo, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, false
	}
	return file, info, true
}

// scanTranscript calls scan with the complete lines of a tail of the transcript at path, then of longer tails.
// Each call's data holds the earlier call's lines again.
// The calls end once scan returns true or the tail is the whole file.
// It returns the transcript's modification time, or false without a call when the file does not open.
func scanTranscript(path string, scan func(data []byte) bool) (modified time.Time, ok bool) {
	file, info, ok := openTranscript(path)
	if !ok {
		return time.Time{}, false
	}
	defer file.Close()
	readBackward(file, info.Size(), initialReadChunk, scan)
	return info.ModTime(), true
}

// linesBackward yields the JSONL lines of data decoded into Line, from the last to the first.
// Blank lines and lines that do not decode are left out.
func linesBackward[Line any](data []byte) iter.Seq[Line] {
	return func(yield func(Line) bool) {
		for end := len(data); end > 0; {
			start := bytes.LastIndexByte(data[:end], '\n') + 1
			raw := bytes.TrimSpace(data[start:end])
			end = start - 1
			var line Line
			if len(raw) == 0 || json.Unmarshal(raw, &line) != nil {
				continue
			}
			if !yield(line) {
				return
			}
		}
	}
}

// subagentsDirOf returns the subagents directory of the session whose own transcript is at transcriptPath.
// It holds the transcripts of the session's subagents and forks.
func subagentsDirOf(transcriptPath string) string {
	return filepath.Join(strings.TrimSuffix(transcriptPath, ".jsonl"), subagentsDirName)
}

// subagentFile is one transcript in a session's subagents directory.
type subagentFile struct {
	fs.DirEntry
	path string
}

// subagentTranscripts returns the transcripts in the subagents directory dir, by name.
// Any entry named as a transcript counts, a symbolic link too, except a directory.
// A missing directory holds none.
func subagentTranscripts(dir string) ([]subagentFile, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []subagentFile
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
			files = append(files, subagentFile{DirEntry: entry, path: filepath.Join(dir, entry.Name())})
		}
	}
	return files, nil
}

// regularSubagentTranscripts returns the transcripts in the subagents directory dir that are regular files, by name.
// A directory that does not read holds none.
func regularSubagentTranscripts(dir string) []subagentFile {
	files, err := subagentTranscripts(dir)
	if err != nil {
		return nil
	}
	var regular []subagentFile
	for _, file := range files {
		if file.Type().IsRegular() {
			regular = append(regular, file)
		}
	}
	return regular
}

// initialReadChunk is the size of the first backward read.
const initialReadChunk = 64 * 1024

// readBackward calls scan with the complete lines of a tail of the size bytes of r.
// The first tail is chunk bytes long, and each later one is longer.
// Each call's data holds the earlier call's lines again.
// The calls end once scan returns true or the tail is the whole file.
func readBackward(r io.ReaderAt, size int64, chunk int, scan func(data []byte) bool) {
	if chunk < 1 {
		chunk = 1
	}
	window := int64(chunk)
	for {
		start := size - window
		if start < 0 {
			start = 0
		}
		buf := make([]byte, size-start)
		if _, err := r.ReadAt(buf, start); err != nil && err != io.EOF {
			return
		}
		if start > 0 {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 {
				buf = nil
			} else {
				buf = buf[nl+1:]
			}
		}
		if scan(buf) || start == 0 {
			return
		}
		window *= 2
	}
}
