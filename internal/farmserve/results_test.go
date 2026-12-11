// results_test.go covers how a run's JUnit results file is split into the chunks sent back to the caller.

package farmserve

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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

	t.Run("ALinkIsRefusedEvenToAFileInsideTheRunDirectory", func(t *testing.T) {
		t.Parallel()
		runDir := runDirWith(t, nil)
		inside := filepath.Join(runDir, lymdirs.FarmRunTmpName, "inside.xml")
		if err := os.WriteFile(inside, []byte("<testsuites/>"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(inside, junitFilePath(runDir)); err != nil {
			t.Fatal(err)
		}

		if got, err := resultsFileChunks(runDir, farmwire.MaxResultsFileBytes); err == nil {
			t.Errorf("resultsFileChunks() = %+v, nil; want an error", got)
		}
	})

	t.Run("AFIFOIsRefusedWithoutWaitingForAWriter", func(t *testing.T) {
		t.Parallel()
		runDir := runDirWith(t, nil)
		path := junitFilePath(runDir)
		err := makeFIFO(path)
		if errors.Is(err, errors.ErrUnsupported) {
			t.Skip("this platform makes no FIFO")
		}
		if err != nil {
			t.Fatal(err)
		}
		returned := make(chan error, 1)
		go func() {
			_, err := resultsFileChunks(runDir, farmwire.MaxResultsFileBytes)
			returned <- err
		}()

		select {
		case err := <-returned:
			if err == nil {
				t.Error("resultsFileChunks() of a FIFO error = nil; want an error")
			}
		case <-time.After(5 * time.Second):
			t.Error("resultsFileChunks() of a FIFO still waits for a writer; want it refused at once")
			// A writer frees the blocked open, so the call ends before the test does.
			writer, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err == nil {
				writer.Close()
			}
			<-returned
		}
	})

	t.Run("AFileOverTheLimitIsRefused", func(t *testing.T) {
		t.Parallel()
		if got, err := resultsFileChunks(runDirWith(t, big), int64(len(big))-1); err == nil {
			t.Errorf("resultsFileChunks() = %+v, nil; want an error", got)
		}
	})
}
