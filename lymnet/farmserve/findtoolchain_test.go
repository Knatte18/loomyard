// findtoolchain_test.go covers which toolchain program a run uses, and what it refuses when the farm holds none.

package farmserve

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestFindToolchain(t *testing.T) {
	tiercheck.Require(t, 0)
	// Not parallel: one subtest sets PATH, which is state of the whole process.
	goToolchain := func(version string) farmwire.Toolchain {
		return farmwire.Toolchain{Language: farmwire.LanguageGo, Version: version}
	}
	dotnetToolchain := func(version string) farmwire.Toolchain {
		return farmwire.Toolchain{Language: "dotnet", Version: version}
	}
	tests := []struct {
		name      string
		toolchain farmwire.Toolchain
		// kept is the slash path, below the toolchain parent, of the program the test makes;
		// empty makes none.
		kept string
		// wantLanguage is the language returned for a kept program.
		wantLanguage *language
		// wantRefusal are the texts the refusal holds;
		// none means the kept program is returned.
		wantRefusal []string
	}{
		{"AGoVersionTheFarmLacks", goToolchain("go1.99.0"), "", nil, []string{"the farm holds no go go1.99.0", "way forward"}},
		{"AGoVersionThatIsNoRelease", goToolchain("devel go1.27-x"), "", nil,
			[]string{`"devel go1.27-x" is no go release the farm keeps`, "way forward"}},
		{"AKeptGoVersion", goToolchain("go1.99.0"), "lymfarm-go/go1.99.0/bin/go", mustLanguage(t, farmwire.LanguageGo), nil},
		{"ADotnetVersionTheFarmLacks", dotnetToolchain("8.0.100"), "", nil,
			[]string{"the farm holds no dotnet 8.0.100", "way forward"}},
		{"ADotnetVersionThatIsNoRelease", dotnetToolchain("8.0"), "", nil,
			[]string{`"8.0" is no dotnet release the farm keeps`, "way forward"}},
		{"AKeptDotnetVersion", dotnetToolchain("8.0.100"), "lymfarm-dotnet/8.0.100/dotnet", mustLanguage(t, "dotnet"), nil},
		{"ADigestThatLeadsOutOfTheToolchainDirectory",
			farmwire.Toolchain{Language: "dotnet", Version: "8.0.100", Digest: "/../../elsewhere"}, "elsewhere/dotnet", nil,
			[]string{`"/../../elsewhere" is no digest`, "way forward"}},
		{"ALanguageTheFarmDoesNotRun", farmwire.Toolchain{Language: "cobol", Version: "3.12.0"}, "", nil,
			[]string{`"cobol" is no language the farm runs`, "way forward"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			kept := filepath.Join(parent, filepath.FromSlash(tt.kept))
			if tt.kept != "" {
				mustDo(t, os.MkdirAll(filepath.Dir(kept), 0o755))
				mustDo(t, os.WriteFile(kept, []byte("binary"), 0o755))
			}

			lang, binary, refusal := findToolchain(parent, tt.toolchain)

			if len(tt.wantRefusal) == 0 {
				if lang != tt.wantLanguage || binary != kept || refusal != "" {
					t.Errorf("findToolchain(%+v) = %T, %q, %q; want %T, %q and no refusal",
						tt.toolchain, lang, binary, refusal, tt.wantLanguage, kept)
				}
				return
			}
			if lang != nil || binary != "" {
				t.Errorf("findToolchain(%+v) = %T, %q; want no language and no program", tt.toolchain, lang, binary)
			}
			for _, want := range tt.wantRefusal {
				if !strings.Contains(refusal, want) {
					t.Errorf("findToolchain(%+v) refusal = %q; want it to hold %q", tt.toolchain, refusal, want)
				}
			}
		})
	}

	// Not parallel: it sets PATH.
	t.Run("NoGoVersionAndNoGoOnPATH", func(t *testing.T) {
		empty := t.TempDir()
		t.Setenv("PATH", empty)

		lang, binary, refusal := findToolchain(t.TempDir(), goToolchain(""))

		if lang != nil || binary != "" {
			t.Errorf("findToolchain() = %T, %q; want no language and no program", lang, binary)
		}
		for _, want := range []string{"no go program", strconv.Quote(empty)} {
			if !strings.Contains(refusal, want) {
				t.Errorf("findToolchain() refusal = %q; want it to hold %q", refusal, want)
			}
		}
	})
}
