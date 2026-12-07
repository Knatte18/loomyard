// uvlock_test.go covers reading a recorded uv.lock for a farm target:
// the registry packages an install reaches, the wheels that fit the target, and the markers that decide the edges.

package farmlisten_test

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The recorded uv.lock files testdata/uvlock/README.md names the sources of.
const (
	recordedLock         = "testdata/uvlock/tree-sitter-analyzer.uv.lock"
	recordedExtrasLock   = "testdata/uvlock/pydantic.uv.lock"
	recordedWheelsHost   = "https://files.pythonhosted.org"
	recordedMCPWheelFile = "mcp-1.17.0-py3-none-any.whl"
)

// worktreeWithLock returns a worktree root whose uv.lock is the recording at lock.
func worktreeWithLock(t *testing.T, lock string) string {
	t.Helper()
	data, err := os.ReadFile(lock)
	mustDo(t, err)
	return worktreeWithLockText(t, string(data))
}

// worktreeWithLockText returns a worktree root whose uv.lock holds text.
func worktreeWithLockText(t *testing.T, text string) string {
	t.Helper()
	root := t.TempDir()
	mustDo(t, os.WriteFile(filepath.Join(root, "uv.lock"), []byte(text), 0o644))
	return root
}

func TestReachedWheels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const psutilLinux = "psutil-5.9.8-cp36-abi3-manylinux_2_12_x86_64.manylinux2010_x86_64.manylinux_2_17_x86_64.manylinux2014_x86_64.whl"
	tests := []struct {
		name      string
		toolchain string
		machine   string
		// want are the reached packages' fitting wheels by `name==version`.
		want map[string][]string
		// wantErr is what the error holds; empty means the read succeeds.
		wantErr string
		// lock is the recorded uv.lock the worktree root holds; empty names the tree-sitter-analyzer one.
		lock string
	}{
		// The project is editable, so no dependency; pywin32 is reached only through a win32 marker;
		// networkx 3.4.2 and tomli are locked for CPython below 3.11; psutil's one Linux wheel is a cp36 stable-ABI one.
		{"ACPython312ReachesTheLinuxPackagesOfItsForkWithAnOlderStableABIWheel", "3.12.7+uv0.13.9", "x86_64", map[string][]string{
			"mcp==1.17.0":     {"mcp-1.17.0-py3-none-any.whl"},
			"networkx==3.6.1": {"networkx-3.6.1-py3-none-any.whl"},
			"psutil==5.9.8":   {psutilLinux},
		}, "", ""},
		{"ACPython310ReachesTheOtherForksVersions", "3.10.12+uv0.13.9", "x86_64", map[string][]string{
			"mcp==1.17.0":     {"mcp-1.17.0-py3-none-any.whl"},
			"networkx==3.4.2": {"networkx-3.4.2-py3-none-any.whl"},
			"psutil==5.9.8":   {psutilLinux},
			"tomli==2.4.1":    {"tomli-2.4.1-py3-none-any.whl"},
		}, "", ""},
		{"APackageWithNoWheelForTheMachineKeepsTheRunLocal", "3.12.7+uv0.13.9", "aarch64", nil,
			"locks psutil 5.9.8 with no wheel for CPython 3.12.7 on Linux aarch64", ""},
		// The project's optional group email and dev group all are followed whole.
		// coverage's asked extra toml reaches tomli, whose marker holds on CPython 3.11.0 alone.
		// markdown-it-py is reached by mdformat alone, through mkdocs-llmstxt,
		// so its unasked extras linkify and plugins reach nothing.
		// backrefs holds py39 to py314 wheels, of which py313 and py314 are newer than the target.
		{"TheProjectsGroupsAndAnAskedExtraAreReachedAndAnUnaskedExtraIsNot", "3.11.0+uv0.13.9", "x86_64", map[string][]string{
			"backrefs==6.1": {"backrefs-6.1-py310-none-any.whl", "backrefs-6.1-py311-none-any.whl", "backrefs-6.1-py39-none-any.whl"},
			"coverage==7.13.5": {
				"coverage-7.13.5-cp311-cp311-manylinux1_x86_64.manylinux_2_28_x86_64.manylinux_2_5_x86_64.whl",
				"coverage-7.13.5-py3-none-any.whl",
			},
			"email-validator==2.2.0": {"email_validator-2.2.0-py3-none-any.whl"},
			"markdown-it-py==3.0.0":  {"markdown_it_py-3.0.0-py3-none-any.whl"},
			"mdformat==0.7.22":       {"mdformat-0.7.22-py3-none-any.whl"},
			"mkdocs-llmstxt==0.2.0":  {"mkdocs_llmstxt-0.2.0-py3-none-any.whl"},
			"mkdocs-material==9.7.7": {"mkdocs_material-9.7.7-py3-none-any.whl"},
			"tomli==2.2.1":           {"tomli-2.2.1-cp311-cp311-manylinux_2_17_x86_64.manylinux2014_x86_64.whl", "tomli-2.2.1-py3-none-any.whl"},
		}, "", recordedExtrasLock},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lock := recordedLock
			if tt.lock != "" {
				lock = tt.lock
			}
			root := worktreeWithLock(t, lock)

			got, err := farmlisten.ReachedWheels(root, tt.toolchain, tt.machine)

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("ReachedWheels(%s, %s) error = %v; want one holding %q", tt.toolchain, tt.machine, err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); err == nil && diff != "" {
				t.Errorf("ReachedWheels(%s, %s) mismatch (-want +got):\n%s", tt.toolchain, tt.machine, diff)
			}
		})
	}
}

func TestArchiveRefusesAWheelWhoseSHA256IsNotTheLocks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	substituted := []byte("the wheel a mirror substituted")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/"+recordedMCPWheelFile) {
			_, _ = w.Write(substituted)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	recorded, err := os.ReadFile(recordedLock)
	mustDo(t, err)
	// Each wheel's URL points at the test server; the recorded hashes stay, so the served bytes cannot match one.
	root, cache := worktreeWithLockText(t, strings.ReplaceAll(string(recorded), recordedWheelsHost, server.URL)), t.TempDir()
	source := farmlisten.DependencySource{
		Language: "python", Languages: langtable.Shipped(), Dir: root, FetchRoot: cache,
		Toolchain: func() (farmwire.Toolchain, error) {
			return farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}, nil
		},
	}

	_, err = source.Archive(context.Background(), []farmwire.Dependency{{Name: "mcp", Version: "1.17.0/cp312"}})

	if err == nil || !strings.Contains(err.Error(), recordedMCPWheelFile+" has the SHA-256") {
		t.Fatalf("Archive() error = %v; want one naming the SHA-256 of %s", err, recordedMCPWheelFile)
	}
	mustDo(t, filepath.WalkDir(cache, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr == nil && !entry.IsDir() && (strings.HasPrefix(entry.Name(), "mcp-") || strings.Contains(entry.Name(), ".part")) {
			t.Errorf("Archive() left %s in the wheel root; want no file of the refused wheel", path)
		}
		return walkErr
	}))
}

func TestEvalMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// Each marker is one a recorded uv.lock holds.
	tests := []struct {
		marker  string
		python  string
		machine string
		want    bool
	}{
		{"sys_platform != 'emscripten'", "3.12.7", "x86_64", true},
		{"os_name == 'nt'", "3.12.7", "x86_64", false},
		{"platform_python_implementation != 'PyPy'", "3.12.7", "x86_64", true},
		{"implementation_name != 'PyPy'", "3.12.7", "x86_64", true},
		{"platform_machine != 'ppc64le' and platform_machine != 's390x'", "3.12.7", "x86_64", true},
		{"platform_machine != 'ppc64le' and platform_machine != 's390x'", "3.12.7", "s390x", false},
		{"python_full_version >= '3.11' and python_full_version < '3.13'", "3.13.0", "x86_64", false},
		{"python_full_version < '3.13'", "3.13.0rc1", "x86_64", true},
		{"python_full_version == '3.14.*'", "3.14.4", "x86_64", true},
		{"python_full_version == '3.14.*'", "3.12.7", "x86_64", false},
		{"python_full_version < '3.15'", "3.14.4", "x86_64", true},
		// A variable the farm target sets no value of holds, so every extra's edges are followed.
		{"extra == 'dev'", "3.12.7", "x86_64", true},
	}
	for _, tt := range tests {
		t.Run(tt.marker+" on "+tt.python+" "+tt.machine, func(t *testing.T) {
			t.Parallel()
			got, err := farmlisten.EvalMarker(tt.marker, tt.python+"+uv0.13.9", tt.machine)
			if err != nil || got != tt.want {
				t.Errorf("EvalMarker(%q, %s, %s) = %v, %v; want %v", tt.marker, tt.python, tt.machine, got, err, tt.want)
			}
		})
	}
	if _, err := farmlisten.EvalMarker("sys_platform == 'win32", "3.12.7+uv0.13.9", "x86_64"); err == nil {
		t.Errorf("EvalMarker of an unclosed string error = nil; want one")
	}
}
