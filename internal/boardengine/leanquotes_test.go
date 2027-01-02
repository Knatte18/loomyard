// leanquotes_test.go covers the check in leanquotes.go through the Board facade:
// which writes put an entry on the profile lean, and which later writes leave it there.

package boardengine_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// leanBody is the body of an entry that asks for two changes, each naming its file and function.
const leanBody = "In `internal/clock/clock.go`, `Format` prints no zone.\nIt shall print the zone after the time.\n" +
	"In `internal/clock/parse.go`, `Parse` refuses a space.\nIt shall trim the text first.\n"

// leanQuote returns a quote as a payload holds it.
func leanQuote(where, what string) map[string]any {
	return map[string]any{"where": where, "what": what}
}

func TestLeanProfileNeedsQuotesFromTheBody(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	format := leanQuote("In `internal/clock/clock.go`, `Format`", "It shall print the zone after the time.")
	parse := leanQuote("In `internal/clock/parse.go`, `Parse`", "It shall trim the text first.")
	// lean returns the payload that puts the task fix on lean for its first change, with extra laid over it.
	lean := func(extra map[string]any) map[string]any {
		fields := map[string]any{"slug": "fix", "profile": "lean", "touches": []string{"internal/clock/clock.go"}, "lean_quotes": []any{format}}
		maps.Copy(fields, extra)
		return fields
	}
	without := func(key string) map[string]any {
		fields := lean(nil)
		delete(fields, key)
		return fields
	}

	tests := []struct {
		name string
		// writes are upserts of the task fix, which starts on no profile with leanBody; all but the last must pass.
		writes []map[string]any
		// refusal is a part of the last write's refusal, empty when it passes.
		refusal string
		// wantQuotes is how many quotes the task holds after the last write.
		wantQuotes int
	}{
		{"one quoted change", []map[string]any{lean(nil)}, "", 1},
		{"two quoted changes", []map[string]any{lean(map[string]any{"lean_quotes": []any{format, parse}})}, "", 2},
		{"three quotes", []map[string]any{lean(map[string]any{"lean_quotes": []any{format, parse, parse}})}, "name 3 changes", 0},
		{"no quotes", []map[string]any{without("lean_quotes")}, "gives no lean_quotes", 0},
		{"a quote with no what", []map[string]any{lean(map[string]any{"lean_quotes": []any{leanQuote("`Format`", " ")}})}, `quote 1 of its lean_quotes has no "what"`, 0},
		{"a quote in other words", []map[string]any{lean(map[string]any{"lean_quotes": []any{format, leanQuote("`Parse`", "It shall trim the text.")}})},
			`the "what" of quote 2`, 0},
		{"no touches", []map[string]any{without("touches")}, "touches name no file", 0},
		{"touches that name a directory alone", []map[string]any{lean(map[string]any{"touches": []string{"internal/clock"}})}, "touches name no file", 0},
		{"a later body without the quoted words", []map[string]any{lean(nil), {"slug": "fix", "body": "Make the clock better."}}, "does not hold word for word", 1},
		{"a later body that keeps the quoted words", []map[string]any{lean(nil), {"slug": "fix", "body": "Seen today.\n" + leanBody}}, "", 1},
		{"a later body without the quoted words, and light", []map[string]any{lean(nil), {"slug": "fix", "body": "Make the clock better.", "profile": "light"}}, "", 1},
		{"lean again on the quotes of an earlier write", []map[string]any{lean(nil), {"slug": "fix", "profile": "light"}, without("lean_quotes")}, "gives no lean_quotes", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newTestBoard(t)
			writes := slices.Concat([]map[string]any{{"slug": "fix", "title": "Fix", "kind": "task", "labels": bugLabels, "body": leanBody}}, tt.writes)
			for i, fields := range writes {
				_, err := b.UpsertTask(fields)
				if i < len(writes)-1 || tt.refusal == "" {
					if err != nil {
						t.Fatalf("UpsertTask(%v) = %v; want nil", fields, err)
					}
					continue
				}
				for _, want := range []string{tt.refusal, `"fix"`, "way forward: set its profile to light"} {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("UpsertTask(%v) = %v; want a refusal holding %q", fields, err, want)
					}
				}
			}
			task, _, err := b.GetTask("fix")
			if err != nil || len(task.LeanQuotes) != tt.wantQuotes {
				t.Fatalf("GetTask(fix) = %+v, %v; want %d lean quotes", task, err, tt.wantQuotes)
			}
			if want := (boardengine.LeanQuote{Where: "In `internal/clock/clock.go`, `Format`", What: "It shall print the zone after the time."}); tt.wantQuotes > 0 && task.LeanQuotes[0] != want {
				t.Errorf("first lean quote = %+v; want %+v", task.LeanQuotes[0], want)
			}
		})
	}
}
