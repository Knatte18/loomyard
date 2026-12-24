// build.go identifies the running lym build and records which status strand a bootstrap launched from it,
// so that a live strand of the current build can be kept and one of an older build replaced.

package statuspane

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// BuildIdentity names one lym build by the symlink-resolved path, size and modification time of its executable.
// A rebuilt binary at the same path changes size or mtime, so it is a different build.
type BuildIdentity struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time_unix_nano"`
}

// Sidecar records which strand a bootstrap last added or replaced as a status strand
// and the build identity of the lym that launched it.
type Sidecar struct {
	GUID  string        `json:"guid"`
	Build BuildIdentity `json:"build"`
}

// IdentityOf computes the build identity of the executable at path.
func IdentityOf(path string) (BuildIdentity, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return BuildIdentity{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return BuildIdentity{}, err
	}
	return BuildIdentity{Path: resolved, Size: info.Size(), ModTime: info.ModTime().UnixNano()}, nil
}

// CurrentBuild returns the build identity of the running executable.
func CurrentBuild() (BuildIdentity, error) {
	exe, err := os.Executable()
	if err != nil {
		return BuildIdentity{}, err
	}
	return IdentityOf(exe)
}

// ReadSidecar reads the sidecar at path.
// A missing or unreadable file yields nil, which a caller must treat as not proven current.
func ReadSidecar(path string) *Sidecar {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var sidecar Sidecar
	if err := json.Unmarshal(data, &sidecar); err != nil {
		return nil
	}
	return &sidecar
}

// WriteSidecar records guid beside build at path, creating the parent directory if needed.
func WriteSidecar(path, guid string, build BuildIdentity) error {
	if guid == "" {
		return errors.New("statuspane: a sidecar needs a strand guid")
	}
	data, err := json.Marshal(Sidecar{GUID: guid, Build: build})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// StrandCurrent reports whether a status strand may be kept: it is live, and the sidecar names its guid and records build.
// A missing or unreadable sidecar means the strand may run a different lym build, so it is not current.
func StrandCurrent(live bool, guid string, sidecar *Sidecar, build BuildIdentity) bool {
	return live && sidecar != nil && sidecar.GUID == guid && sidecar.Build == build
}
