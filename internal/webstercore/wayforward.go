// wayforward.go renders the way-forward clause that ends a refusal.

package webstercore

import (
	"fmt"
	"strings"
)

// WayForwardSteps renders an ordered step list as `way forward: 1) <a>; 2) <b>`, or `way forward: <a>` for one step.
// It returns "" for no steps.
// Each step must be a distinct action that does not restate another.
func WayForwardSteps(steps ...string) string {
	switch len(steps) {
	case 0:
		return ""
	case 1:
		return "way forward: " + steps[0]
	}
	numbered := make([]string, len(steps))
	for i, s := range steps {
		numbered[i] = fmt.Sprintf("%d) %s", i+1, s)
	}
	return "way forward: " + strings.Join(numbered, "; ")
}
