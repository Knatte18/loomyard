// tsconfig.go reads the tier's tsconfig.json chain into the paths a bare specifier resolves through.
// It also reads the settings of the other tsconfig files and the root package.json that make a derivation run whole.

package typescriptimpact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// The file names the reader reads settings from.
const (
	// tsconfigName is the base name of the tier's TypeScript configuration.
	tsconfigName = "tsconfig.json"
	// tsconfigPrefix and jsonExtension bound the base name of any TypeScript configuration, such as tsconfig.build.json.
	tsconfigPrefix = "tsconfig"
	jsonExtension  = ".json"
	// packageJSONName is the base name of the worktree's root package manifest.
	packageJSONName = "package.json"
)

// configDirTemplate is the text TypeScript replaces in a path setting with the directory of the configuration it builds.
const configDirTemplate = "${configDir}"

// packageWholeKeys are the root package.json keys that make a derivation run whole.
var packageWholeKeys = []string{"imports", "workspaces"}

// utf8BOM is the byte order mark a JSON file may open with.
var utf8BOM = []byte("\xef\xbb\xbf")

// tsconfigFile is the part of a tsconfig file the reader reads.
type tsconfigFile struct {
	Extends         json.RawMessage `json:"extends"`
	CompilerOptions struct {
		Paths   *map[string][]string `json:"paths"`
		BaseURL *string              `json:"baseUrl"`
	} `json:"compilerOptions"`
}

// spellsConfigDir reports whether a paths target or the baseUrl holds configDirTemplate.
func (f tsconfigFile) spellsConfigDir() bool {
	var values []string
	if f.CompilerOptions.BaseURL != nil {
		values = append(values, *f.CompilerOptions.BaseURL)
	}
	if f.CompilerOptions.Paths != nil {
		for _, targets := range *f.CompilerOptions.Paths {
			values = append(values, targets...)
		}
	}
	return slices.ContainsFunc(values, func(value string) bool { return strings.Contains(value, configDirTemplate) })
}

// compilerPaths are the paths and baseUrl a tsconfig chain settles on.
type compilerPaths struct {
	paths map[string][]string
	// pathsDir is the absolute directory of the file that sets paths, empty when none does.
	pathsDir string
	// baseURL is the absolute directory baseUrl names, empty when no file sets it.
	baseURL string
}

// overriddenBy returns c with each setting other sets taken from other.
func (c compilerPaths) overriddenBy(other compilerPaths) compilerPaths {
	if other.pathsDir != "" {
		c.paths, c.pathsDir = other.paths, other.pathsDir
	}
	if other.baseURL != "" {
		c.baseURL = other.baseURL
	}
	return c
}

// mapping returns the settings as a mapping over the tree at the absolute treeRoot; nil when they set neither.
// A paths target resolves against baseUrl when it is set, and else against the directory of the file that sets paths.
func (c compilerPaths) mapping(treeRoot string) *pathMapping {
	if c.pathsDir == "" && c.baseURL == "" {
		return nil
	}
	m := &pathMapping{}
	targetsDir := c.pathsDir
	if c.baseURL != "" {
		m.baseURL, m.hasBaseURL = treeRelative(treeRoot, c.baseURL), true
		targetsDir = c.baseURL
	}
	patterns := make([]string, 0, len(c.paths))
	for pattern := range c.paths {
		patterns = append(patterns, pattern)
	}
	slices.Sort(patterns)
	for _, pattern := range patterns {
		var compiled pathPattern
		compiled.prefix, compiled.suffix, compiled.wildcard = strings.Cut(pattern, "*")
		for _, target := range c.paths[pattern] {
			compiled.targets = append(compiled.targets, treeRelative(treeRoot, filepath.Join(targetsDir, filepath.FromSlash(target))))
		}
		m.patterns = append(m.patterns, compiled)
	}
	return m
}

// treeRelative returns the absolute path as a slash path from treeRoot, which opens with `../` for a path outside it.
func treeRelative(treeRoot, absolute string) string {
	rel, err := filepath.Rel(treeRoot, absolute)
	if err != nil {
		return ".."
	}
	return filepath.ToSlash(rel)
}

// configReader reads the tsconfig files of one worktree.
type configReader struct {
	worktree string
	// visited holds, by absolute path, every tsconfig file the tier's chain read.
	visited map[string]bool
	// extending holds, by absolute path, the files on the extends path being read.
	extending map[string]bool
}

// rel returns the absolute file as a slash path from the worktree, for a fallback's reason.
func (c *configReader) rel(file string) string {
	rel, err := filepath.Rel(c.worktree, file)
	if err != nil {
		return file
	}
	return filepath.ToSlash(rel)
}

// readChain reads the tsconfig file at the absolute path file, with every file its extends chain names.
// An entry of a list extends overrides the entries before it, and file overrides them all.
// A file that extends itself, directly or through others, reads as empty there, so a cycle ends.
// It returns the reason a derivation runs whole when the chain extends a package or holds a file it cannot read.
// It does so too when a file of the chain spells `${configDir}` in a paths target or the baseUrl.
func (c *configReader) readChain(file string) (compilerPaths, string) {
	if c.extending[file] {
		return compilerPaths{}, ""
	}
	c.extending[file] = true
	defer delete(c.extending, file)
	c.visited[file] = true
	var config tsconfigFile
	if err := readJSONC(file, &config); err != nil {
		return compilerPaths{}, fmt.Sprintf("cannot read %s: %v", c.rel(file), err)
	}
	extends, err := extendsEntries(config.Extends)
	if err != nil {
		return compilerPaths{}, fmt.Sprintf("cannot read the extends of %s: %v", c.rel(file), err)
	}
	var settled compilerPaths
	for _, entry := range extends {
		if !isRelative(entry) && !filepath.IsAbs(entry) {
			return compilerPaths{}, fmt.Sprintf("%s extends the package %s", c.rel(file), entry)
		}
		base := entry
		if !filepath.IsAbs(base) {
			base = filepath.Join(filepath.Dir(file), filepath.FromSlash(entry))
		}
		if _, err := os.Stat(base); err != nil && !strings.HasSuffix(base, jsonExtension) {
			base += jsonExtension
		}
		inherited, reason := c.readChain(base)
		if reason != "" {
			return compilerPaths{}, reason
		}
		settled = settled.overriddenBy(inherited)
	}
	if config.spellsConfigDir() {
		return compilerPaths{}, fmt.Sprintf("%s spells %s", c.rel(file), configDirTemplate)
	}
	var own compilerPaths
	if config.CompilerOptions.Paths != nil {
		own.paths, own.pathsDir = *config.CompilerOptions.Paths, filepath.Dir(file)
	}
	if config.CompilerOptions.BaseURL != nil {
		own.baseURL = filepath.Join(filepath.Dir(file), filepath.FromSlash(*config.CompilerOptions.BaseURL))
	}
	return settled.overriddenBy(own), ""
}

// extendsEntries returns the entries of a tsconfig extends, which is absent, one path or a list of paths.
func extendsEntries(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		if one == "" {
			return nil, nil
		}
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return nil, err
	}
	return many, nil
}

// otherPathsReason returns the reason a derivation runs whole when a tsconfig file below treeRoot sets paths or baseUrl.
// It skips the files the tier's chain read and the directories a scan of row's tree skips.
// A file it cannot read, or a failed walk, is a reason too.
func (c *configReader) otherPathsReason(treeRoot string, row langtable.Row) string {
	reason := ""
	err := filepath.WalkDir(treeRoot, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := entry.Name()
		if entry.IsDir() {
			if p != treeRoot && importimpact.SkipsDir(row, name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasPrefix(name, tsconfigPrefix) || !strings.HasSuffix(name, jsonExtension) || c.visited[p] {
			return nil
		}
		var config tsconfigFile
		if err := readJSONC(p, &config); err != nil {
			reason = fmt.Sprintf("cannot read %s: %v", c.rel(p), err)
			return filepath.SkipAll
		}
		if config.CompilerOptions.Paths != nil || config.CompilerOptions.BaseURL != nil {
			reason = fmt.Sprintf("%s sets paths or baseUrl", c.rel(p))
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return fmt.Sprintf("scan failed: %v", err)
	}
	return reason
}

// packageReason returns the reason a derivation runs whole when worktree's root package.json sets imports or workspaces.
// An absent package.json gives none, and one it cannot read gives that as the reason.
func packageReason(worktree string) string {
	data, err := os.ReadFile(filepath.Join(worktree, packageJSONName))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	var fields map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(data, utf8BOM), &fields)
	}
	if err != nil {
		return fmt.Sprintf("cannot read %s: %v", packageJSONName, err)
	}
	for _, key := range packageWholeKeys {
		if _, set := fields[key]; set {
			return fmt.Sprintf("%s sets %s", packageJSONName, key)
		}
	}
	return ""
}

// readJSONC decodes the file at file into into, reading it as JSON with comments and trailing commas, as tsconfig allows.
func readJSONC(file string, into any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(dropTrailingCommas(dropComments(bytes.TrimPrefix(data, utf8BOM))), into)
}

// dropComments returns data with its `//` and `/* */` comments outside strings removed.
func dropComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		switch {
		case data[i] == '"':
			end := stringEnd(data, i)
			out = append(out, data[i:end]...)
			i = end
		case bytes.HasPrefix(data[i:], []byte("//")):
			end := bytes.IndexByte(data[i:], '\n')
			if end < 0 {
				return out
			}
			i += end
		case bytes.HasPrefix(data[i:], []byte("/*")):
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			out = append(out, ' ')
			i += 2 + end + 2
		default:
			out = append(out, data[i])
			i++
		}
	}
	return out
}

// dropTrailingCommas returns data with each comma outside strings that only whitespace parts from a bracket removed.
func dropTrailingCommas(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		switch data[i] {
		case '"':
			end := stringEnd(data, i)
			out = append(out, data[i:end]...)
			i = end
		case ',':
			next := bytes.TrimLeft(data[i+1:], " \t\r\n")
			if len(next) == 0 || next[0] != '}' && next[0] != ']' {
				out = append(out, ',')
			}
			i++
		default:
			out = append(out, data[i])
			i++
		}
	}
	return out
}

// stringEnd returns the index just past the JSON string that opens at data[start], or len(data) for one left open.
func stringEnd(data []byte, start int) int {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(data)
}
