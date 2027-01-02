// typescriptbuild_integration_test.go runs the build command of the typescript preset with the real tsc.
// Its small projects stand with and without project references.

package gatecli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// typescriptPresetBuild returns the build command the typescript row's preset sets.
func typescriptPresetBuild(t *testing.T) string {
	t.Helper()
	row, _ := langtable.Shipped().Lookup("typescript")
	for _, module := range row.Preset {
		for _, setting := range module.Settings {
			if module.Module != "gate" || setting.Key != "languages.typescript.build" {
				continue
			}
			var build struct {
				Command string `yaml:"command"`
			}
			if err := yaml.Unmarshal([]byte(setting.Value), &build); err != nil {
				t.Fatal(err)
			}
			return build.Command
		}
	}
	t.Fatal("the typescript preset sets no languages.typescript.build")
	return ""
}

//lym:watch internal/langtable/* internal/gatecli/rig_test.go
func TestTypeScriptPresetBuildTypeChecksWhatTheRootConfigReaches(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	for _, tool := range []string{"node", "npm", "npx"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	command := typescriptPresetBuild(t)

	const (
		wrong = "export const count: number = 'not a number'\n"
		right = "export const count: number = 1\n"
		// typeError is the code tsc gives an initializer of the wrong type.
		typeError = "error TS2322"
	)
	referencing := func(source string) map[string]string {
		return map[string]string{
			"tsconfig.json":     `{"files": [], "references": [{"path": "./tsconfig.app.json"}]}`,
			"tsconfig.app.json": `{"compilerOptions": {"composite": true, "noEmit": true, "strict": true}, "include": ["src"]}`,
			"src/count.ts":      source,
		}
	}
	// Neither the comment nor the alias is a project reference.
	single := func(source string) map[string]string {
		return map[string]string{
			"tsconfig.json": `{
  // "references": [{"path": "./lib"}]
  "compilerOptions": {"strict": true, "module": "esnext", "moduleResolution": "bundler", "paths": {"references": ["./src/count"]}},
  "include": ["src"]
}`,
			"src/count.ts": source,
		}
	}
	tests := []struct {
		name  string
		files map[string]string
		// wantError is a part of the output of a build that must fail, and empty for one that must pass.
		wantError string
	}{
		{"an error in a project the root only references", referencing(wrong), typeError},
		{"a correct project the root only references", referencing(right), ""},
		{"a root that imports a composite project never built", map[string]string{
			"tsconfig.json": `{
  "compilerOptions": {"strict": true, "noEmit": true, "module": "esnext", "moduleResolution": "bundler"},
  "files": ["src/app.ts"],
  "references": [{"path": "./lib"}]
}`,
			"src/app.ts": "import { count } from '../lib/src/count'\n\nexport const next: number = count + 1\n",
			"lib/tsconfig.json": `{
  "compilerOptions": {"composite": true, "strict": true, "module": "esnext", "moduleResolution": "bundler", "rootDir": "src", "outDir": "dist"},
  "include": ["src"]
}`,
			"lib/src/count.ts": right,
		}, ""},
		{"an error in a single config", single(wrong), typeError},
		{"a correct single config", single(right), ""},
	}
	// The compiler of 5 is a JavaScript program, and that of 7 a native one.
	for _, version := range []string{"5.9.3", "7.1.2"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			install := t.TempDir()
			plankit.WriteTree(t, install, map[string]string{"package.json": `{"private": true, "devDependencies": {"typescript": "` + version + `"}}`})
			if output, err := runInDir(t, install, "npm", "install", "--offline", "--no-audit", "--no-fund"); err != nil {
				// A skip is read by its last printed line, so npm's output goes before the reason.
				t.Log(output)
				t.Skip("typescript " + version + " is not in npm's local cache")
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					t.Parallel()
					project := t.TempDir()
					plankit.WriteTree(t, project, tt.files)
					if err := os.Symlink(filepath.Join(install, "node_modules"), filepath.Join(project, "node_modules")); err != nil {
						t.Fatal(err)
					}
					// The second build starts from what the first one wrote.
					for _, run := range []string{"first", "second"} {
						output, err := runInDir(t, project, "sh", "-c", command)
						if (err != nil) != (tt.wantError != "") || !strings.Contains(output, tt.wantError) {
							t.Errorf("the %s build = %v; want an error only for %q, and that in the output: %s", run, err, tt.wantError, output)
						}
					}
					if _, err := os.Stat(filepath.Join(project, "src", "count.js")); !os.IsNotExist(err) {
						t.Errorf("stat of src/count.js after the builds = %v; want no output beside the source", err)
					}
				})
			}
		})
	}
}
