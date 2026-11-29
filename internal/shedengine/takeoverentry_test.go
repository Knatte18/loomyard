// takeoverentry_test.go holds shed's takeover entry and fabric's copy of it to the same JSON keys.

package shedengine_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//lym:seam internal/shedengine#Takeover
//lym:seam internal/fabriclayout#TakeoverEntry
func TestTakeoverEntry_DeclaresShedsTakeoverKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	jsonKeys := func(typ reflect.Type) []string {
		var keys []string
		for i := range typ.NumField() {
			key, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			keys = append(keys, key)
		}
		slices.Sort(keys)
		return keys
	}

	got := jsonKeys(reflect.TypeFor[fabriclayout.TakeoverEntry]())
	want := jsonKeys(reflect.TypeFor[shedengine.Takeover]())

	if !slices.Equal(got, want) {
		t.Errorf("TakeoverEntry JSON keys = %q; want those of shed's takeover entry, %q", got, want)
	}
}
