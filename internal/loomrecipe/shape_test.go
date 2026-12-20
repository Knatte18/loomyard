// shape_test.go holds the told-field threading test of the list New builds,
// and the producer types the expected row tables read.

package loomrecipe

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var (
	dependencyAwaitType = reflect.TypeOf(loomshed.NewDependencyAwait("", "", loomshed.DependencyAwaitDeps{}))
)

// blockProducerType returns the concrete type of the Block engine's producer for the Motif and Arras rows.
// shedrecipe does not export that type, so the test builds the producer and reads its type.
func blockProducerType() reflect.Type {
	construct, err := shedrecipe.Lookup(shedrecipe.EngineBlock)
	if err != nil {
		panic(err)
	}
	p, err := construct(shedrecipe.RowIdentity{Name: loomshed.NameMotif}, nil, shedrecipe.Env{})
	if err != nil {
		panic(err)
	}
	return reflect.TypeOf(p)
}

func TestNew_ToldShedFields(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}

	if shed.StatusPath != paths.StatusPath {
		t.Errorf("shed.StatusPath = %q; want %q", shed.StatusPath, paths.StatusPath)
	}
	if shed.LockPath != paths.LockPath {
		t.Errorf("shed.LockPath = %q; want %q", shed.LockPath, paths.LockPath)
	}
	if shed.StatusLockPath != paths.StatusLockPath {
		t.Errorf("shed.StatusLockPath = %q; want %q", shed.StatusLockPath, paths.StatusLockPath)
	}
	if shed.MaxBounces != paths.MaxBounces {
		t.Errorf("shed.MaxBounces = %d; want %d", shed.MaxBounces, paths.MaxBounces)
	}
}
