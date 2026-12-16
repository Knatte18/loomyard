// identity_test.go covers which subordinate ids the operator has and which of them each peer's runs get.

package farmserve

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSubordinateIDsAreReadByNameOrID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		mustDo(t, os.WriteFile(path, []byte(content), 0o644))
		return path
	}
	both := write("both", "other:100000:65536\noperator:165536:65536\nmalformed\n1000:300000:10\n")
	others := write("others", "other:100000:65536\noperators:165536:65536\n")

	got, err := IDFiles{UIDs: both, GIDs: both}.Read("operator", 1000)

	ranges := []IDRange{{First: 165536, Count: 65536}, {First: 300000, Count: 10}}
	if want := (SubordinateIDs{UIDs: ranges, GIDs: ranges}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Read() = %+v, %v; want %+v", got, err, want)
	}
	if _, err := (IDFiles{UIDs: both, GIDs: others}).Read("operator", 1000); err == nil || !strings.Contains(err.Error(), others) {
		t.Errorf("Read() of a file with no range of the user error = %v; want one naming %s", err, others)
	}
}

func TestEachPeerKeepsAnIdentityOfItsOwn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux, whose files alone belong to a subordinate id")
	}
	// The test owns every directory it makes, so its own uid stands as the second id of the range.
	own := os.Getuid()
	ids := SubordinateIDs{UIDs: []IDRange{{First: own - 1, Count: 2}}, GIDs: []IDRange{{First: 500, Count: 2}}}
	stores := t.TempDir()
	held := filepath.Join(stores, "neve")
	mustDo(t, os.Mkdir(held, 0o700))

	tests := []struct {
		name, peer string
		ids        SubordinateIDs
		want       runIdentity
		// wantErr is part of the error, empty for none.
		wantErr string
	}{
		{"APeerWithCachesKeepsTheirOwner", "neve", ids, runIdentity{uid: own, gid: 501}, ""},
		{"ANewPeerGetsAnIDNoPeerHolds", "septim", ids, runIdentity{uid: own - 1, gid: 500}, ""},
		{"ARangeWithNoIDLeftRefuses", "septim",
			SubordinateIDs{UIDs: []IDRange{{First: own, Count: 1}}, GIDs: []IDRange{{First: 500, Count: 1}}},
			runIdentity{}, "hold no id for another peer"},
		{"CachesOfAnIDOutsideTheRangeRefuse", "neve",
			SubordinateIDs{UIDs: []IDRange{{First: own + 1, Count: 9}}, GIDs: ids.GIDs}, runIdentity{}, "outside the operator's subordinate range"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.ids.identityOfPeer(filepath.Join(stores, tt.peer))

			if got != tt.want || (err == nil) != (tt.wantErr == "") {
				t.Fatalf("identityOfPeer(%s) = %+v, %v; want %+v", tt.peer, got, err, tt.want)
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("identityOfPeer(%s) error = %v; want it to name %q", tt.peer, err, tt.wantErr)
			}
		})
	}
}
