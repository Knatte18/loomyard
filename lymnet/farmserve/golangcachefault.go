// golangcachefault.go knows a damaged file of the Go build cache by the message of the build step that read it.
// It also drops the entries of the build cache that lead to one.

package farmserve

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// goCacheEntrySuffix ends the name of a build cache file that says which object an action's output is.
	goCacheEntrySuffix = "-a"
	// emptyGoCacheObject is the build cache's name for an empty file: the SHA-256 of no bytes.
	emptyGoCacheObject = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	// goBuildOutputAction marks an event of `go test -json` that carries a line of a build step, not one of a test.
	goBuildOutputAction = "build-output"
	// goCacheTimeSlack is how far a file's time may lie behind the clock that a run's start is read from.
	goCacheTimeSlack = time.Second
)

// goCacheFaultPattern matches a parse error at a position inside a file that only the go command writes:
// a file cgo generates in a build's work directory, or an object of the build cache, whose name is the first group.
// The second group is the position and the third the error.
var goCacheFaultPattern = regexp.MustCompile(
	`^(?:vet: )?(?:(?:\$WORK|\S*/go-build\d+)/b\d+/(?:_cgo_\w+\.go|[^/\s:]+\.cgo1\.go)|\S*/` + regexp.QuoteMeta(netdirs.FarmGoCacheDirName) +
		`/[0-9a-f]{2}/([0-9a-f]{64})-d):(\d+(?::\d+)?): ((?:expected |syntax error|illegal ).*)$`)

// cacheFaultIn implements cacheMender.
// It reads a build step's plain line and the line inside a build event of `go test -json`.
// It takes no test event, whose line is one a test printed.
func (goEnvToolchain) cacheFaultIn(line []byte) (cacheFault, bool) {
	text := string(bytes.TrimRight(line, "\r"))
	if bytes.HasPrefix(line, []byte("{")) {
		if !bytes.Contains(line, []byte(goBuildOutputAction)) {
			return cacheFault{}, false
		}
		var event struct{ Action, Output string }
		if err := json.Unmarshal(line, &event); err != nil || event.Action != goBuildOutputAction {
			return cacheFault{}, false
		}
		text = strings.TrimRight(event.Output, "\r\n")
	}
	match := goCacheFaultPattern.FindStringSubmatch(text)
	if match == nil {
		return cacheFault{}, false
	}
	object := match[1]
	if object == "" && match[2] == "1:1" && strings.HasSuffix(match[3], "found 'EOF'") {
		object = emptyGoCacheObject
	}
	return cacheFault{line: text, object: object}, true
}

// dropDamaged implements cacheMender.
// It drops the entries of the fault's object and of the empty object, and every entry when the fault names none.
func (goEnvToolchain) dropDamaged(root string, fault cacheFault) error {
	return dropGoCacheEntries(root, func(path string, _ fs.DirEntry) (bool, error) {
		if fault.object == "" {
			return true, nil
		}
		entry, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		// An entry reads `v1 <action> <object> <size> <time>`.
		fields := bytes.Fields(entry)
		return len(fields) < 3 || string(fields[2]) == fault.object || string(fields[2]) == emptyGoCacheObject, nil
	})
}

// dropWrittenSince implements cacheMender.
func (goEnvToolchain) dropWrittenSince(root string, since time.Time) error {
	return dropGoCacheEntries(root, func(_ string, file fs.DirEntry) (bool, error) {
		info, err := file.Info()
		if err != nil {
			return false, err
		}
		return !info.ModTime().Before(since.Add(-goCacheTimeSlack)), nil
	})
}

// dropGoCacheEntries removes each entry that drop picks from the build cache in the peer's caches at root.
// It leaves the objects, which no build reads without an entry, to a trim.
func dropGoCacheEntries(root string, drop func(path string, file fs.DirEntry) (bool, error)) error {
	return filepath.WalkDir(filepath.Join(root, netdirs.FarmGoCacheDirName), func(path string, file fs.DirEntry, err error) error {
		if err == nil && (!file.Type().IsRegular() || !strings.HasSuffix(file.Name(), goCacheEntrySuffix)) {
			return nil
		}
		picked := false
		if err == nil {
			picked, err = drop(path, file)
		}
		if err == nil && picked {
			err = os.Remove(path)
		}
		// Another run's build or a trim may remove a file meanwhile.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}
