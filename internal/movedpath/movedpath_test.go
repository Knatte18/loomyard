// movedpath_test.go tests which paths in a JSON document follow a moved folder.

package movedpath_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInJSON_RewritesOnlyPathsIntoTheMovedFolder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	move := movedpath.New([]string{"/data/it's/shop", "/home/shop"}, "/new place/shop")
	deeper := movedpath.New([]string{"/home/shop"}, "/mnt/disk (1)/home/shop")
	higher := movedpath.New([]string{"/data/home/shop"}, "/home/shop")
	quoted := movedpath.New([]string{"/old/o'shop"}, "/new/o'shop")
	tests := []struct {
		name     string
		move     movedpath.Move
		document string
		want     string
	}{
		{"TheFolderAndAPathBelowIt", move, `{"a": "/home/shop", "b":["/home/shop/task"]}`, `{"a": "/new place/shop", "b":["/new place/shop/task"]}`},
		{"AKey", move, `{"/home/shop/x": 1.50}`, `{"/new place/shop/x": 1.50}`},
		{"APathAfterALineBreak", move, `"see\n/home/shop/x"`, `"see\n/new place/shop/x"`},
		{"AQuotedShellWord", move, `"cat '/home/shop/x' > \"/home/shop/y\""`, `"cat '/new place/shop/x' > \"/new place/shop/y\""`},
		{"AShellWordWithAnEscapedQuote", move, `"cat '/data/it'\\''s/shop/x'"`, `"cat '/new place/shop/x'"`},
		{"AFolderWhoseOwnNameHoldsAQuote", quoted, `"cat '/old/o'\\''shop/x' > /old/o'shop/y"`, `"cat '/new/o'\\''shop/x' > /new/o'shop/y"`},
		{"ANeighbourThatBeginsAlike", move, `["/home/shop-2/x", "/home/shop2", "/home/shop.old", "/home/shop+old/x"]`, `["/home/shop-2/x", "/home/shop2", "/home/shop.old", "/home/shop+old/x"]`},
		{"AFolderOfTheSamePathElsewhere", move, `"/backup/home/shop"`, `"/backup/home/shop"`},
		{"APathAlreadyMovedBelowAFolderThatEndsTheSame", deeper, `"/mnt/disk (1)/home/shop/x"`, `"/mnt/disk (1)/home/shop/x"`},
		{"ANewPathThatEndsTheFormerOne", higher, `"/data/home/shop/x"`, `"/home/shop/x"`},
		{"ANeighbourBesideTheFolder", move, `"/home/shop-2:/home/shop"`, `"/home/shop-2:/new place/shop"`},
		{"AnUnchangedStringKeepsItsEscapes", move, `["\u003cb\u003e", "/home/shop"]`, `["\u003cb\u003e", "/new place/shop"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.move.InJSON([]byte(tt.document))
			if err != nil || string(got) != tt.want {
				t.Errorf("InJSON(%s) = %s, %v; want %s", tt.document, got, err, tt.want)
			}
		})
	}
}
