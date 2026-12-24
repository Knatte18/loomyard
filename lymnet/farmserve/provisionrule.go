// provisionrule.go decides why the farm refuses to start meeting a caller's Provision.

package farmserve

import (
	"fmt"

	"github.com/Knatte18/lymnet/farmcore"
)

// provisionStartFacts is what has been read so far about a caller's Provision;
// a fact not read yet is zero.
type provisionStartFacts struct {
	// admission and admissionRefusal are the policy's verdict on the caller and its wording.
	admission        farmcore.Admission
	admissionRefusal string
	// decodeErr is why the Provision's body does not decode.
	decodeErr error
	// streamErr is why a stream for a toolchain the caller sends cannot open.
	streamErr error
}

// provisionStartRefusal returns why the Provision is answered down, empty when no fact refuses it.
// keptOff says the refusal is for a row this machine keeps off.
func provisionStartRefusal(f provisionStartFacts) (refusal string, keptOff bool) {
	switch {
	case f.admission == farmcore.AdmitRowKeptOff || f.admission == farmcore.AdmitRowUnnamed:
		return f.admissionRefusal, true
	case f.decodeErr != nil:
		return fmt.Sprintf("the caller's provision request does not decode: %v; "+
			"way forward: deploy a newer lym release on either machine, which their peer link carries to the other",
			f.decodeErr), false
	case f.streamErr != nil:
		return fmt.Sprintf("the farm takes no toolchain distribution from the caller: %v", f.streamErr), false
	}
	return "", false
}
