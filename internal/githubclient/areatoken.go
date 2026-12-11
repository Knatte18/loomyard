// areatoken.go reads the GitHub token of a closed area and holds the seam that names its file.

package githubclient

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// areaTokenFile is the path of the area's token file, and empty outside an area.
var areaTokenFile string

// InstallAreaToken makes the token file at path the only source of a GitHub token in this process.
// A process inside a closed area installs it before its first GitHub call.
func InstallAreaToken(path string) {
	areaTokenFile = path
}

// AreaTokenFile returns the path of the closed area's token file this process takes its GitHub token from.
// Outside an area it returns an empty path.
func AreaTokenFile() string {
	return areaTokenFile
}

// areaTokenError reports an area token file that yields no token.
// It matches ErrTokenUnresolvable, whose own text names sources an area does not have.
type areaTokenError struct {
	path  string
	cause error
}

func (e *areaTokenError) Error() string {
	return fmt.Sprintf("githubclient: the area's token file %s yields no GitHub token: %v; "+
		"way forward: the operator writes a fine-grained token limited to the hub's repositories there from a host shell", e.path, e.cause)
}

// Is reports whether target is ErrTokenUnresolvable.
func (e *areaTokenError) Is(target error) bool { return target == ErrTokenUnresolvable }

// Unwrap returns what kept the file from yielding a token.
func (e *areaTokenError) Unwrap() error { return e.cause }

// ReadAreaToken returns the token held by the area token file at path, without surrounding white space.
// A file that is missing, unreadable or empty is an error that matches ErrTokenUnresolvable and names the file.
func ReadAreaToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", &areaTokenError{path: path, cause: err}
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", &areaTokenError{path: path, cause: errors.New("the file is empty")}
	}
	return token, nil
}
