// scratch_contract_test.go checks the environment record read against a transcript the installed Claude Code wrote.
// It is run by hand after an update of Claude Code, once a session of the new version has started.

package claudeengine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestScratchRecord_Contract pins that Claude Code records a session's directories as the reader expects.
// It reads the newest transcript of the registered accounts and skips when there is none.
func TestScratchRecord_Contract(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()

	accounts, err := New().registeredAccounts()
	if err != nil {
		t.Fatalf("read the machine's registered accounts: %v", err)
	}
	var newest string
	var at time.Time
	for _, account := range accounts {
		paths, err := filepath.Glob(filepath.Join(account.configDir, "projects", "*", "*.jsonl"))
		if err != nil {
			t.Fatalf("list account %d's transcripts: %v", account.number, err)
		}
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat a transcript of account %d: %v", account.number, err)
			}
			if info.ModTime().After(at) {
				newest, at = path, info.ModTime()
			}
		}
	}
	if newest == "" {
		t.Skip("no registered account holds a transcript")
	}
	records, err := scratchRecordsIn(newest)
	if err != nil {
		t.Fatal(err)
	}
	// A renamed field or record type leaves the reader with nothing, so none is a failure and no skip.
	if len(records) == 0 {
		t.Fatalf("the newest transcript %s holds no environment record that names a scratchpad", newest)
	}
	record := records[len(records)-1]
	if record.WorkingDirectory == "" || record.ScratchpadDirectory == "" {
		t.Fatalf("the record of %s = %+v; want both directories", newest, record)
	}
	holder := filepath.Dir(record.ScratchpadDirectory)
	root := filepath.Dir(filepath.Dir(holder))
	session := strings.TrimSuffix(filepath.Base(newest), ".jsonl")
	named := holder == filepath.Join(projectDirUnder(root, record.WorkingDirectory), session)
	numbered := filepath.Base(filepath.Dir(holder)) == "s" && sessionNumberPattern().MatchString(filepath.Base(holder))
	if filepath.Base(record.ScratchpadDirectory) != "scratchpad" || filepath.Base(root) != "claude-"+strconv.Itoa(os.Getuid()) || (!named && !numbered) {
		t.Errorf("the scratchpad of %s is %q; want claude-<uid>, then s/<number> or <project>/<session>, then scratchpad", newest, record.ScratchpadDirectory)
	}
}
