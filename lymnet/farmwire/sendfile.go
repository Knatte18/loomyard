// sendfile.go cuts a file into the pieces that chunk frames carry.

package farmwire

import (
	"fmt"
	"io"
	"os"
)

// SendFile hands send the pieces of the file at path from its start, each of at most MaxChunkBytes.
// The last piece is marked; an empty file is one empty piece.
// A piece's data is valid only until send returns.
func SendFile(path string, send func(offset int64, data []byte, last bool) error) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("farmwire: read a file to send: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("farmwire: read a file to send: %w", err)
	}
	size := info.Size()
	piece := make([]byte, MaxChunkBytes)
	for offset := int64(0); ; {
		n, err := io.ReadFull(file, piece[:min(int64(len(piece)), size-offset)])
		if err != nil {
			return fmt.Errorf("farmwire: read a file to send: %w", err)
		}
		last := offset+int64(n) == size
		if err := send(offset, piece[:n], last); err != nil {
			return err
		}
		if last {
			return nil
		}
		offset += int64(n)
	}
}
