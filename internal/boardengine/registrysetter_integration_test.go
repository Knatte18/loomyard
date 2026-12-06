// registrysetter_integration_test.go covers RegisterMachine over a real board repository and a bare origin.
// It adds a second clone for the clashing registration.

package boardengine

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRegisterMachine drives a registration through its pull, commit and push, then a repeat and another clone's clash.
// Which registration clashes and how a rename moves names is tested over in-memory registries.
func TestRegisterMachine(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	installReplayers()
	f := newOwnerFixture(t, "neve")
	reg := Registration{Identity: machinename.Identity{ID: "id-a", Name: "osl46", Former: []string{"neve"}}}

	wrote, err := RegisterMachine(f.boardDir, reg)
	if err != nil || !wrote {
		t.Fatalf("RegisterMachine() = %t, %v; want true, nil", wrote, err)
	}
	want := Registry{"id-a": {Name: "osl46", Former: []string{"neve"}}}
	if got := f.originOwners(t).Registry; !reflect.DeepEqual(got, want) {
		t.Errorf("origin registry = %v; want %v", got, want)
	}

	head := gitkit.RevParse(t, f.bare, "main")
	wrote, err = RegisterMachine(f.boardDir, reg)
	if err != nil || wrote {
		t.Fatalf("RegisterMachine() again = %t, %v; want false, nil", wrote, err)
	}
	if got := gitkit.RevParse(t, f.bare, "main"); got != head {
		t.Errorf("origin head = %s after a repeat; want it to stay %s", got, head)
	}

	wrote, err = RegisterMachine(f.otherDir, Registration{Identity: machinename.Identity{ID: "id-b", Name: "osl46"}})
	var refusal *RegistrationError
	if !errors.As(err, &refusal) || wrote {
		t.Fatalf("RegisterMachine() from the second clone = %t, %v; want false and a *RegistrationError", wrote, err)
	}
	if refusal.Machine != "osl46" {
		t.Errorf("refusal machine = %q; want osl46", refusal.Machine)
	}
	if got := gitkit.RevParse(t, f.bare, "main"); got != head {
		t.Errorf("origin head = %s after a refusal; want it to stay %s", got, head)
	}
}
