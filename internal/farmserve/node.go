// node.go holds the farm's code for the node-dist toolchain kind: an official Node.js Linux distribution.

package farmserve

// nodeDistToolchain is an official Node.js Linux distribution, kept with node and npm alone.
// Its farm block's program_path finds its node, and its version_pattern names the versions a farm keeps.
// It keeps no cache and no home directory of its own.
type nodeDistToolchain struct{}

// cacheDirNames implements serverToolchain: none.
func (nodeDistToolchain) cacheDirNames() []string {
	return nil
}

// homeDirs implements serverToolchain: none.
func (nodeDistToolchain) homeDirs() []string {
	return nil
}

// settings implements serverToolchain: none.
func (nodeDistToolchain) settings(string, string, string) []string {
	return nil
}

// crashReportPattern implements serverToolchain: none.
func (nodeDistToolchain) crashReportPattern() string {
	return ""
}

// cacheItems implements serverToolchain: none.
func (nodeDistToolchain) cacheItems(string) ([]cacheItem, error) {
	return nil, nil
}
