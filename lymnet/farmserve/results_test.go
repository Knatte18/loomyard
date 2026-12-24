// results_test.go covers how a run's JUnit results file and written files are split into chunks for the caller.

package farmserve

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestResultsFileChunks(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	// runDirWith returns a run directory whose results file holds content, or has none when content is nil.
	runDirWith := func(t *testing.T, content []byte) string {
		t.Helper()
		runDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(runDir, netdirs.FarmRunTmpName), 0o700); err != nil {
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
		inside := filepath.Join(runDir, netdirs.FarmRunTmpName, "inside.xml")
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

	content := bytes.Repeat([]byte("x"), 33<<10)
	written := []struct {
		name string
		// link has the named path be a symlink to the file.
		link  bool
		limit int64
		// wantSizes are the chunks' data lengths;
		// none means an error.
		wantSizes []int
	}{
		{name: "AWrittenFileSplitsIntoChunksNamingItsPathAndMode", limit: farmwire.MaxWrittenBytes, wantSizes: []int{32 << 10, 1 << 10}},
		{name: "AWrittenFileOverTheLimitIsRefused", limit: 33<<10 - 1},
		{name: "ALinkAsAWrittenFileIsRefused", link: true, limit: farmwire.MaxWrittenBytes},
	}
	for _, tt := range written {
		tree := t.TempDir()
		path := "golden.txt"
		if err := os.WriteFile(filepath.Join(tree, path), content, 0o600); err != nil {
			t.Fatal(err)
		}
		if tt.link {
			if err := os.Symlink(path, filepath.Join(tree, "link")); err != nil {
				t.Fatal(err)
			}
			path = "link"
		}

		got, err := writtenFileChunks(tree, path, tt.limit)

		if (err != nil) != (tt.wantSizes == nil) || len(got) != len(tt.wantSizes) {
			t.Errorf("%s: writtenFileChunks(%s, %d) = %d chunks, %v; want %d chunks", tt.name, path, tt.limit, len(got), err, len(tt.wantSizes))
			continue
		}
		for i, chunk := range got {
			if chunk.Path != path || chunk.Mode != 0o600 || chunk.Offset != int64(i)*(32<<10) || len(chunk.Data) != tt.wantSizes[i] || chunk.Last != (i == len(got)-1) {
				t.Errorf("%s: chunk %d = path %q, mode %o, offset %d, %d bytes, last %v; want %q, 600, %d, %d bytes",
					tt.name, i, chunk.Path, chunk.Mode, chunk.Offset, len(chunk.Data), chunk.Last, path, i*(32<<10), tt.wantSizes[i])
			}
		}
	}
}
