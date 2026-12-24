// autonomypage.go renders AUTONOMY.md, the readable page of the root's resolved autonomy table.
// It also holds the README's link to the page.

package boardengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// AutonomyPageFile is the name of the render output that holds the root's resolved autonomy table.
const AutonomyPageFile = "AUTONOMY.md"

// autonomyLinkText is the README's link from the root's Autonomy cell to the page.
const autonomyLinkText = " · [table](" + AutonomyPageFile + ")"

// addAutonomyPage adds the autonomy page to files when modes carry the key names the table renders with.
func addAutonomyPage(files map[string]string, modes *BeamModes) {
	if modes != nil && len(modes.TableKeys) > 0 {
		files[AutonomyPageFile] = renderAutonomyPage(modes)
	}
}

// renderAutonomyPage renders the root's resolved autonomy table as Markdown.
// Below the table, it lists each refused and each unread entry with its way forward.
// modes must not be nil.
func renderAutonomyPage(modes *BeamModes) string {
	lines := []string{
		"# Autonomy",
		"",
		"This is the root's table as read on the machine the README names.",
		"A beam's own overrides show in `lym beam autonomy` run in that beam.",
		"An override of a cell is set under the config key `" + modes.TableKeys[stopclass.KeyAutonomyCells] + "`,",
		"in the root's file for the root and in a beam's own file for that beam.",
		"",
	}
	if !modes.RootCells.Read {
		lines = append(lines,
			"The root's autonomy level did not read, so the table below is the shipped one.",
			"`lym beam autonomy` prints the way forward.",
			"",
		)
	}
	lines = append(lines, stopclass.RenderActions(modes.TableKeys, modes.RootCells), "")
	for _, refused := range modes.RootCells.Refused {
		lines = append(lines, "- Refused: `"+refused.Name+"` = `"+refused.Value+"` in "+refused.Source+". "+refused.WayForward)
	}
	for _, unread := range modes.RootCells.Unread {
		lines = append(lines, "- Not read: "+unread.Place+". "+unread.WayForward)
	}
	return strings.Join(lines, "\n") + "\n"
}
