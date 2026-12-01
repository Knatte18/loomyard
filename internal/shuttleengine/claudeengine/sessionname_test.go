package claudeengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeSessionTranscript writes lines as session sid's transcript under a temp HOME.
// It clears CLAUDE_CONFIG_DIR, so that HOME's config directory is the only one a read finds.
// It returns the workdir the transcript belongs to.
func writeSessionTranscript(t *testing.T, sid string, lines ...string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(claudeConfigDirEnv, "")
	workdir := filepath.Join(t.TempDir(), "work")
	dir := homeProjectDir(t, workdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, sid+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	return workdir
}

// homeProjectDir returns workdir's project directory under the default config directory of the HOME the test set.
func homeProjectDir(t *testing.T, workdir string) string {
	t.Helper()
	home, err := claudeHomeDir()
	if err != nil {
		t.Fatalf("home dir: %v", err)
	}
	return projectDirUnder(filepath.Join(home, claudeConfigDirName, projectsDirName), workdir)
}

func titleLine(title string) string {
	return `{"type":"custom-title","customTitle":"` + title + `"}`
}

const otherLine = `{"type":"assistant","message":{"content":[]}}`

func TestSessionNameDrift(t *testing.T) {
	tiergate.Require(t, 0)
	const want = "tst:slug:worker"
	tests := []struct {
		name  string
		lines []string
		drift bool
	}{
		{"latest title differs", []string{titleLine(want), otherLine, titleLine("other")}, true},
		{"earlier match superseded", []string{titleLine(want), titleLine("renamed")}, true},
		{"latest title matches", []string{titleLine("old"), titleLine(want), otherLine}, false},
		{"no title line", []string{otherLine}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workdir := writeSessionTranscript(t, "sid", tt.lines...)
			if got := New().SessionNameDrift("sid", workdir, want); got != tt.drift {
				t.Errorf("SessionNameDrift = %v, want %v", got, tt.drift)
			}
		})
	}
}

// TestSessionNameDrift_FollowsAGrowingTranscript checks one engine across a transcript's life:
// each step changes the file, then asks again.
func TestSessionNameDrift_FollowsAGrowingTranscript(t *testing.T) {
	tiergate.Require(t, 0)
	const want = "tst:slug:worker"
	padding := strings.Repeat(otherLine+"\n", 8)
	workdir := writeSessionTranscript(t, "sid", titleLine("old"), padding)
	path := filepath.Join(homeProjectDir(t, workdir), "sid.jsonl")

	appendText := func(text string) func(t *testing.T) {
		return func(t *testing.T) {
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err := file.WriteString(text); err != nil {
				t.Fatal(err)
			}
		}
	}
	overwriteEnd := func(text string) func(t *testing.T) {
		return func(t *testing.T) {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err := file.WriteAt([]byte(text), info.Size()-int64(len(text))); err != nil {
				t.Fatal(err)
			}
		}
	}
	// rewriteInPlace keeps the file and changes its content.
	rewriteInPlace := func(text string) func(t *testing.T) {
		return func(t *testing.T) {
			writeFile(t, path, text)
		}
	}
	// keepHead returns the transcript's current head, ending its last line, followed by tail.
	keepHead := func(t *testing.T, tail string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data[:transcriptHeadBytes]) + "\n" + tail
	}
	replaceKeepingHead := func(tail string) func(t *testing.T) {
		return func(t *testing.T) {
			replacement := path + ".new"
			writeFile(t, replacement, keepHead(t, tail))
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
		}
	}
	shrinkKeepingHead := func(tail string) func(t *testing.T) {
		return func(t *testing.T) {
			writeFile(t, path, keepHead(t, tail))
		}
	}
	longPadding := strings.Repeat(otherLine+"\n", 40)

	steps := []struct {
		name   string
		change func(t *testing.T)
		drift  bool
	}{
		{"first read finds an old name", func(*testing.T) {}, true},
		{"appended name is read", appendText(titleLine(want) + "\n"), false},
		{"appended other line keeps the name", appendText(otherLine + "\n"), false},
		{"unterminated last name is read", appendText(titleLine("other")), true},
		{"terminated last name stays read", appendText("\n"), true},
		{"name appended after it is read", appendText(titleLine(want) + "\n"), false},
		{"bytes already read are not read again", overwriteEnd(titleLine("tst:slug:WORKER") + "\n"), false},
		{"unterminated name counts before its line ends", appendText(titleLine("other")), true},
		{"name of a line that ends undecodable is not kept", appendText("x\n"), false},
		// Each of the next three changes differs from what was read in one way only.
		{"file with a rewritten head is read from its start", rewriteInPlace(titleLine("renamed") + "\n" + longPadding), true},
		{"replaced file is read from its start", replaceKeepingHead(titleLine(want) + "\n" + longPadding + longPadding), false},
		{"shrunk file is read from its start", shrinkKeepingHead(titleLine("renamed") + "\n"), true},
	}
	claude := New()
	for _, step := range steps {
		step.change(t)
		if got := claude.SessionNameDrift("sid", workdir, want); got != step.drift {
			t.Errorf("%s: SessionNameDrift = %v, want %v", step.name, got, step.drift)
		}
	}
}

// writeFile writes text as the content of the file at path, keeping the file when it exists.
func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSessionNameDrift_ChecksTheWholeHeadOfATranscriptThatStartedShort(t *testing.T) {
	tiergate.Require(t, 0)
	const want = "tst:slug:worker"
	workdir := writeSessionTranscript(t, "sid", otherLine)
	path := filepath.Join(homeProjectDir(t, workdir), "sid.jsonl")
	claude := New()
	if !claude.SessionNameDrift("sid", workdir, want) {
		t.Fatal("a transcript with no name reported no drift")
	}

	padding := strings.Repeat(otherLine+"\n", 8)
	writeFile(t, path, otherLine+"\n"+titleLine(want)+"\n"+padding)
	if claude.SessionNameDrift("sid", workdir, want) {
		t.Fatal("the appended name was not read")
	}

	// The added name lies past the head, in bytes the last check read.
	half := strings.Repeat(otherLine+"\n", 4)
	writeFile(t, path, otherLine+"\n"+titleLine(want)+"\n"+half+titleLine("tst:slug:WORKER")+"\n"+padding)
	if claude.SessionNameDrift("sid", workdir, want) {
		t.Error("a transcript grown past the head was read again from before its end")
	}

	// The changed name lies past the first read's end and inside the head.
	writeFile(t, path, otherLine+"\n"+titleLine("tst:slug:WORKER")+"\n"+padding+padding)
	if !claude.SessionNameDrift("sid", workdir, want) {
		t.Error("a head rewritten past the first read's end was not read again")
	}
}

func TestSessionNameDrift_WithoutAConstructorReadsTheWholeTranscript(t *testing.T) {
	tiergate.Require(t, 0)
	const want = "tst:slug:worker"
	padding := strings.Repeat(otherLine+"\n", 8)
	workdir := writeSessionTranscript(t, "sid", padding+titleLine(want))
	path := filepath.Join(homeProjectDir(t, workdir), "sid.jsonl")
	claude := &Claude{}
	if claude.SessionNameDrift("sid", workdir, want) {
		t.Fatal("a matching name reported drift")
	}

	// The changed name lies past the head, where only a whole read sees it.
	writeFile(t, path, padding+titleLine("tst:slug:WORKER")+"\n")
	if !claude.SessionNameDrift("sid", workdir, want) {
		t.Error("an already-read name rewritten in place was not seen")
	}
}

// countNameReadLines counts the captured could-not-read lines at level.
func countNameReadLines(output, level string) int {
	count := 0
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, "claudeengine: could not read the session name") {
			count++
		}
	}
	return count
}

// replaceTranscriptWithDirectory makes session sid's transcript a directory.
// Reading it then fails with an error other than not-exist.
func replaceTranscriptWithDirectory(t *testing.T, workdir, sid string) {
	t.Helper()
	path := filepath.Join(homeProjectDir(t, workdir), sid+".jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// Tests that capture the process-global logger at Debug cannot run in parallel.
func TestSessionNameDrift_MissingTranscriptReportsNoneAndLogs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("HOME", t.TempDir())
	buf := logcapture.Capture(t)
	logger.SetVerbosity(2)

	if New().SessionNameDrift("absent", filepath.Join(t.TempDir(), "work"), "tst:worker") {
		t.Error("a missing transcript reported drift")
	}
	if got := countNameReadLines(buf.String(), "DEBUG"); got != 1 {
		t.Errorf("could-not-read lines at level=DEBUG = %d, want 1; log:\n%s", got, buf.String())
	}
	if got := countNameReadLines(buf.String(), "WARN"); got != 0 {
		t.Errorf("could-not-read lines at level=WARN = %d, want none for a transcript that does not exist yet; log:\n%s", got, buf.String())
	}
}

func TestSessionNameDrift_UnreadableTranscriptReportsNoneAndLogs(t *testing.T) {
	tiergate.Require(t, 0)
	workdir := writeSessionTranscript(t, "sid", titleLine("x"))
	replaceTranscriptWithDirectory(t, workdir, "sid")
	buf := logcapture.Capture(t)
	logger.SetVerbosity(2)

	claude := New()
	for range 2 {
		if claude.SessionNameDrift("sid", workdir, "tst:worker") {
			t.Error("an unreadable transcript reported drift")
		}
	}
	if got := countNameReadLines(buf.String(), "WARN"); got != 1 {
		t.Errorf("could-not-read lines at level=WARN after two reads of one session = %d, want 1; log:\n%s", got, buf.String())
	}
	if got := countNameReadLines(buf.String(), "DEBUG"); got != 1 {
		t.Errorf("could-not-read lines at level=DEBUG after two reads of one session = %d, want the repeat at 1; log:\n%s", got, buf.String())
	}

	workdir2 := writeSessionTranscript(t, "sid2", titleLine("x"))
	replaceTranscriptWithDirectory(t, workdir2, "sid2")
	if claude.SessionNameDrift("sid2", workdir2, "tst:worker") {
		t.Error("a second unreadable transcript reported drift")
	}
	if got := countNameReadLines(buf.String(), "WARN"); got != 2 {
		t.Errorf("could-not-read lines at level=WARN after a second session = %d, want 2; log:\n%s", got, buf.String())
	}
}

func TestRenameText(t *testing.T) {
	tiergate.Require(t, 0)
	if got := New().RenameText("tst:slug:worker"); got != "/rename tst:slug:worker" {
		t.Errorf("RenameText = %q", got)
	}
}
