// firstfree.go finds the first path nothing holds among numbered candidates, such as the names of an archive.

package fsx

import (
	"fmt"
	"os"
)

// FirstFreePath returns the first path nothing holds, of candidate(""), candidate("-1"), candidate("-2") and on.
// A dangling link holds its path.
func FirstFreePath(candidate func(suffix string) string) (string, error) {
	for n := 0; ; n++ {
		suffix := ""
		if n > 0 {
			suffix = fmt.Sprintf("-%d", n)
		}
		path := candidate(suffix)
		if _, err := os.Lstat(path); err != nil {
			if os.IsNotExist(err) {
				return path, nil
			}
			return "", err
		}
	}
}
