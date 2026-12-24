// orchprompt_test.go drives the orch prompt file's render over temporary directories standing in for the Bolt checkout.

package heddleengine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenderOrchPrompt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bolt := t.TempDir()
	saveStore(t, bolt, Store{Entries: []Entry{
		entryFor("orch-notes", "# Orch notes\n\nStay calm.", 50, OrchPromptTarget),
		entryFor("house-rules", "Be kind.", 10, "claude-file"),
	}})
	role := OrchRole{
		Text: "# Hub orchestrator\n\nUse ```go fences.\n",
		SideFiles: []OrchSideFile{
			{Name: "role-chases.md", Event: "on a line opening `[dobby chase]`."},
			{Name: "role-slack.md", Event: "on Slack mail | before a post."},
		},
	}

	changed, err := renderOrchPrompt(bolt, role)
	if err != nil || !changed {
		t.Fatalf("renderOrchPrompt() = %v, %v; want true, nil", changed, err)
	}
	data, err := os.ReadFile(filepath.Join(bolt, OrchPromptFileName))
	if err != nil {
		t.Fatalf("read %s: %v", OrchPromptFileName, err)
	}
	text := string(data)

	ordered := []string{
		"\n## System prompt\n",
		"\n### `" + GlossarySlug + "` — lym\n\n```markdown\n",
		"\n### `orch-notes` — **repo**\n\n```markdown\n# Orch notes\n\nStay calm.\n```\n",
		"````markdown\n# Hub orchestrator\n\nUse ```go fences.\n````\n",
		"\n## Side files\n\n",
		"| File | Read |\n|---|---|\n| `role-chases.md` | on a line opening `[dobby chase]`. |\n| `role-slack.md` | on Slack mail \\| before a post. |\n",
	}
	last := -1
	for _, want := range ordered {
		index := strings.Index(text, want)
		if index < 0 {
			t.Errorf("orch prompt file lacks %q:\n%s", want, text)
			continue
		}
		if index <= last {
			t.Errorf("orch prompt file holds %q at %d, before the part above it at %d:\n%s", want, index, last, text)
		}
		last = index
	}
	if strings.Contains(text, "house-rules") {
		t.Errorf("orch prompt file shows house-rules, an entry aimed at no orch-prompt target:\n%s", text)
	}

	if changed, err := renderOrchPrompt(bolt, role); err != nil || changed {
		t.Errorf("second renderOrchPrompt() = %v, %v; want false, nil", changed, err)
	}

	unread := t.TempDir()
	if changed, err := RenderOrchPrompt(unread); err != nil || changed {
		t.Errorf("RenderOrchPrompt() with no role reader = %v, %v; want false, nil", changed, err)
	}
	if _, err := os.Stat(filepath.Join(unread, OrchPromptFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("RenderOrchPrompt() with no role reader left %s: %v; want no file", OrchPromptFileName, err)
	}
}
