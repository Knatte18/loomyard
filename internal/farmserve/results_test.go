// results_test.go covers how a run's JUnit results file is split into the chunks sent back to the caller.

package farmserve

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResultsFileChunks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// runDirWith returns a run directory whose results file holds content, or has none when content is nil.
	runDirWith := func(t *testing.T, content []byte) string {
		t.Helper()
		runDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(runDir, lymdirs.FarmRunTmpName), 0o700); err != nil {
			t.Fatal(err)
		}
		if content != nil {
			if err := os.WriteFile(junitFilePath(runDir), content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return runDir
	}
	big := bytes.Repeat([]byte("x"), 2*farmwire.MaxChunkBytes+5)

	t.Run("AFileOfTwoChunksAndABitSplitsAtTheChunkSize", func(t *testing.T) {
		t.Parallel()

		got, err := resultsFileChunks(runDirWith(t, big), farmwire.MaxResultsFileBytes)

		if err != nil || len(got) != 3 {
			t.Fatalf("resultsFileChunks() = %d chunks, %v; want 3 and no error", len(got), err)
		}
		wantSizes := []int{farmwire.MaxChunkBytes, farmwire.MaxChunkBytes, 5}
		for i, chunk := range got {
			if chunk.Offset != int64(i*farmwire.MaxChunkBytes) || len(chunk.Data) != wantSizes[i] || chunk.Last != (i == 2) {
				t.Errorf("chunk %d = offset %d, %d bytes, last %v; want offset %d, %d bytes, last %v",
					i, chunk.Offset, len(chunk.Data), chunk.Last, i*farmwire.MaxChunkBytes, wantSizes[i], i == 2)
			}
		}
	})

	t.Run("AnEmptyFileGivesOneEmptyLastChunk", func(t *testing.T) {
		t.Parallel()

		got, err := resultsFileChunks(runDirWith(t, []byte{}), farmwire.MaxResultsFileBytes)

		if err != nil || len(got) != 1 || got[0].Offset != 0 || len(got[0].Data) != 0 || !got[0].Last {
			t.Errorf("resultsFileChunks() = %+v, %v; want one empty last chunk", got, err)
		}
	})

	t.Run("AMissingFileIsRefused", func(t *testing.T) {
		t.Parallel()
		if got, err := resultsFileChunks(runDirWith(t, nil), farmwire.MaxResultsFileBytes); err == nil {
			t.Errorf("resultsFileChunks() = %+v, nil; want an error", got)
		}
	})

	t.Run("ALinkToAFileOutsideTheRunDirectoryIsRefused", func(t *testing.T) {
		t.Parallel()
		outside := filepath.Join(t.TempDir(), "outside.xml")
		if err := os.WriteFile(outside, []byte("<testsuites/>"), 0o600); err != nil {
			t.Fatal(err)
		}
		runDir := runDirWith(t, nil)
		if err := os.Symlink(outside, junitFilePath(runDir)); err != nil {
			t.Fatal(err)
		}

		if got, err := resultsFileChunks(runDir, farmwire.MaxResultsFileBytes); err == nil {
			t.Errorf("resultsFileChunks() = %+v, nil; want an error", got)
		}
	})

	t.Run("AFileOverTheLimitIsRefused", func(t *testing.T) {
		t.Parallel()
		if got, err := resultsFileChunks(runDirWith(t, big), int64(len(big))-1); err == nil {
			t.Errorf("resultsFileChunks() = %+v, nil; want an error", got)
		}
	})
}
