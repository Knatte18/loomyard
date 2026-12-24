// gitkitspawn_test.go holds the one definition of a gitkit spawn.
// Every exported gitkit identifier except the hermetic-environment helper spawns git,
// so a reference to one marks a file as spawning.
// A file-name mention such as gitkit.go does not.
// Name no export here besides the helper's own,
// so that this file never trips the Test Tier Purity or Hermetic Git Test Environment scan.
// Add no build tag: every tier's guards must compile this file.

package main

import "regexp"

// gitkitReference matches a gitkit-qualified exported identifier and captures the identifier.
var gitkitReference = regexp.MustCompile(`gitkit\.([A-Z][A-Za-z0-9_]*)`)

// nonSpawningGitkitExport is the one gitkit export that spawns nothing.
const nonSpawningGitkitExport = "HermeticGitEnv"

// gitkitSpawnReference reports whether content references a gitkit export that spawns git.
// It returns the first such reference as written.
func gitkitSpawnReference(content string) (string, bool) {
	for _, m := range gitkitReference.FindAllStringSubmatch(content, -1) {
		if m[1] != nonSpawningGitkitExport {
			return m[0], true
		}
	}
	return "", false
}
