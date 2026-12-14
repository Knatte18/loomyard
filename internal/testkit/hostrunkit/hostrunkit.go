// Package hostrunkit builds what a test of a git run made on the host for a confined session reads:
// the installed host git policy and Master's transcript.
// It approves no policy and starts nothing.
package hostrunkit

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
)

// masterRecording is the module-relative path of a recorded Master transcript.
// The case.yaml beside it names its source.
const masterRecording = "internal/shuttleengine/claudeengine/testdata/corpus/master-fork-running/transcript.jsonl"

// InstallHostGitPolicy writes the shipped host git policy for the hub at hubPath.
// It returns the config directory it wrote into.
// The policy is not in force until tenter approves it.
func InstallHostGitPolicy(t testing.TB, hubPath string) string {
	t.Helper()
	configDir, err := tenting.HostGitConfigDir(hubPath)
	if err != nil {
		t.Fatalf("hostrunkit: resolve the host git config directory: %v", err)
	}
	writeFile(t, filepath.Join(configDir, "grants.yaml"), read(t, "internal/tenting/hostgitpolicy/grants.yaml"))
	return configDir
}

// TranscriptPath returns the transcript path of the session sessionID run in the directory anchorPath.
// The path lies under the provider's default config directory in home.
func TranscriptPath(home, anchorPath, sessionID string) string {
	project := []byte(anchorPath)
	for i, b := range project {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9') {
			project[i] = '-'
		}
	}
	return filepath.Join(home, ".claude", "projects", string(project), sessionID+".jsonl")
}

// WriteMasterTranscript writes, at TranscriptPath, a Master transcript cut from a recording.
// The cut keeps one turn, which calls no tool.
func WriteMasterTranscript(t testing.TB, home, anchorPath, sessionID string) {
	t.Helper()
	for _, line := range bytes.SplitAfter(read(t, masterRecording), []byte("\n")) {
		if bytes.Contains(line, []byte(`"type":"assistant"`)) && bytes.Contains(line, []byte(`"content":[{"type":"text"`)) {
			writeFile(t, TranscriptPath(home, anchorPath, sessionID), line)
			return
		}
	}
	t.Fatalf("hostrunkit: %s holds no assistant turn of text alone", masterRecording)
}

// read returns the content of the module-relative file rel.
func read(t testing.TB, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(scankit.Root(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("hostrunkit: read %s: %v", rel, err)
	}
	return data
}

// writeFile writes content to path, making its directories.
func writeFile(t testing.TB, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("hostrunkit: make the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("hostrunkit: write %s: %v", path, err)
	}
}
