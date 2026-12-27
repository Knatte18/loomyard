// menu.go — the numbered, interactive config module picker behind `lym config menu`.

package configcli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
)

// layersHolding returns the names of the layers that hold a file for module, joined by ", ", or "template" when none does.
func (d configDirs) layersHolding(module configreg.Module) string {
	var held []string
	for _, layer := range layerNames {
		path, applies := configengine.LayerFile(d.engineDirs(), module.Spec(), layer)
		if !applies {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			held = append(held, string(layer))
		}
	}
	if len(held) == 0 {
		return string(configengine.LayerTemplate)
	}
	return strings.Join(held, ", ")
}

// menu presents an interactive picker of available config modules and edits the one chosen.
// It prints the modules as a numbered list on out.
// Each module is marked with the layers that hold a file, as "(default, local)", or "(template)" when none does.
// It reads the choice as one line from in: a module's number, counted from 1, or 'q', which quits with 0.
// A saved edit then calls dirs.afterWrite, when it is set, with the module's name.
// It returns the exit code.
func menu(dirs configDirs, in io.Reader, out io.Writer, edit configengine.EditorFunc, sync syncFunc, commit hubCommitFunc, terminal bool) int {
	if !terminal {
		return output.Err(out, noTerminalRefusal("", ""))
	}
	modules := configreg.Modules()

	logger.FlushWarnings()
	for i, mod := range modules {
		fmt.Fprintf(out, "%d) %s (%s)\n", i+1, mod.Name, dirs.layersHolding(mod))
	}

	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		fmt.Fprintf(out, "read input: %v\n", err)
		return 1
	}
	line = strings.TrimSpace(line)

	if line == "q" {
		return 0
	}

	num, err := strconv.Atoi(line)
	if err != nil {
		fmt.Fprintf(out, "invalid input: must be a number or 'q'\n")
		return 1
	}
	if num < 1 || num > len(modules) {
		fmt.Fprintf(out, "invalid selection: %d (must be 1-%d or 'q')\n", num, len(modules))
		return 1
	}

	module := modules[num-1].Name
	code := editOne(dirs, out, module, edit, sync, commit)
	if code == 0 && dirs.afterWrite != nil {
		dirs.afterWrite(module)
	}
	return code
}
