// confinement.go refuses every start of an area, since lym builds and applies no confinement of its own.

package areaengine

import "fmt"

// CheckConfinement refuses the start of every area.
// The area's confinement lives in the tenter module, which lym does not call yet,
// so an area lym started would run its hub with no fence around it.
// The refusal names the way forward: turn the hub's area.enabled off and start the hub without an area.
func CheckConfinement() error {
	return fmt.Errorf("area: the area's confinement lives in tenter, which lym does not call yet, so no hub starts in an area; "+
		"way forward: turn the area off with `lym config %s --set %s=false` from a host shell, then start the hub without it",
		ConfigModule, EnabledKey)
}
