// builder_test.go tests that the builder places every setter's value and that a built snapshot is its own copy.

package fabrickit_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/fabrickit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBuilder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	b := fabrickit.NewSnapshot().
		LocalRef(fabriccore.StoreCode, "refs/heads/one", "one").
		Anchor("one", "one").
		Seam(fabriccore.SeamRunLocks, true)
	built := b.Build()
	b.LocalRef(fabriccore.StoreCode, "refs/heads/two", "two").
		Anchor("two", "two").
		Seam(fabriccore.SeamRunLocks, false)

	want := fabriccore.Snapshot{
		Stores:  map[fabriccore.Store]fabriccore.StoreRefs{fabriccore.StoreCode: {Local: fabriccore.Refs{"refs/heads/one": "one"}}},
		Anchors: map[string]string{"one": "one"},
		Seams:   map[fabriccore.RequiredSeam]bool{fabriccore.SeamRunLocks: true},
	}
	if !reflect.DeepEqual(built, want) {
		t.Errorf("snapshot after later setters = %+v; want %+v", built, want)
	}
}
