// orchprompt.go renders ORCH.md at the Bolt checkout's root for a reader:
// what an orch session of the hub reads at its launch, from heddle's orch-prompt entries and the orch role.

package heddleengine

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// OrchPromptFileName is the Bolt checkout's file that shows what an orch session of the hub reads at its launch.
const OrchPromptFileName = "ORCH.md"

// orchPromptIntro opens the orch prompt file under its title and says how each of its parts is changed.
const orchPromptIntro = "What an orch session of this hub reads at its launch, in the order it reads it.\n" +
	"lym rewrites this file whole at every heddle write and when a new lym is installed; never edit it.\n" +
	"\n" +
	"- **System prompt** — the heddle entries aimed at `" + OrchPromptTarget + "`, appended to the session's system prompt.\n" +
	"  Change one with `lym heddle set`, and a shipped one through an override (`lym heddle set --layer " + OverrideLayer + "`).\n" +
	"- **Orch role** — the procedure the session's first message sends it to read. It ships with lym: change it through a task on lym.\n" +
	"- **Side files** — the files beside the role, each read on the event the role names. They ship with the role.\n" +
	"\n" +
	"The system prompt also carries the entries `" + OverviewFileName + "` shows for every session of the orch's engine, and lym's own launch text.\n" +
	"Each operator's own entries, kept outside every repository, are left out here; `lym heddle list` shows them.\n" +
	"The role points to every request mail's side file here; one orch's own copy points to one only while that mail can reach it.\n"

// OrchSideFile is one file beside the orch role, with the event the role names for reading it.
type OrchSideFile struct {
	Name  string
	Event string
}

// OrchRole is the orch role's text as a reader of the whole hub sees it, and the side files it lists in its order.
type OrchRole struct {
	Text      string
	SideFiles []OrchSideFile
}

// OrchRoleReader returns the orch role for the orch prompt file.
type OrchRoleReader func() (OrchRole, error)

var installedOrchRoleReader atomic.Pointer[OrchRoleReader]

// InstallOrchRoleReader stores r as the process's orch role reader.
// It returns a function that reinstates the previous one.
// The role ships with the orch module, which renders it, so the reader is installed by the program that links both.
func InstallOrchRoleReader(r OrchRoleReader) (restore func()) {
	previous := installedOrchRoleReader.Swap(&r)
	return func() { installedOrchRoleReader.Store(previous) }
}

// RenderOrchPrompt rewrites OrchPromptFileName in the Bolt checkout boltDir and reports whether the file changed.
// It renders from the installed orch role and heddle's layers in boltDir.
// With no reader installed it writes nothing and reports no change.
// It shows the shipped entries with any override in force.
// It leaves the operator layer out, since the file is shared through the Bolt checkout and that layer is one machine's.
// It shows each entry whatever its condition, marked with the condition's glob.
// It takes no lock; the caller holds the Bolt write lock.
func RenderOrchPrompt(boltDir string) (bool, error) {
	reader := installedOrchRoleReader.Load()
	if reader == nil {
		return false, nil
	}
	role, err := (*reader)()
	if err != nil {
		return false, fmt.Errorf("read the orch role: %w", err)
	}
	return renderOrchPrompt(boltDir, role)
}

// renderOrchPrompt rewrites OrchPromptFileName in boltDir from role and heddle's layers there.
// It reports whether the file changed.
func renderOrchPrompt(boltDir string, role OrchRole) (bool, error) {
	layers, err := ReadLayers(boltDir, "")
	if err != nil {
		return false, err
	}
	return writeChanged(boltDir, OrchPromptFileName, orchPromptText(layers, role))
}

// orchPromptText renders the orch prompt file from layers and role.
// The entries aimed at the orch-prompt target come first, in render order.
// Each sits under a heading naming its slug and source.
// The role follows, then a table of its side files.
// Each text sits in a fenced block, so its own headings never nest into the file's.
func orchPromptText(layers Layers, role OrchRole) string {
	var out strings.Builder
	out.WriteString("# Orch prompt\n\n" + orchPromptIntro)
	if layers.OverrideWarning != "" {
		fmt.Fprintf(&out, "\nNote: %s\n", layers.OverrideWarning)
	}
	out.WriteString("\n## System prompt\n\nThe heddle entries aimed at `" + OrchPromptTarget + "`, in the order they are appended.\n")
	for _, entry := range layers.Ordered() {
		if !reachesFileTarget(OrchPromptTarget, entry.Targets) {
			continue
		}
		fmt.Fprintf(&out, "\n### `%s` — %s%s\n\n%s", entry.Slug, entrySource(entry), conditionNote(entry), fenced("markdown", strings.Trim(entry.Text, "\n")))
	}
	out.WriteString("\n## Orch role\n\nShipped with lym; change it through a task on lym.\n\n")
	out.WriteString(fenced("markdown", strings.Trim(role.Text, "\n")))
	out.WriteString("\n## Side files\n\nThe files beside the role, shipped with it, and the event that makes the orch read each.\n\n" +
		"| File | Read |\n|---|---|\n")
	for _, side := range role.SideFiles {
		fmt.Fprintf(&out, "| `%s` | %s |\n", side.Name, tableCell(side.Event))
	}
	return out.String()
}
