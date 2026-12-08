// grantsfile.go owns a hub's grant list file: lym's grant list template, the file's one reader and its one writer.
// The file sits beside the area file in the user's lym config directory, outside every hub, so no area writes it.

package areaengine

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

//go:embed grants.yaml
var grantsTemplate string

// grantsFileSuffix closes the name of a grant list file, after the area file's prefix and the hub key.
const grantsFileSuffix = ".grants.yaml"

// GrantsNotice is what a write of a grant list tells the operator.
const GrantsNotice = "the grant list takes effect at the area's next start; " +
	"way forward: for an area that runs, run `lym area stop`, then `lym area start`, from a host shell"

// grantsFileWayForward is the way past a grant list file that does not load.
var grantsFileWayForward = "way forward: correct the file from a host shell, or set the grant with " +
	"`lym config " + ConfigModule + " --set " + GrantsKey + ".<name>.<key>=<value>` there"

// grantList is the shape of a grant list file and of its template: one key holding a map of grant names to grants.
type grantList struct {
	Grants map[string]Grant `yaml:"grants"`
}

// GrantsTemplate returns lym's grant list template, which holds the default grants of every hub's area.
func GrantsTemplate() string {
	return grantsTemplate
}

// GrantsFilePath answers the path of the grant list file of the hub keyed hubKey.
// The file sits in lymConfigDir, the user's lym config directory, beside the hub's area file.
func GrantsFilePath(lymConfigDir, hubKey string) string {
	return filepath.Join(lymConfigDir, areaFilePrefix+hubKey+grantsFileSuffix)
}

// LoadGrants answers the grant list of the hub whose grant list file is at path:
// lym's default grants, with the file's grants added by name.
// An absent file adds nothing.
// It refuses a file it cannot read, and a file ParseGrants refuses.
func LoadGrants(path string) (map[string]Grant, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("area: read the grant list %s: %w; %s", path, err, grantsFileWayForward)
	}
	return ParseGrants(data, path)
}

// ParseGrants answers the grant list that data, the content of the grant list file at path, makes of lym's defaults.
// A grant of data replaces the default of its name whole, or adds one under a new name.
// It refuses data that is not valid YAML, holds more than one document or holds a key the file's shape lacks.
// It refuses a grant the grant check refuses, naming the grant and the file.
func ParseGrants(data []byte, path string) (map[string]Grant, error) {
	grants, err := decodeGrantList([]byte(grantsTemplate))
	if err != nil {
		panic(fmt.Sprintf("area: lym's grant list template does not decode: %v", err))
	}
	own, err := decodeGrantList(data)
	if err != nil {
		return nil, fmt.Errorf("area: the grant list %s is not valid: %w; %s", path, err, grantsFileWayForward)
	}
	maps.Copy(grants, own)
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		if err := checkGrant(grants[name]); err != nil {
			return nil, fmt.Errorf("area: the grant %s in %s %w; %s", name, path, err, grantsFileWayForward)
		}
	}
	return grants, nil
}

// decodeGrantList decodes data as a grant list, refusing a key the file's shape lacks and a second YAML document.
// Data with no document holds no grant.
func decodeGrantList(data []byte) (map[string]Grant, error) {
	var list grantList
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&list); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]Grant{}, nil
		}
		return nil, err
	}
	switch err := decoder.Decode(new(yaml.Node)); {
	case errors.Is(err, io.EOF):
	case err != nil:
		return nil, err
	default:
		return nil, errors.New("holds more than one YAML document")
	}
	if list.Grants == nil {
		return map[string]Grant{}, nil
	}
	return list.Grants, nil
}

// WriteGrantsFile writes data whole to the grant list file at path, atomically with mode 0600.
func WriteGrantsFile(path string, data []byte) error {
	if err := writeAtomically(path, data); err != nil {
		return fmt.Errorf("area: write the grant list %s: %w", path, err)
	}
	return nil
}
