// reader_test.go covers the reader's specifiers of a TypeScript source and its test side.

package typescriptimpact_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/typescriptimpact"
)

func TestReader_Imports(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		source string
		want   []string
	}{
		{
			name:   "ImportStatements",
			source: "import { a } from './a';\nimport b, * as c from \"./b\"\nimport type { T } from './t'\n",
			want:   []string{"./a", "./b", "./t"},
		},
		{
			name:   "ExportFromButNoOtherExport",
			source: "export * from './x'; export { y } from './y';\nexport const from = 'z';\n",
			want:   []string{"./x", "./y"},
		},
		{
			name:   "SideEffectImport",
			source: "import './polyfill'\n",
			want:   []string{"./polyfill"},
		},
		{
			name:   "ImportAfterAByteOrderMark",
			source: "\ufeffimport { a } from './a'\n",
			want:   []string{"./a"},
		},
		{
			name:   "LiteralDynamicImportAndRequire",
			source: "const m = await import('./lazy');\nconst r = require(\"./cjs\");\nimport x = require('./eq');\n",
			want:   []string{"./lazy", "./cjs", "./eq"},
		},
		{
			name:   "TemplateArgumentWithNoSubstitution",
			source: "const m = await import(`./tpl`);\nconst r = require(`./cjs`);\n",
			want:   []string{"./tpl", "./cjs"},
		},
		{
			name: "VitestLoadersOfTheRealAndTheMockedModule",
			source: "const a = await vi.importActual('./a');\nconst b = await vi.importActual<typeof import('./t')>('./b');\n" +
				"const c = await vi.importMock<{ f: () => void }>(`./c`);\nawait vi.importActual(name);\n",
			want: []string{"./a", "./b", "./t", "./c"},
		},
		{
			name:   "JSXClosingTagOpensNoRegularExpression",
			source: "const v = <p>a</p>{`x\ny`};\nconst m = await import('./after');\nconst w = `z`;\n",
			want:   []string{"./after"},
		},
		{
			name:   "ComputedSpecifiersAndPropertyCalls",
			source: "import(name);\nrequire('./a' + b);\nobj.require('./m');\nimport.meta.url;\n",
		},
		{
			name: "CommentsStringsAndTemplateText",
			source: "#!/usr/bin/env node\n// import './c1'\n/* import './c2' */\nconst s = \"import './s'\";\n" +
				"const t = `import './t' ${ \"from './u'\" }`;\n",
		},
		{
			name:   "ImportInATemplateSubstitution",
			source: "const t = `${ { a: 1 }.a }${await import('./tpl')}`;\n",
			want:   []string{"./tpl"},
		},
		{
			name:   "RegularExpressionHoldingAQuote",
			source: "const re = /'|\"[/]/g;\nimport './after';\n",
			want:   []string{"./after"},
		},
		{
			name:   "DivisionOpensNoRegularExpression",
			source: "const h = (a) / 2 / b;\nimport './a';\n",
			want:   []string{"./a"},
		},
		{
			name:   "StrayBacktickHidesNoLaterImport",
			source: "const v = <p>press ` key</p>;\nconst m = await import('./after');\n",
			want:   []string{"./after"},
		},
		{
			name:   "UnterminatedBlockCommentHidesNoLaterImport",
			source: "const v = <p>src/*</p>;\nconst m = await import('./after');\n",
			want:   []string{"./after"},
		},
		{
			name:   "ImportsAfterLineSeparators",
			source: "// c\u2028\u2028import './a';\nb\u2029import './d';\n",
			want:   []string{"./a", "./d"},
		},
		{
			name:   "SpreadRequire",
			source: "const a = [...require('./x')];\n",
			want:   []string{"./x"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var want []typescriptimpact.Import
			for _, specifier := range tt.want {
				want = append(want, typescriptimpact.Import{From: "src/a.ts", Specifier: specifier})
			}
			got := typescriptimpact.Reader{}.Imports("src/a.ts", []byte(tt.source))
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Imports(%q) mismatch (-want +got):\n%s", tt.source, diff)
			}
		})
	}
}

func TestReader_TestSide(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	row, ok := langtable.Shipped().Lookup("typescript")
	if !ok {
		t.Fatal(`Shipped().Lookup("typescript") found no row; want one`)
	}
	tests := []struct {
		rel  string
		want bool
	}{
		{"src/math.test.ts", true},
		{"src/view.spec.tsx", true},
		{"test/helpers/setup.ts", true},
		{"tests/fixtures/data.json", true},
		{"src/__tests__/util.ts", true},
		{"src/__snapshots__/math.test.ts.snap", true},
		{"src/__mocks__/api.ts", true},
		{"src/math.ts", false},
		{"src/testing/util.ts", false},
	}
	for _, tt := range tests {
		if got := (typescriptimpact.Reader{}).TestSide(row, tt.rel); got != tt.want {
			t.Errorf("TestSide(%q) = %t; want %t", tt.rel, got, tt.want)
		}
	}
}
