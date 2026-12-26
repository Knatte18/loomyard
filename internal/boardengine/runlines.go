// runlines.go renders the fields and run settings of an entry that change how its run goes, one line each.

package boardengine

import (
	"encoding/json"
	"slices"
	"strings"
)

// runFieldLines returns one `<key>: <value>` line per field of t that changes how its run goes, in a fixed order.
// It leaves out the run settings and the Recipe cell.
// on_land names the action that runs once the task lands, and chore the note that filed the task.
// A field left empty gives no line.
func runFieldLines(t Task) []string {
	var lines []string
	if t.OnLand != "" {
		lines = append(lines, onLandKey+": "+t.OnLand)
	}
	if t.Chore != "" {
		lines = append(lines, choreKey+": "+t.Chore)
	}
	return lines
}

// settingLines returns one `<module>: <key path> <value>` line per leaf of a task's run settings.
// Nested keys join with dots, and the lines come back sorted.
func settingLines(settings map[string]any) []string {
	var lines []string
	for module, value := range settings {
		lines = appendSettingLeaves(lines, module, "", value)
	}
	slices.Sort(lines)
	return lines
}

// appendSettingLeaves appends one setting line per leaf under value.
// path is the dotted key path from the module down to value.
func appendSettingLeaves(lines []string, module, path string, value any) []string {
	if nested, ok := value.(map[string]any); ok {
		for key, child := range nested {
			childPath := key
			if path != "" {
				childPath = path + "." + key
			}
			lines = appendSettingLeaves(lines, module, childPath, child)
		}
		return lines
	}
	line := module + ":"
	if path != "" {
		line += " " + path
	}
	return append(lines, line+" "+settingValue(value))
}

// settingValue returns a string setting as itself and any other value as compact JSON without HTML escaping.
func settingValue(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	// The value was decoded from the board's JSON, so it always encodes back.
	// HTML escaping is off so a list holding <, > or & renders as stored.
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return strings.TrimSuffix(out.String(), "\n")
}
