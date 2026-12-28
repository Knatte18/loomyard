// codefence_test.go pins what opens and closes a fenced code block, over the inputs hand-written readers disagreed on.

package codefence_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBlocksFollowMarkdownsFenceRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		text string
		want []codefence.Block
		// wantLines holds one character per line, x for a line that belongs to a block.
		wantLines    string
		wantUnclosed int
	}{
		{"InfoString", "a\n```go\nx\n```\nb", []codefence.Block{{Open: 1, Close: 3, Fence: "```"}}, ".xxx.", -1},
		{"ThreeSpacesOpenAndClose", "   ```\nx\n   ```\nb", []codefence.Block{{Open: 0, Close: 2, Fence: "```"}}, "xxx.", -1},
		{"FourSpacesOpenNone", "    ```\nx\n    ```", nil, "...", -1},
		{"FourSpacesCloseNone", "```\nx\n    ```\ny\n```", []codefence.Block{{Open: 0, Close: 4, Fence: "```"}}, "xxxxx", -1},
		{"ATabOpensNone", "\t```\nx", nil, "..", -1},
		{"TildesHoldBackticks", "~~~\n```\n~~~\nb", []codefence.Block{{Open: 0, Close: 2, Fence: "~~~"}}, "xxx.", -1},
		{"ACodeSpanOfThreeBackticksOpensNone", "```x``` is code\nb", nil, "..", -1},
		{"ATildeInfoStringMayHoldABacktick", "~~~ a`b\nx\n~~~", []codefence.Block{{Open: 0, Close: 2, Fence: "~~~"}}, "xxx", -1},
		{"AShorterRunClosesNone", "````\n```\n`````\nb", []codefence.Block{{Open: 0, Close: 2, Fence: "````"}}, "xxx.", -1},
		{"TextAfterTheRunClosesNone", "```\n``` b\n``` \t\nb", []codefence.Block{{Open: 0, Close: 2, Fence: "```"}}, "xxx.", -1},
		{"TwoBlocksWithNoLineBetween", "```\n```\n~~~\n~~~", []codefence.Block{{Open: 0, Close: 1, Fence: "```"}, {Open: 2, Close: 3, Fence: "~~~"}}, "xxxx", -1},
		{"AnUnclosedFenceRunsToTheEnd", "a\n```\nx", []codefence.Block{{Open: 1, Close: 3, Fence: "```"}}, ".xx", 1},
		{"CarriageReturns", "```\r\nx\r\n```\r\nb\r", []codefence.Block{{Open: 0, Close: 2, Fence: "```"}}, "xxx.", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// A reader may cut a text into lines with or without their line endings.
			for _, lines := range [][]string{strings.Split(tt.text, "\n"), strings.SplitAfter(tt.text, "\n")} {
				if got := codefence.Blocks(lines); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("Blocks(%q) = %+v; want %+v", lines, got, tt.want)
				}
				marks := ""
				for _, fenced := range codefence.Lines(lines) {
					if fenced {
						marks += "x"
					} else {
						marks += "."
					}
				}
				if marks != tt.wantLines {
					t.Errorf("Lines(%q) = %q; want %q", lines, marks, tt.wantLines)
				}
				if got := codefence.Unclosed(lines); got != tt.wantUnclosed {
					t.Errorf("Unclosed(%q) = %d; want %d", lines, got, tt.wantUnclosed)
				}
			}
		})
	}
}
