// file.go owns the area file: its type, its one reader and its one writer.
// It also names the area's directories and tells whether a hub is an area hub.

package areaengine

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The keys of an area file, as the YAML tags of File carry them.
const (
	keyRead      = "read"
	keyWrite     = "write"
	keyExec      = "exec"
	keyConnect   = "connect"
	keyTmux      = "tmux"
	keyShortname = "shortname"
)

// WindowPlacementKey is the area file's key for how the windows the area's supervisor opens are placed.
const WindowPlacementKey = "window_placement"

// defaultWindowPlacement places an area's window when the area file names no mode.
// An area's window has no parent window, so it goes to its remembered home or else to the current desktop.
const defaultWindowPlacement = beamsetting.WindowPlacementSame

// Names of the files and directories the area keeps outside the hub.
const (
	supervisorSocketName = "supervisor.sock"
	tokenDirPrefix       = "area-token-"
	tokenFileName        = "token"
	areaFileMode         = 0o600
)

// File is the content of a hub's area file.
// It holds the paths the area's ruleset grants beyond the ones lym derives, and the hub's deploy settings.
// It has no key that turns the area off or widens it from inside.
type File struct {
	// Read lists the absolute paths the area may read.
	Read []string `yaml:"read"`
	// Write lists the absolute paths the area may write.
	Write []string `yaml:"write"`
	// Exec lists the absolute paths the area may read and execute.
	Exec []string `yaml:"exec"`
	// Connect lists the sockets, files or directories, the area may connect to.
	Connect []string `yaml:"connect"`
	// Tmux is the absolute path of the tmux binary, or empty to take tmux from PATH.
	Tmux string `yaml:"tmux,omitempty"`
	// Shortname is the hub's short name in the area registry.
	Shortname string `yaml:"shortname"`
	// Repository names the hub's repository.
	Repository string `yaml:"repository,omitempty"`
	// Deploy is the deploy setting of the hub.
	Deploy string `yaml:"deploy,omitempty"`
	// DeployBranch is the branch a deploy takes.
	DeployBranch string `yaml:"deploy_branch,omitempty"`
	// WindowPlacement is how the windows the area's supervisor opens are placed: off, same or next, or empty for same.
	WindowPlacement string `yaml:"window_placement,omitempty"`
}

// PlacementMode returns the mode the area's windows are placed with:
// the file's window_placement, or same when it is empty.
func (file File) PlacementMode() string {
	return cmp.Or(file.WindowPlacement, defaultWindowPlacement)
}

// pathLists answers each path list of file under its key.
func (file File) pathLists() []struct {
	key   string
	paths []string
} {
	return []struct {
		key   string
		paths []string
	}{
		{keyRead, file.Read},
		{keyWrite, file.Write},
		{keyExec, file.Exec},
		{keyConnect, file.Connect},
	}
}

// LoadFile reads and validates the area file at path.
// It refuses a key File lacks, a path-list entry that is not an absolute clean path, and an empty shortname.
// It also refuses a window_placement other than off, same or next.
// The error names the file and the key; correct the file by hand, or remove it and run `lym area init`.
func LoadFile(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, fmt.Errorf("area: read the area file %s: %w", path, err)
	}
	var file File
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("area: the area file %s is not valid: %w; way forward: correct the file by hand, or remove it and run `lym area init`", path, err)
	}
	if err := file.validate(); err != nil {
		return File{}, fmt.Errorf("area: the area file %s is not valid: %w; way forward: correct the file by hand, or remove it and run `lym area init`", path, err)
	}
	return file, nil
}

// validate refuses a path that is not absolute and clean, an empty shortname and an unknown window placement.
func (file File) validate() error {
	if modes := beamsetting.WindowPlacementModes(); file.WindowPlacement != "" && !slices.Contains(modes, file.WindowPlacement) {
		return fmt.Errorf("key %q holds %q; must be one of %s", WindowPlacementKey, file.WindowPlacement, modes)
	}
	for _, list := range file.pathLists() {
		for _, entry := range list.paths {
			if err := checkPath(list.key, entry); err != nil {
				return err
			}
		}
	}
	if file.Tmux != "" {
		if err := checkPath(keyTmux, file.Tmux); err != nil {
			return err
		}
	}
	if file.Shortname == "" {
		return fmt.Errorf("key %q is empty", keyShortname)
	}
	return nil
}

// checkPath refuses an entry of key that is not an absolute clean path.
func checkPath(key, entry string) error {
	if !filepath.IsAbs(entry) || filepath.Clean(entry) != entry {
		return fmt.Errorf("key %q holds %q, which is no absolute clean path", key, entry)
	}
	return nil
}

// WriteFile writes file whole to path, atomically with mode 0600.
// It writes a temp file beside path and renames it over path.
func WriteFile(path string, file File) error {
	data, err := yaml.Marshal(file)
	if err != nil {
		return fmt.Errorf("area: encode the area file %s: %w", path, err)
	}
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("area: write the area file %s: %w", path, err)
	}
	tempPath := temp.Name()
	if err := writeAndClose(temp, data); err != nil {
		os.Remove(tempPath)
		return fmt.Errorf("area: write the area file %s: %w", path, err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		os.Remove(tempPath)
		return fmt.Errorf("area: write the area file %s: %w", path, err)
	}
	return nil
}

// writeAndClose sets the area file's mode, writes data to temp and closes it.
func writeAndClose(temp *os.File, data []byte) error {
	if err := temp.Chmod(areaFileMode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	return temp.Close()
}

// StateDir answers the area state directory of the hub keyed hubKey under userStateDir, the per-user lym state directory.
// It holds the supervisor record, its socket, the relay's files and the deploy clone, and nothing the area writes.
func StateDir(userStateDir, hubKey string) string {
	return filepath.Join(userStateDir, lymdirs.AreaDirName, hubKey)
}

// SupervisorSocket answers the path of the supervisor's socket inside the area state directory stateDir.
func SupervisorSocket(stateDir string) string {
	return filepath.Join(stateDir, supervisorSocketName)
}

// TokenFile answers the path of the area's GitHub token file of the hub keyed hubKey, under lymConfigDir.
// The token's directory holds that file alone.
func TokenFile(lymConfigDir, hubKey string) string {
	return filepath.Join(lymConfigDir, tokenDirPrefix+hubKey, tokenFileName)
}

// HubAreaDir answers the directory under the hub at hubPath that holds the area's own files.
// Those are its engine config directories and its Go caches.
func HubAreaDir(hubPath string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.AreaDirName)
}

// beamStartOutputPrefix opens the name of a beam start output file, which goes on with the worktree's name and the run.
const beamStartOutputPrefix = "beam-start-"

// BeamStartOutput answers the file under the hub at hubRoot that takes the output of one beam start the supervisor runs.
// The start runs in the worktree named worktreeName, directly under the hub root, and is the supervisor's run-th.
// Each run has a file of its own, so a later start never truncates the file an earlier start's caller has yet to read.
func BeamStartOutput(hubRoot, worktreeName string, run uint64) string {
	return filepath.Join(HubAreaDir(hubRoot), fmt.Sprintf("%s%s-%d.json", beamStartOutputPrefix, worktreeName, run))
}

// IsAreaHub reports whether the hub at hubPath, a canonical path, is an area hub:
// its area is on, with its area file in lymConfigDir and its area.enabled on, or a scope of its area holds a process.
// A hub whose file was removed, or whose switch was turned off, while a process of its area lives stays an area hub.
// A switch that cannot be read counts as on, since processes inside the area write it and could otherwise lift the guard.
func (p Proc) IsAreaHub(lymConfigDir, hubPath string) (bool, error) {
	on, err := AreaOn(lymConfigDir, hubPath)
	if err != nil || on {
		return true, nil
	}
	return p.ScopeHoldsProcess(HubKey(hubPath))
}
