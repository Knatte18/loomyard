// rust.go holds the hub's code for the rustup toolchain kind: a toolchain directory rustup installs.
// The kind reads it as rustc's sysroot in a worktree and sends it with the cargo-nextest on PATH in its bin directory.

package farmlisten

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

// rustupLayout are the slash paths a rustup toolchain directory holds, which a rustup root must hold.
var rustupLayout = []string{"bin/rustc", "bin/cargo", "lib/rustlib"}

// droppedRustupEntries are the slash paths of a rustup toolchain directory that no farm run reads:
// the documentation and manual pages, and the standard library's source that an editor reads.
// Everything below each stays behind too.
var droppedRustupEntries = []string{"share", "lib/rustlib/src"}

// systemRustRoots are the roots where a system package installs rustc beside the machine's other programs.
var systemRustRoots = []string{"/usr", "/usr/local"}

// rustupWayForward is the way forward when a worktree resolves no rustup toolchain.
const rustupWayForward = "install a Rust toolchain with rustup and cargo-nextest with `cargo install --locked cargo-nextest`, " +
	"then put rustup's .cargo/bin directory on the PATH the hub's gate calls run with"

// rustupToolchain is a toolchain directory rustup installs.
// Its farm block's programs are rustc's, cargo's and cargo-nextest's, in that order.
type rustupToolchain struct{}

// callerToolchain implements hubToolchain.
// The root is the sysroot `rustc --print sysroot` prints in dir, resolved through its links.
// rustup's rustc there honours the toolchain file of dir.
// The version is rustc's release, a pre-release's commit date after it, then `+nextest` and cargo-nextest's version.
// A stable release's reads as 1.83.0+nextest0.9.85.
func (rustupToolchain) callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error) {
	rustc, nextest := programs[0], programs[2]
	sysroot, err := runToolchain(ctx, dir, nil, rustc, "--print", "sysroot")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	root, err := rustupRoot(strings.TrimSpace(sysroot))
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	rustcPrinted, err := runToolchain(ctx, dir, nil, rustc, "-V")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	// cargo-nextest started as itself takes the subcommand name cargo would pass it.
	nextestPrinted, err := runToolchain(ctx, dir, nil, nextest, "nextest", "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	version, err := rustupVersion(rustcPrinted, nextestPrinted)
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	return farmwire.Toolchain{Language: language, Version: version}, root, nil
}

// rustupRoot returns the rustup toolchain directory that sysroot, rustc's sysroot, resolves to.
// It returns an error for a root of /usr or /usr/local, where a system package installs rustc.
// It does so too for a root not laid out as a rustup toolchain directory.
func rustupRoot(sysroot string) (string, error) {
	root, err := filepath.EvalSymlinks(sysroot)
	if err != nil {
		return "", fmt.Errorf("farmlisten: resolve rustc's sysroot %s: %w", sysroot, err)
	}
	if slices.Contains(systemRustRoots, root) {
		return "", fmt.Errorf("farmlisten: rustc's sysroot is %s, where a system package installs rustc", root)
	}
	for _, entry := range rustupLayout {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(entry))); err != nil {
			return "", fmt.Errorf("farmlisten: rustc's sysroot %s lacks %s, so it is no rustup toolchain directory", root, entry)
		}
	}
	return root, nil
}

// rustupVersion returns the toolchain version of rustc and cargo-nextest, from what their version options printed:
// such as `1.83.0+nextest0.9.85` from `rustc 1.83.0 (90b35a623 2024-11-26)` and `cargo-nextest 0.9.85 (...)`.
// A pre-release such as `1.85.0-nightly` takes its commit date after it, as `1.85.0-nightly.2024-12-18`.
// One pre-release name spans many builds, and the date tells them apart.
func rustupVersion(rustcPrinted, nextestPrinted string) (string, error) {
	rustc := strings.Fields(rustcPrinted)
	nextest := strings.Fields(nextestPrinted)
	if len(rustc) < 2 || rustc[0] != "rustc" || len(nextest) < 2 || nextest[0] != "cargo-nextest" {
		return "", fmt.Errorf("farmlisten: `rustc -V` printed %q and `cargo-nextest nextest --version` %q; "+
			"want `rustc <version>` and `cargo-nextest <version>`", rustcPrinted, nextestPrinted)
	}
	release := rustc[1]
	if strings.Contains(release, "-") {
		if len(rustc) < 4 {
			return "", fmt.Errorf("farmlisten: `rustc -V` printed %q, which names no commit date of the pre-release %s", rustcPrinted, release)
		}
		release += "." + strings.TrimSuffix(rustc[3], ")")
	}
	return release + "+nextest" + nextest[1], nil
}

// keepsDistributionEntry implements hubToolchain: every entry but the documentation and the standard library's source.
func (rustupToolchain) keepsDistributionEntry(farmwire.Toolchain) func(string) bool {
	return func(name string) bool {
		return !slices.ContainsFunc(droppedRustupEntries, func(dropped string) bool {
			return name == dropped || strings.HasPrefix(name, dropped+"/")
		})
	}
}

// carriedFiles implements hubToolchain: the cargo-nextest on this machine's PATH, which travels into the toolchain's bin.
func (rustupToolchain) carriedFiles(programs []string) (map[string]string, error) {
	nextest, err := exec.LookPath(programs[2])
	if err != nil {
		return nil, fmt.Errorf("farmlisten: find %s, which travels with the Rust toolchain: %w", programs[2], err)
	}
	return map[string]string{path.Join("bin", programs[2]): nextest}, nil
}

// writtenPrograms implements hubToolchain: a rustup toolchain travels with its own programs.
func (rustupToolchain) writtenPrograms() map[string]string {
	return nil
}

// dependencyProgram implements hubToolchain: none, since the crates are fetched from crates.io's download URLs.
func (rustupToolchain) dependencyProgram(string) string {
	return ""
}

// wayForward implements hubToolchain.
func (rustupToolchain) wayForward(string, string) string {
	return rustupWayForward
}
