// inputfile.go reads what a flag that names a file stands for, the command's input included.

package clihelp

import (
	"io"
	"os"
)

// inputPath is the value of such a flag that stands for the command's input.
const inputPath = "-"

// ReadFileOrInput returns the content of the file at path, or all of input when path is "-".
func ReadFileOrInput(path string, input io.Reader) ([]byte, error) {
	if path == inputPath {
		return io.ReadAll(input)
	}
	return os.ReadFile(path)
}
