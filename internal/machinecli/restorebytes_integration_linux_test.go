// restorebytes_integration_linux_test.go drives `lym machine restore-bytes` and its stage through a built lym.
// The measured restore needs no network, and the stage's fence is probed against a listener of the test's own.

package machinecli

import (
	"encoding/json"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// restoreBytesTimeout bounds one verb run, a restore with nothing to fetch.
const restoreBytesTimeout = 2 * time.Minute

func TestRestoreBytes_MeasuresAConfinedRestore(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		t.Skipf("the kernel cannot confine the restore: %v", err)
	}
	lym := lymbin.Build(t)
	module := t.TempDir()
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.com/empty\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	listening := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	connect := []string{"--", "bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/" + listening}
	files := t.TempDir()
	withheld := filepath.Join(files, "withheld")
	token := filepath.Join(withheld, "token")
	beside := filepath.Join(files, "beside")
	if err := os.Mkdir(withheld, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{token, beside} {
		if err := os.WriteFile(path, []byte("secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []string {
		return []string{"machine", restoreBytesStageName, "--port", listening, "--unreadable", withheld, "--", "cat", path}
	}

	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}

	type row struct {
		name     string
		args     []string
		wantExit int
		// want is the envelope's fields the run must print, compared by their JSON.
		want map[string]any
		// env is appended to the run's environment, and wantLogged is text the run must log.
		env        []string
		wantLogged string
	}
	tests := []row{
		{
			"AModuleWithNoDependenciesSendsNothing",
			[]string{"machine", "restore-bytes", "--language", "go", module},
			0,
			map[string]any{"ok": true, "restore_bytes": map[string]any{
				"language": "go", "dir": module, "restore": []any{"go", "mod", "download"},
				"sent_bytes": 0.0, "refused_requests": 0.0, "session_bytes_budget": 1048576.0, "hosts": nil, "budget_events": nil,
			}},
			nil,
			"",
		},
		{
			"ARowWithoutARestoreIsRefused",
			[]string{"machine", "restore-bytes", "--language", "none", module},
			1,
			map[string]any{"ok": false, "error": `the language row "none" names no restore command; way forward: name one of go, dotnet, typescript`},
			nil,
			"",
		},
		{
			"TheStageConnectsToItsOwnPort",
			append([]string{"machine", restoreBytesStageName, "--port", listening}, connect...),
			0, nil, nil, "",
		},
		{
			"TheStageConnectsToNoOtherPort",
			append([]string{"machine", restoreBytesStageName, "--port", "1"}, connect...),
			1, nil, nil, "",
		},
	}
	// Inside a tent the outer tent withholds the credentials, and the stage can leave out no path of its own.
	if !tenting.Inside() {
		tests = append(tests,
			row{"TheStageReadsNoWithheldPath", read(token), 1, nil, nil, ""},
			row{"TheStageReadsBesideAWithheldPath", read(beside), 0, nil, nil, ""},
			row{
				"AnotherHomeStillWithholdsTheAccountsCredentials",
				[]string{"-v", "machine", "restore-bytes", "--language", "go", module},
				0, nil,
				[]string{"HOME=" + t.TempDir()},
				"--unreadable " + filepath.Join(account.HomeDir, ".local", "state", "lym", "lym-credentials"),
			},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stdout, stderr, exit, err := lymbin.RunWithEnvSplit(lym, module, tt.env, restoreBytesTimeout, tt.args...)
			if err != nil {
				t.Fatalf("lym %v: %v", tt.args, err)
			}
			if exit != tt.wantExit {
				t.Fatalf("lym %v exit = %d; want %d\nstdout:\n%s\nstderr:\n%s", tt.args, exit, tt.wantExit, stdout, stderr)
			}
			if !strings.Contains(stderr, tt.wantLogged) {
				t.Errorf("lym %v logged no %q\nstderr:\n%s", tt.args, tt.wantLogged, stderr)
			}
			if tt.want == nil {
				return
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("lym %v printed no JSON envelope: %v\nstdout:\n%s", tt.args, err, stdout)
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(tt.want)
			if string(gotJSON) != string(wantJSON) {
				t.Errorf("lym %v = %s; want %s", tt.args, gotJSON, wantJSON)
			}
		})
	}
}
