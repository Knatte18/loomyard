// lint_test.go lints small source trees whose help texts reach the declared cap in each form the lint reads.

package helplint_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/helplint"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLintReportsEachHelpTextOverTheDeclaredCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const capFile = "package p\n\n// limit caps a help text.\n//\n//lym:help-cap\nconst limit = 10\n"
	over := func(place, size string) string {
		return place + ": the help text is " + size + " bytes; the cap is 10, so move the long page into the package doc"
	}
	tests := []struct {
		name    string
		files   map[string]string
		want    helplint.Report
		wantErr bool
	}{
		{
			name:  "a tree with no cap",
			files: map[string]string{"a.go": "package p\n\nvar c = Command{Long: `12345678901`}\n"},
		},
		{
			name:  "a literal at the cap and one a byte over it",
			files: map[string]string{"cap_test.go": capFile, "a.go": "package p\n\nvar c = Command{Long: `1234567890`}\nvar d = Command{Long: `12345678901`}\n"},
			want:  helplint.Report{Cap: 10, Findings: []string{over("a.go:4", "11")}},
		},
		{
			name: "a constant of another package, joined and formatted",
			files: map[string]string{
				"go.mod":      "module example.com/m\n",
				"cap_test.go": capFile,
				"n/n.go":      "package n\n\nconst Name = \"12345\"\nconst Days = 14\n\nfunc Key(path string) string { return Name + \".\" + path }\n",
				"a.go": "package p\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/m/n\"\n)\n\n" +
					"var c = Command{Long: \"123456\" + n.Name}\n" +
					"var d = Command{Long: fmt.Sprintf(`100%% %[2]d %[1]s`, n.Name, n.Days)}\n" +
					"var e = Command{Long: n.Key(\"123456\")}\n",
			},
			want: helplint.Report{Cap: 10, Findings: []string{over("a.go:9", "11"), over("a.go:10", "13"), over("a.go:11", "12")}},
		},
		{
			name: "a text a function's parameter fills, at its call",
			files: map[string]string{
				"go.mod":      "module example.com/m\n",
				"cap_test.go": capFile,
				"n/n.go":      "package n\n\nfunc Verb(use, long string) Command { return Command{Use: use, Long: long + \".\"} }\n",
				"a.go":        "package p\n\nimport \"example.com/m/n\"\n\nvar c = n.Verb(\"c\", \"1234567890\")\nvar d = n.Verb(\"a long use\", \"1\")\n",
			},
			want: helplint.Report{Cap: 10, Findings: []string{over("a.go:5", "11")}},
		},
		{
			name: "the longest text a variable is set to",
			files: map[string]string{"cap_test.go": capFile, "a.go": "package p\n\nfunc verb(on bool) Command {\n\tlong := \"1\"\n" +
				"\tif on {\n\t\tlong = \"1234567890\"\n\t}\n\treturn Command{Long: long + \".\"}\n}\n"},
			want: helplint.Report{Cap: 10, Findings: []string{over("a.go:8", "11")}},
		},
		{
			name: "a part known only at run time counts nothing",
			files: map[string]string{"cap_test.go": capFile, "a.go": "package p\n\n" +
				"func again() string { return \"1\" + again() }\n" +
				"var c = Command{Long: \"12345\" + again()}\nvar d = Command{Long: \"12345678901\" + name()}\nvar e = Texts{Long: c.Long}\n"},
			want: helplint.Report{Cap: 10, Findings: []string{over("a.go:5", "at least 11")}, Unread: []string{"a.go:4: at least 6 bytes read; the cap is 10"}},
		},
		{
			name: "a package constant named Long, an assigned field and a filler with no call",
			files: map[string]string{
				"go.mod":      "module example.com/m\n",
				"cap_test.go": capFile,
				"n/n.go":      "package n\n\nconst Long = \"12345678901\"\n",
				"a.go": "package p\n\nimport \"example.com/m/n\"\n\n" +
					"func verb(long string) Command { return Command{Long: long + \"12345678901\"} }\n" +
					"var c = Command{Long: n.Long}\n\n" +
					"func copied(all []Command) {\n\tfor _, n := range all {\n\t\t_ = Command{Long: n.Long}\n\t}\n}\n",
				"b.go": "package p\n\nfunc set(c *Command) {\n\tc.Long = \"123456789012\"\n\tc.Long += \"1\"\n}\n",
			},
			want: helplint.Report{
				Cap:      10,
				Findings: []string{over("a.go:6", "11"), over("b.go:4", "12"), over("a.go:5", "at least 11")},
				Unread:   []string{"b.go:5: at least 0 bytes read; the cap is 10"},
			},
		},
		{
			name: "a parameter set again and a width an argument gives",
			files: map[string]string{"cap_test.go": capFile, "a.go": "package p\n\nimport \"fmt\"\n\n" +
				"func verb(long string) Command {\n\tlong = long + tail()\n\treturn Command{Long: long}\n}\n\n" +
				"var c = verb(\"12345\")\nvar d = Command{Long: fmt.Sprintf(\"%*d\", 3, 1)}\n"},
			want: helplint.Report{Cap: 10, Unread: []string{
				"a.go:11: at least 3 bytes read; the cap is 10",
				"a.go:10: at least 5 bytes read; the cap is 10",
			}},
		},
		{
			name: "a name and a closure of the same name declared elsewhere",
			files: map[string]string{"cap_test.go": capFile, "a.go": "package p\n\n" +
				"func a() Command {\n\tverb := func(long string) Command { return Command{Long: long} }\n\treturn verb(\"1\")\n}\n\n" +
				"func b(on bool) Command {\n\tverb := func(use string) Command { return Command{Use: use} }\n\tverb(\"12345678901\")\n" +
				"\tlong := \"1\"\n\tif on {\n\t\tlong := \"12345678901\"\n\t\tlog(long)\n\t}\n" +
				"\tfunc(long string) { long = \"12345678901\" }(\"\")\n\treturn Command{Long: long}\n}\n\n" +
				"var set func(string) Command\n\n" +
				"func init() {\n\tset = func(long string) Command { return Command{Long: long} }\n}\n\n" +
				"func c() Command { return set(\"12345678901\") }\n"},
			want: helplint.Report{Cap: 10, Findings: []string{over("a.go:26", "11")}},
		},
		{
			name:    "two constants that carry the marker",
			files:   map[string]string{"cap_test.go": capFile, "b_test.go": capFile},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, content := range tt.files {
				file := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := helplint.Lint(root, []string{".go"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("Lint error = %v; want an error: %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Lint = %+v; want %+v", got, tt.want)
			}
		})
	}
}
