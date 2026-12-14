// rust_test.go covers the rustup toolchain kind's pure rules:
// the version a toolchain is sent under, the root a sysroot resolves to, and the entries of the root that travel.

package farmlisten_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRustupVersion(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const nextest = "cargo-nextest 0.9.85 (abc123 2024-12-01)"
	tests := []struct {
		name    string
		rustc   string
		nextest string
		want    string
		// wantErr is what the error holds; empty means the version is returned.
		wantErr string
	}{
		{"AStableRelease", "rustc 1.83.0 (90b35a623 2024-11-26)", nextest, "1.83.0+nextest0.9.85", ""},
		{"ANightlyTakesItsCommitDate", "rustc 1.85.0-nightly (4ba4ac612 2024-12-18)", nextest, "1.85.0-nightly.2024-12-18+nextest0.9.85", ""},
		{"ABetaTakesItsCommitDate", "rustc 1.84.0-beta.4 (202008a1b 2024-12-07)", nextest, "1.84.0-beta.4.2024-12-07+nextest0.9.85", ""},
		{"RustcOutputOfAnotherProgram", "cargo 1.83.0 (5ffbef321 2024-10-29)", nextest, "", "want `rustc <version>`"},
		{"NoRustcOutput", "", nextest, "", "want `rustc <version>`"},
		{"NextestOutputOfAnotherProgram", "rustc 1.83.0 (90b35a623 2024-11-26)", "cargo 1.83.0", "", "want `rustc <version>`"},
		{"NoNextestVersion", "rustc 1.83.0 (90b35a623 2024-11-26)", "cargo-nextest", "", "want `rustc <version>`"},
		{"APreReleaseWithNoDate", "rustc 1.85.0-nightly", nextest, "", "names no commit date of the pre-release 1.85.0-nightly"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := farmlisten.RustupVersion(tt.rustc, tt.nextest)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("RustupVersion(%q, %q) error = %v; want one holding %q", tt.rustc, tt.nextest, err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("RustupVersion(%q, %q) = %q, %v; want %q", tt.rustc, tt.nextest, got, err, tt.want)
			}
		})
	}
}

// writeRustupLayout lays out the files and directories a rustup toolchain directory holds under root.
func writeRustupLayout(t *testing.T, root string) {
	t.Helper()
	mustDo(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	mustDo(t, os.MkdirAll(filepath.Join(root, "lib", "rustlib"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(root, "bin", "rustc"), []byte("rustc"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(root, "bin", "cargo"), []byte("cargo"), 0o755))
}

func TestRustupRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	mustDo(t, err)
	toolchain := filepath.Join(dir, "toolchains", "stable-x86_64-unknown-linux-gnu")
	writeRustupLayout(t, toolchain)
	link := filepath.Join(dir, "active")
	mustDo(t, os.Symlink(toolchain, link))
	noRustlib := filepath.Join(dir, "partial")
	writeRustupLayout(t, noRustlib)
	mustDo(t, os.Remove(filepath.Join(noRustlib, "lib", "rustlib")))

	tests := []struct {
		name    string
		sysroot string
		// wantRoot is the root returned; empty wants a refusal.
		wantRoot string
		// wantErr is a text the refusal holds.
		wantErr string
	}{
		{"ALaidOutToolchainDirectory", toolchain, toolchain, ""},
		{"ALinkToAToolchainDirectoryIsResolved", link, toolchain, ""},
		{"ADirectoryWithNoRustlib", noRustlib, "", "lacks lib/rustlib"},
		{"ARootOfUsr", "/usr", "", "where a system package installs rustc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, err := farmlisten.RustupRoot(tt.sysroot)
			if tt.wantRoot != "" {
				if err != nil || root != tt.wantRoot {
					t.Errorf("RustupRoot(%q) = %q, %v; want %q", tt.sysroot, root, err, tt.wantRoot)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("RustupRoot(%q) error = %v; want one holding %q", tt.sysroot, err, tt.wantErr)
			}
		})
	}
}

func TestRustupKeepsDistributionEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		entry string
		want  bool
	}{
		{"TheCompiler", "bin/rustc", true},
		{"ACompilerLibrary", "lib/librustc_driver.so", true},
		{"AStandardLibraryOfATarget", "lib/rustlib/x86_64-unknown-linux-gnu/lib/libstd.rlib", true},
		{"TheRustlibDirectory", "lib/rustlib", true},
		{"TheShareDirectory", "share", false},
		{"ADocumentationFile", "share/doc/rust/html/index.html", false},
		{"TheStandardLibrarysSourceDirectory", "lib/rustlib/src", false},
		{"AFileOfTheStandardLibrarysSource", "lib/rustlib/src/rust/library/core/src/lib.rs", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmlisten.RustupKeepsDistributionEntry(tt.entry); got != tt.want {
				t.Errorf("keepsDistributionEntry(%q) = %v; want %v", tt.entry, got, tt.want)
			}
		})
	}
}
