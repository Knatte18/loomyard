// renametooling_test.go covers when the unchecked rename tool warning is due.

package websterengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

func TestRenameCheckNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	symbolPair := planparser.MovePair{Old: "sub#Foo", New: "plan:sub#Bar"}
	filePair := planparser.MovePair{Old: "internal/a/old.go#", New: "internal/a/new.go#"}
	tools := []string{"rename Python symbols with rope"}

	tests := []struct {
		name   string
		pair   planparser.MovePair
		rename websterengine.RenameTooling
		want   string
	}{
		{
			name:   "ToolAndNoCheck",
			pair:   symbolPair,
			rename: websterengine.RenameTooling{Tools: tools},
			want:   `the rename tool was not checked for symbol pair sub#Foo -> plan:sub#Bar on card 1-json-flag: language.rename_checks is empty; set it with "lym config language" from the prime`,
		},
		{name: "ChecksSet", pair: symbolPair, rename: websterengine.RenameTooling{Tools: tools, Checks: []string{"import rope"}}},
		{name: "FilePairOnly", pair: filePair, rename: websterengine.RenameTooling{Tools: tools}},
		{name: "NoTool", pair: symbolPair},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cards := []planparser.Card{{Number: 1, Slug: "json-flag", Pairs: []planparser.MovePair{tt.pair}}}
			if got := websterengine.RenameCheckNotice(&planparser.Plan{}, cards, tt.rename); got != tt.want {
				t.Errorf("RenameCheckNotice() = %q; want %q", got, tt.want)
			}
		})
	}
}
