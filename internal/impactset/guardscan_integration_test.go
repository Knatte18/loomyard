// guardscan_integration_test.go drives ModuleGuardTests and ModuleOnlyTests over a real module.
// Listing that module's packages spawns `go list`.

package impactset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The steps share one module and run in order, so the test is parallel as a whole and no step is.
func TestModuleGuardTests_OverAModule(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	moduleDir := t.TempDir()
	writeRepoFile(t, moduleDir, "go.mod", "module example.com/m\n\ngo 1.26\n")
	writeRepoFile(t, moduleDir, "g/g.go", "package g\n")
	writeRepoFile(t, moduleDir, "g/g_test.go", "package g\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuard(t *testing.T) {}\n")
	writeRepoFile(t, moduleDir, "p/p.go", "package p\n")
	writeRepoFile(t, moduleDir, "p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestPlain(t *testing.T) {}\n\n//lym:only upkeep\nfunc TestHeld(t *testing.T) {}\n")

	t.Run("the guards of every package are keyed by directory", func(t *testing.T) {
		got, err := ModuleGuardTests(context.Background(), moduleDir)
		if err != nil {
			t.Fatalf("ModuleGuardTests() error = %v; want nil", err)
		}
		if !slices.Equal(got["g"], []GuardTest{{Name: "TestGuard", Tier: 0}}) || len(got["p"]) != 0 {
			t.Errorf("ModuleGuardTests() = %v; want {g: [{TestGuard 0}]}", got)
		}

		// The new content has the old one's length, so only its bytes tell the two apart.
		writeRepoFile(t, moduleDir, "g/g_test.go", "package g\n\nimport \"testing\"\n\n//lym:guard\nfunc TestOther(t *testing.T) {}\n")
		if got, err = ModuleGuardTests(context.Background(), moduleDir); err != nil || !slices.Equal(got["g"], []GuardTest{{Name: "TestOther", Tier: 0}}) {
			t.Errorf("ModuleGuardTests() after a rename = %v, %v; want {g: [{TestOther 0}]}", got, err)
		}
	})

	t.Run("the only-marked tests of every package are keyed by directory", func(t *testing.T) {
		got, dirs, err := ModuleOnlyTests(context.Background(), moduleDir)
		if err != nil {
			t.Fatalf("ModuleOnlyTests() error = %v; want nil", err)
		}
		want := map[string][]OnlyTest{"p": {{Name: "TestHeld", Tier: 0, Keys: []string{"upkeep"}}}}
		if !reflect.DeepEqual(got, want) || !slices.Equal(dirs, []string{"g", "p"}) {
			t.Errorf("ModuleOnlyTests() = %v, %q; want %v and the packages g and p", got, dirs, want)
		}
	})

	// chmod never makes a file unreadable on Windows, so Windows generates no subtest for it.
	if runtime.GOOS != "windows" {
		t.Run("an unreadable test file is a parse error naming it with no line", func(t *testing.T) {
			skipAsRoot(t)
			permkit.Chmod(t, filepath.Join(moduleDir, "p", "p_test.go"), 0o000)

			_, err := ModuleGuardTests(context.Background(), moduleDir)
			var scanErr *GuardScanError
			if !errors.As(err, &scanErr) {
				t.Fatalf("ModuleGuardTests() error = %v; want a *GuardScanError", err)
			}
			if scanErr.Kind != GuardParse || scanErr.File != "p/p_test.go" || scanErr.Line != 0 {
				t.Errorf("ModuleGuardTests() error = %+v; want kind %q, file p/p_test.go, line 0", scanErr, GuardParse)
			}
		})
	}

	// chmod never makes a file unreadable on Windows, so Windows generates no subtest for it.
	if runtime.GOOS != "windows" {
		t.Run("an unreadable package directory is a plain error naming the module and the directory", func(t *testing.T) {
			skipAsRoot(t)
			writeRepoFile(t, moduleDir, "c/c.go", "package c\n")
			permkit.Chmod(t, filepath.Join(moduleDir, "c"), 0o000)

			_, err := ModuleGuardTests(context.Background(), moduleDir)
			if err == nil || IsGuardScanError(err) || !strings.Contains(err.Error(), moduleDir) || !strings.Contains(err.Error(), "open c:") {
				t.Errorf("ModuleGuardTests() error = %v; want a plain error naming %s and c", err, moduleDir)
			}
		})
	}

	t.Run("a directory with no go.mod is an error naming it", func(t *testing.T) {
		bare := t.TempDir()
		if _, err := ModuleGuardTests(context.Background(), bare); err == nil || !strings.Contains(err.Error(), bare) {
			t.Errorf("ModuleGuardTests(%s) error = %v; want an error naming the directory", bare, err)
		}
	})
}

// skipAsRoot skips a step that relies on a permission denial, which the root user never meets.
func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
}
