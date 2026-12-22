// cli_test.go covers how `lym sandbox` reads its command line into a request, and its help.
// The reading is internal: the verb's output shows only the judge's answer, never the request it judged.

package sandboxcli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReadCommandLine pins the request each command line reads into, and the lines it refuses.
func TestReadCommandLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		words   []string
		want    commandLine
		wantErr bool
	}{
		{name: "ConfigSetWithValuesAsNextWords",
			words: []string{"lyt", "config", "shuttle", "--set", "deny_python=true", "--layer", "default", "--why", "trial"},
			want: commandLine{request: sandboxhub.Request{Target: "lyt", Row: "config", Payload: "shuttle", Flags: []sandboxhub.FlagValue{
				{Name: "set", Value: "deny_python=true"}, {Name: "layer", Value: "default"}, {Name: "why", Value: "trial"}}}}},
		{name: "SwitchTakesNoValueAndSlugFillsFirst",
			words: []string{"lyt", "loom", "resume", "some-task", "--no-wait"},
			want: commandLine{request: sandboxhub.Request{Target: "lyt", Row: "loom resume", Slug: "some-task",
				Flags: []sandboxhub.FlagValue{{Name: "no-wait", Value: "true"}}}}},
		{name: "PayloadOpeningWithDashAfterSeparator",
			words: []string{"lyt", "board", "find", "--", "-rf"},
			want:  commandLine{request: sandboxhub.Request{Target: "lyt", Row: "board find", Payload: "-rf"}}},
		{name: "RecordsSlugThenPath",
			words: []string{"lyt", "records", "some-task", "_lym/landing/summary.md"},
			want:  commandLine{request: sandboxhub.Request{Target: "lyt", Row: "records", Slug: "some-task", Payload: "_lym/landing/summary.md"}}},
		{name: "ValueAfterEqualsAndAsNextWord",
			words: []string{"lyt", "config", "shuttle", "--set=a=1", "--set", "b=2"},
			want: commandLine{request: sandboxhub.Request{Target: "lyt", Row: "config", Payload: "shuttle",
				Flags: []sandboxhub.FlagValue{{Name: "set", Value: "a=1"}, {Name: "set", Value: "b=2"}}}}},
		{name: "UndeclaredFlagReachesTheJudge",
			words: []string{"lyt", "board", "upsert", "{}", "--body-file", "x"},
			want: commandLine{request: sandboxhub.Request{Target: "lyt", Row: "board upsert", Payload: "{}",
				Flags: []sandboxhub.FlagValue{{Name: "body-file", Value: "x"}}}}},
		{name: "HelpWord", words: []string{"lyt", "--help"}, want: commandLine{help: true}},
		{name: "HelpWordAfterAOneWordRowReachesTheJudge",
			words: []string{"lyt", "config", "--help"},
			want: commandLine{request: sandboxhub.Request{Target: "lyt", Row: "config",
				Flags: []sandboxhub.FlagValue{{Name: "help", Value: "true"}}}}},
		{name: "HelpWordAfterTheRowReachesTheJudge",
			words: []string{"lyt", "board", "list", "--json"},
			want: commandLine{request: sandboxhub.Request{Target: "lyt", Row: "board list",
				Flags: []sandboxhub.FlagValue{{Name: "json", Value: "true"}}}}},
		{name: "JSONHelp", words: []string{"--json"}, want: commandLine{help: true, jsonValue: "true"}},
		{name: "NoWords", want: commandLine{help: true}},
		{name: "MorePositionalsThanTheRowTakes", words: []string{"lyt", "board", "list", "extra"}, wantErr: true},
		{name: "ValueFlagWithNoValue", words: []string{"lyt", "tender", "pause", "--why"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := readCommandLine(tt.words)

			if (err != nil) != tt.wantErr {
				t.Fatalf("readCommandLine(%q) error = %v; want an error %v", tt.words, err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(commandLine{})); diff != "" {
				t.Errorf("readCommandLine(%q) mismatch (-want +got):\n%s", tt.words, diff)
			}
		})
	}
}

// TestHelpListsEveryRow pins that --help prints every row of the table.
func TestHelpListsEveryRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var out bytes.Buffer

	code := clihelp.Execute(Command(), &out, []string{"--help"})

	if code != 0 {
		t.Fatalf("lym sandbox --help exit = %d; want 0\n%s", code, out.String())
	}
	for _, row := range sandboxhub.Rows() {
		if !strings.Contains(out.String(), "  "+row.ID) {
			t.Errorf("lym sandbox --help names no row %q:\n%s", row.ID, out.String())
		}
	}
}
