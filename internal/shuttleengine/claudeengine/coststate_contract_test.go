// coststate_contract_test.go checks the cost-state line read against transcripts the installed Claude Code wrote.
// It is run by hand after an update of Claude Code, once a session of the new version has ended.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCostState_Contract pins that Claude Code stores a session's whole cost as the reader expects.
// It reads the newest transcripts of sessions with no live holder, and skips when there is none.
// Only those of the newest one's version count, so a version that stopped writing the line fails.
func TestCostState_Contract(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()

	engine := New()
	accounts, err := engine.registeredAccounts()
	if err != nil {
		t.Fatalf("read the machine's registered accounts: %v", err)
	}
	type transcript struct {
		path     string
		modified time.Time
	}
	var transcripts []transcript
	// An engine told no hub knows no account's registry by itself.
	registries := engine.registryDirs()
	for _, account := range accounts {
		registries = append(registries, filepath.Join(account.configDir, sessionsDirName))
		paths, err := filepath.Glob(filepath.Join(account.configDir, "projects", "*", "*.jsonl"))
		if err != nil {
			t.Fatalf("list account %d's transcripts: %v", account.number, err)
		}
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat a transcript of account %d: %v", account.number, err)
			}
			transcripts = append(transcripts, transcript{path: path, modified: info.ModTime()})
		}
	}
	slices.SortFunc(transcripts, func(a, b transcript) int { return b.modified.Compare(a.modified) })

	const wanted = 10
	var read []string
	var newest []byte
	version, ended := "", 0
	for _, candidate := range transcripts {
		if len(read) == wanted || newest != nil {
			break
		}
		session := strings.TrimSuffix(filepath.Base(candidate.path), ".jsonl")
		// A live session has stored no current line yet.
		// An error leaves the holder unknown, and such a transcript can at worst hold no line.
		if _, held, _ := sessionHolder(session, registries, proc.IsAlive, proc.StartTime); held {
			continue
		}
		ended++
		data, err := os.ReadFile(candidate.path)
		if err != nil {
			t.Fatal(err)
		}
		written, cost := "", []byte(nil)
		for line := range bytes.Lines(data) {
			var record struct {
				Type    string `json:"type"`
				Version string `json:"version"`
			}
			if json.Unmarshal(line, &record) != nil {
				continue
			}
			if record.Version != "" {
				written = record.Version
			}
			if record.Type == costStateType {
				cost = bytes.TrimSpace(line)
			}
		}
		if version == "" {
			version = written
		}
		if written == "" || written != version {
			continue
		}
		read = append(read, candidate.path)
		newest = cost
	}
	if ended == 0 {
		t.Skip("no registered account holds a transcript of an ended session")
	}
	// A renamed type or a line no longer written leaves the reader with nothing, so none is a failure and no skip.
	if newest == nil {
		t.Fatalf("none of %q, of version %q, holds a %s line", read, version, costStateType)
	}
	t.Logf("recorded line: %s", newest)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(newest, &fields); err != nil {
		t.Fatal(err)
	}
	var total *float64
	if err := json.Unmarshal(fields["totalCostUSD"], &total); err != nil || total == nil {
		t.Errorf("totalCostUSD = %s; want a number", fields["totalCostUSD"])
	}
	var unknown *bool
	if err := json.Unmarshal(fields["hasUnknownModelCost"], &unknown); err != nil || unknown == nil {
		t.Errorf("hasUnknownModelCost = %s; want a boolean", fields["hasUnknownModelCost"])
	}
}
