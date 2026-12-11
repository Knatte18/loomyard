// tenting.go resolves the tenter a gate call's local shells and a card's raw Verify line run inside.

package gatecli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// resolveConfinement sets the tenter the call's local shells run inside, unless the call has resolved it already,
// so a call resolves it, and checks a start of tenter, once.
// root is the tree the shells run under.
// It returns the refusal's text, opening with verb, the name of the call, or "" once the confinement is set.
func (request *testRequest) resolveConfinement(verb string, location *lymcwd.Location, inHub bool, root string) string {
	if request.confinementResolved {
		return ""
	}
	confinement, err := codeRunConfinement(location, inHub, root)
	if err != nil {
		return fmt.Sprintf("%s: %v, then re-run the same command", verb, err)
	}
	request.confinement, request.confinementResolved = confinement, true
	return ""
}

// confinedEnv returns the entries of env the gate set itself, which a shell inside tenter must get again.
// hubEnv holds the hub env module's entries, and ownEnv those of the tier or the build step.
// The slot the command runs in is among them.
func confinedEnv(env, hubEnv, ownEnv []string) []string {
	return callEnvEntries(env, append(gateSetEnvNames(hubEnv, ownEnv), gateslot.InheritEnv))
}

// codeRunConfinement returns the tenter code in the tree at root runs inside, read through location's config layers.
// In a hub the code runs on the account the hub's engine reads for location; outside every hub it names none.
// Its error names the way forward, and the code must not run.
func codeRunConfinement(location *lymcwd.Location, inHub bool, root string) (tenting.Confinement, error) {
	var accounts shuttleengine.TentAccountReader
	if inHub {
		accounts = hubgeom.TentAccounts(location)
	}
	return shuttleengine.CodeRunConfinement(configDirs(location, inHub), root, location.AnchorPath(), accounts)
}
