// farmresults_test.go covers how a farm attempt joins the chunks of the farm's results file.

package gatecli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmResultsFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		chunks       []farmwire.ResultsChunk
		wantComplete bool
		// wantContent is the file's content, checked only for a complete file.
		wantContent string
	}{
		{"ChunksInOrderJoinIntoTheFile", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}, {Offset: 2, Data: []byte("cd"), Last: true}}, true, "abcd"},
		{"AnEmptyLastChunkEndsAnEmptyFile", []farmwire.ResultsChunk{{Offset: 0, Last: true}}, true, ""},
		{"AGapLeavesTheFileIncomplete", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}, {Offset: 5, Data: []byte("cd"), Last: true}}, false, ""},
		{"ChunksAfterAGapAreDropped", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}, {Offset: 5, Data: []byte("x")}, {Offset: 2, Data: []byte("cd"), Last: true}}, false, ""},
		{"AChunkPastTheCapLeavesTheFileIncomplete", []farmwire.ResultsChunk{{Offset: 0, Data: make([]byte, farmwire.MaxResultsFileBytes+1), Last: true}}, false, ""},
		{"ChunksWithNoLastOneLeaveTheFileIncomplete", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "gate.xml")
			file := &farmResultsFile{path: path}

			for _, chunk := range tt.chunks {
				if err := file.ReceiveResults(chunk); err != nil {
					t.Fatalf("ReceiveResults(offset %d, %d bytes) error = %v; want nil", chunk.Offset, len(chunk.Data), err)
				}
			}

			if got := file.complete(); got != tt.wantComplete {
				t.Fatalf("complete() = %t; want %t", got, tt.wantComplete)
			}
			if !tt.wantComplete {
				return
			}
			content, err := os.ReadFile(path)
			if err != nil || string(content) != tt.wantContent {
				t.Errorf("results file = %q, error %v; want %q", content, err, tt.wantContent)
			}
		})
	}
}
