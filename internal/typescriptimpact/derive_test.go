// derive_test.go covers the derivation of a change's test files over TypeScript fixture trees on disk.

package typescriptimpact

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// treeDir is the tier directory the fixture tree sits under.
const treeDir = "web"

// tsTree returns the files of a small TypeScript project under treeDir.
// Its tsconfig.json, written with a comment and trailing commas, takes its aliases from the file it extends.
// It also holds a test file under node_modules the derivation must not read.
func tsTree() map[string]string {
	return map[string]string{
		"package.json": `{"name": "web", "devDependencies": {"vitest": "5.1.2"}}`,
		"web/tsconfig.json": "{\n  // The base declares the aliases.\n  \"extends\": \"./tsconfig.base\",\n" +
			"  \"compilerOptions\": {\"strict\": true,},\n}\n",
		"web/tsconfig.base.json":           `{"compilerOptions": {"baseUrl": ".", "paths": {"@lib/*": ["src/lib/*"], "@config": ["src/config.ts"]}}}`,
		"web/vitest.config.ts":             "import { defineConfig } from 'vitest/config'\n",
		"web/src/lib/math.ts":              "export const add = (a: number, b: number) => a + b\n",
		"web/src/lib/format.tsx":           "export const f = () => null\n",
		"web/src/lib/index.ts":             "export * from './math.js'\n",
		"web/src/config.ts":                "export default {}\n",
		"web/src/lazy.mts":                 "export const lazy = 1\n",
		"web/src/legacy.cts":               "module.exports = 1\n",
		"web/src/util/strings.ts":          "export const s = ''\n",
		"web/src/orphan.ts":                "export const o = 1\n",
		"web/test/math.test.ts":            "import { add } from '../src/lib/math.js'\n// import cfg from '../src/config'\n",
		"web/test/format.spec.tsx":         "import { f } from '../src/lib/format.js'\n",
		"web/test/barrel.test.ts":          "import { add } from '../src/lib'\n",
		"web/test/alias.test.ts":           "import { add } from '@lib/math'\n",
		"web/test/config.test.ts":          "import cfg from '@config'\n",
		"web/test/lazy.test.ts":            "const m = await import('../src/lazy.mjs')\n",
		"web/test/legacy.test.cts":         "const l = require('../src/legacy.cjs')\n",
		"web/test/strings.test.ts":         "const s = require('../src/util/strings')\n",
		"web/test/helpers/setup.ts":        "import { add } from '../../src/lib/math'\n",
		"web/test/setup.test.ts":           "import './helpers/setup'\n",
		"web/test/package.test.ts":         "import { z } from 'zod'\n",
		"web/node_modules/pkg/pkg.test.ts": "import '../../src/lib/math'\n",
	}
}

// typescriptRow is the shipped typescript row.
var typescriptRow, _ = langtable.Shipped().Lookup("typescript")

// isMarkdown reports whether rel is a Markdown file, which is what the tests treat as inert.
func isMarkdown(rel string) bool {
	return strings.HasSuffix(rel, ".md")
}

// noneTracked is the listing of a worktree with no tracked file.
func noneTracked() (map[string]bool, error) {
	return nil, nil
}

// deriveChanges derives the Scope of changed paths over the files of worktree, without git.
func deriveChanges(worktree, dir string, changed []string) Scope {
	reader, fallback := newReader(worktree, dir, noneTracked, typescriptRow)
	return withTreeFallback(importimpact.DeriveChanges(worktree, dir, changed, noneTracked, typescriptRow, reader, isMarkdown), fallback)
}

// ignoreChanges leaves out which changed file selects which test, which no language decides.
var ignoreChanges = cmpopts.IgnoreFields(Scope{}, "Changes")

// mathTests are the test files of the shared tree that reach web/src/lib/math.ts.
var mathTests = []string{"test/alias.test.ts", "test/barrel.test.ts", "test/math.test.ts", "test/setup.test.ts"}

func TestDeriveChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// extra are the files the row adds to the shared tree or writes over it.
		extra   map[string]string
		changed []string
		want    Scope
		// fallbackOpens, when set, is how the Fallback opens;
		// the rest is the system's own error text, which want omits.
		fallbackOpens string
	}{
		{
			name:    "JsEndingIndexFileAndPathsAliasThroughExtends_SelectImportersButNoneInToolPaths",
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Files: mathTests},
		},
		{
			name:    "JsEndingOntoTsx",
			changed: []string{"web/src/lib/format.tsx"},
			want:    Scope{Files: []string{"test/format.spec.tsx"}},
		},
		{
			name:    "DynamicImportOfMjsOntoMts_RequireOfCjsOntoCts_AndExtensionlessRequire",
			changed: []string{"web/src/lazy.mts", "web/src/legacy.cts", "web/src/util/strings.ts"},
			want:    Scope{Files: []string{"test/lazy.test.ts", "test/legacy.test.cts", "test/strings.test.ts"}},
		},
		{
			name:    "ExactPathsAlias_ButNoCommentedImport",
			changed: []string{"web/src/config.ts"},
			want:    Scope{Files: []string{"test/config.test.ts"}},
		},
		{
			name: "ImportsThroughJavaScriptAndComponentFiles_SelectTheTestsBehindThem",
			extra: map[string]string{
				"web/src/helper.js":        "import { o } from './orphan'\nexport const h = o\n",
				"web/src/views/index.jsx":  "export { h } from '../helper'\n",
				"web/src/common.cjs":       "module.exports = require('./orphan.ts')\n",
				"web/src/modern.mjs":       "export * from './orphan.js'\n",
				"web/src/Counter.vue":      "<template>\n  <p :title=\"`n\n    ${n}`\">It's {{ n }}<br/></p>\n</template>\n\n<script setup lang=\"ts\">\nimport { o } from './orphan'\nconst n = `done`\n</script>\n",
				"web/src/Panel.svelte":     "<script lang=\"ts\">\n  import Counter from './Counter.vue'\n</script>\n\n<p>Don't</p>\n",
				"web/test/helper.test.ts":  "import { h } from '../src/helper'\n",
				"web/test/views.test.tsx":  "import { h } from '../src/views'\n",
				"web/test/common.test.cts": "const c = require('../src/common.cjs')\n",
				"web/test/modern.test.mts": "import { o } from '../src/modern.mjs'\n",
				"web/test/counter.test.ts": "import Counter from '../src/Counter.vue'\n",
				"web/test/panel.test.ts":   "import Panel from '../src/Panel.svelte'\n",
			},
			changed: []string{"web/src/orphan.ts"},
			want: Scope{Files: []string{"test/common.test.cts", "test/counter.test.ts", "test/helper.test.ts",
				"test/modern.test.mts", "test/panel.test.ts", "test/views.test.tsx"}},
		},
		{
			name:    "ChangeNoTestReaches_NoTestFile",
			changed: []string{"web/src/orphan.ts"},
			want:    Scope{NoTestFile: true},
		},
		{
			name:    "ChangedRunnerConfig_Whole",
			changed: []string{"web/vitest.config.ts"},
			want:    Scope{Whole: true, Fallback: "web/vitest.config.ts forces a whole run"},
		},
		{
			name:    "ChangedPackageJSON_Whole",
			changed: []string{"package.json"},
			want:    Scope{Whole: true, Fallback: "package.json is neither inert nor a .ts or .tsx or .mts or .cts file"},
		},
		{
			name:    "WorkspacesRoot_Whole",
			extra:   map[string]string{"package.json": `{"name": "root", "workspaces": ["packages/*"]}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "package.json sets workspaces"},
		},
		{
			name:    "WorkspacesRootAndAnInertChange_Empty",
			extra:   map[string]string{"package.json": `{"name": "root", "workspaces": ["packages/*"]}`},
			changed: []string{"docs/readme.md"},
			want:    Scope{},
		},
		{
			name:    "ChangedMock_Whole",
			changed: []string{"web/src/__mocks__/api.ts"},
			want:    Scope{Whole: true, Fallback: "web/src/__mocks__/api.ts forces a whole run"},
		},
		{
			name: "GlobImports_SelectTheTestsWhosePatternsCanMatch",
			extra: map[string]string{
				"web/src/all.ts":           "export const all = (import.meta as any).glob(['./parts/*.ts', '!./parts/skip.ts'], { eager: true })\n",
				"web/src/parts/math.ts":    "export const part = 1\n",
				"web/test/all.test.ts":     "import { all } from '../src/all'\n",
				"web/test/based.test.ts":   "const parts = import.meta.glob('./*.ts', { base: '../src/parts' })\n",
				"web/test/helpers.test.ts": "const helpers = import.meta.glob('./helpers/*.ts')\n",
				"web/test/rooted.test.ts":  "const parts = import.meta.glob<{ part: number }>('/src/{parts,lib}/**/*.ts')\n",
			},
			changed: []string{"web/src/parts/math.ts"},
			want:    Scope{Files: []string{"test/all.test.ts", "test/based.test.ts", "test/rooted.test.ts"}},
		},
		{
			name:    "ImportsInTheTierDir_Whole",
			extra:   map[string]string{"web/package.json": `{"imports": {"#lib/*": "./src/lib/*.ts"}}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "web/package.json sets imports"},
		},
		{
			name:    "PackageThatCanImportItselfByName_Whole",
			extra:   map[string]string{"web/package.json": `{"name": "web", "exports": "./src/lib/index.ts"}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "web/package.json sets name and exports"},
		},
		{
			name:    "FileDependency_Whole",
			extra:   map[string]string{"package.json": `{"dependencies": {"zod": "^4.0.0", "shared": "file:./shared"}}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "package.json has a local directory in its dependencies"},
		},
		{
			name:    "MainOfAFolderBelowTheTierDir_Whole",
			extra:   map[string]string{"web/src/lib/package.json": `{"main": "./math.ts"}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "web/src/lib/package.json sets main"},
		},
		{
			name: "PackageFilesThatNameNoFileOfTheTree_Narrow",
			extra: map[string]string{
				"web/package.json":         `{"name": "web", "main": "./src/lib/index.ts", "dependencies": {"zod": "^4.0.0"}}`,
				"web/src/lib/package.json": `{"type": "module"}`,
			},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Files: mathTests},
		},
		{
			name: "BaseSharedByAnExtendsList_AppliesAgainThroughTheLaterEntry",
			extra: map[string]string{
				"web/tsconfig.json": `{"extends": ["./a", "./b"]}`,
				"web/a.json":        `{"extends": "./tsconfig.base", "compilerOptions": {"paths": {"@lib/*": ["src/nowhere/*"]}}}`,
				"web/b.json":        `{"extends": "./tsconfig.base"}`,
			},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Files: mathTests},
		},
		{
			name:    "ConfigDirInAPathsTarget_Whole",
			extra:   map[string]string{"web/tsconfig.json": `{"compilerOptions": {"paths": {"@lib/*": ["${configDir}/src/lib/*"]}}}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "web/tsconfig.json spells ${configDir}"},
		},
		{
			name:    "NestedTsconfigDeclaringPaths_Whole",
			extra:   map[string]string{"web/packages/ui/tsconfig.json": `{"compilerOptions": {"paths": {"@ui/*": ["src/*"]}}}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "web/packages/ui/tsconfig.json sets paths or baseUrl"},
		},
		{
			name:    "TsconfigExtendingAPackage_Whole",
			extra:   map[string]string{"web/tsconfig.json": `{"extends": "@tsconfig/node20/tsconfig.json"}`},
			changed: []string{"web/src/lib/math.ts"},
			want:    Scope{Whole: true, Fallback: "web/tsconfig.json extends the package @tsconfig/node20/tsconfig.json"},
		},
		{
			name:          "TsconfigExtendingAMissingFile_Whole",
			extra:         map[string]string{"web/tsconfig.json": `{"extends": "./missing"}`},
			changed:       []string{"web/src/lib/math.ts"},
			want:          Scope{Whole: true},
			fallbackOpens: "cannot read web/missing.json: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := tsTree()
			maps.Copy(files, tt.extra)
			worktree := plankit.Repo(t, files)
			got := deriveChanges(worktree, treeDir, tt.changed)
			if tt.fallbackOpens != "" {
				if !strings.HasPrefix(got.Fallback, tt.fallbackOpens) {
					t.Errorf("deriveChanges(%q) Fallback = %q; want prefix %q", tt.changed, got.Fallback, tt.fallbackOpens)
				}
				got.Fallback = ""
			}
			if diff := cmp.Diff(tt.want, got, ignoreChanges); diff != "" {
				t.Errorf("deriveChanges(%q) mismatch (-want +got):\n%s", tt.changed, diff)
			}
		})
	}
}

func TestDeriveCards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	mathSeed := []planparser.Seed{{Ref: "web/src/lib/math.ts", File: "web/src/lib/math.ts"}}
	tests := []struct {
		name string
		// extra are the files the row adds to the shared tree or writes over it.
		extra map[string]string
		seeds []planparser.Seed
		want  Scope
	}{
		{
			name:  "FileSeed_SelectsImporters",
			seeds: mathSeed,
			want:  Scope{Files: mathTests},
		},
		{
			name:  "NewTestInAFolderNamedAsAToolDirectory_SelectsItself",
			extra: map[string]string{"web/src/coverage/limits.test.ts": "import { add } from '../lib/math'\n"},
			seeds: []planparser.Seed{{Ref: "web/src/coverage/limits.test.ts", File: "web/src/coverage/limits.test.ts"}},
			want:  Scope{Files: []string{"src/coverage/limits.test.ts"}},
		},
		{
			name:  "WorkspacesRoot_Whole",
			extra: map[string]string{"package.json": `{"name": "root", "workspaces": ["packages/*"]}`},
			seeds: mathSeed,
			want:  Scope{Whole: true, Fallback: "package.json sets workspaces"},
		},
		{
			name:  "SeedNamingNoFile_Whole",
			seeds: []planparser.Seed{{Ref: "web/src"}},
			want:  Scope{Whole: true, Fallback: "web/src names neither a file nor a module"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := tsTree()
			maps.Copy(files, tt.extra)
			worktree := plankit.Repo(t, files)
			got, err := deriveCards(context.Background(), worktree, treeDir, tt.seeds, noneTracked, typescriptRow, isMarkdown)
			if err != nil {
				t.Fatalf("deriveCards() error = %v; want nil", err)
			}
			if diff := cmp.Diff(tt.want, got, ignoreChanges); diff != "" {
				t.Errorf("deriveCards(%v) mismatch (-want +got):\n%s", tt.seeds, diff)
			}
		})
	}
}
