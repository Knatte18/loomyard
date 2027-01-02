// parse_fuzz_test.go holds the property that no line of a card file is lost, over stored and fuzzed card bodies.

package planparser_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func FuzzParsePlan_EveryCardLineIsReadOrRefused(f *testing.F) {
	tiergate.Require(f, 0)
	for _, body := range []string{
		"\n**Edit:**\n- `internal/x/a.go#Run`\n- `internal/x/a.go#T.M` -> `func (t T) M(n int)`\n\n**Uses:**\n- `internal/y/b.go`\n**Intent:** why\nmore\n",
		"**Create:**\n- `plan:internal/x#New` -> `func New() int`\n- `a.go` -> b\n**After:**\n- `1-first`\n**Commit:** `add New`\n**Verify:** `go test ./x`\n",
		"**Rename:**\n- `a.go` -> `b.go`\n- a.go to b.go\n**ImpactSummary:** two files\nand a line\n**Delete:**\n- c.go\n",
		"**Move:**\n**Prosa:**\n- `docs/a.md`\n**Custom:**\n- `//tools/x`\n**Intent:**\n```\n**Edit:**\n```\n- listed\n",
		"text\n**Edit:**\n- `a.go`\ntext\n",
		"**What:** old\n**Edits:** a.go\n",
	} {
		f.Add(body)
	}
	f.Fuzz(func(t *testing.T, body string) {
		const marker = "qzmarkzq"
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if strings.TrimSpace(line) == "" {
				continue
			}
			marked := append([]string(nil), lines...)
			marked[i] = line + " " + marker
			if codefence.Lines(marked)[i] {
				// A fenced code block may stand outside every field, where its text belongs to none.
				continue
			}
			files := map[string]string{
				"00-overview.md": minimalOverview,
				"01-only.md":     "# Card 1 — only\n" + strings.Join(marked, "\n"),
			}
			plan, err := planparser.ParsePlanFrom(langtable.HubWithLanguages, "plan", func(name string) ([]byte, error) {
				return []byte(files[name]), nil
			})
			if err != nil {
				continue
			}
			card := plan.Cards[0]
			// A retired label keeps no content, and its own presence refuses the card later.
			if len(card.RetiredLabels) > 0 {
				continue
			}
			card.Text = ""
			if !strings.Contains(fmt.Sprintf("%+v", card), marker) {
				t.Errorf("ParsePlanFrom() dropped line %d, %q, of the card body %q; want it read or refused", i+1, marked[i], body)
			}
		}
	})
}
