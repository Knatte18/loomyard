// pathbound.go declares the facts by which a folder that a language's tools built for one place is known.

package langtable

import (
	"fmt"
	"regexp"
)

// PathBoundBuild describes a folder that a language's tools build with its absolute path inside,
// so that what it holds may fail once the folder stands in another place.
type PathBoundBuild struct {
	// Marker is the base name of the file that stands directly in every such folder, and in no other.
	Marker string `yaml:"marker"`
	// Files are the glob patterns, relative to the folder, of the files that hold the path where it matters.
	Files []string `yaml:"files"`
	// BeforePath is a regular expression that matches what stands right before a path that matters;
	// empty when every path in the files does.
	BeforePath string `yaml:"before_path"`
	// Remake makes a deleted folder anew.
	Remake Remake `yaml:"remake"`
}

// check refuses a BeforePath that is no regular expression, and takes a nil build.
func (b *PathBoundBuild) check() error {
	if b == nil {
		return nil
	}
	if _, err := regexp.Compile(b.BeforePath); err != nil {
		return fmt.Errorf("its path_bound_build before_path %q does not compile (%w); want a regular expression", b.BeforePath, err)
	}
	return nil
}

// Remake is a command that makes a deleted build folder anew, run in the directory that held the folder.
type Remake struct {
	// Beside is the base name of the file that must stand in that directory for the command to work.
	Beside string `yaml:"beside"`
	// Command is the command line.
	Command string `yaml:"command"`
	// Folder is the base name of the folder the command makes.
	Folder string `yaml:"folder"`
}
