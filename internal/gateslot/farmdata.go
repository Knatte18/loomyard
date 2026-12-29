// farmdata.go checks the directories outside the worktree that a tier's farm runs need, as a gate config lists them.

package gateslot

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// homePrefix opens each entry of a tier's farm data directories, and stands for the user's home directory.
const homePrefix = "~/"

// checkFarmData checks that each entry is a clean slash path below the user's home, and that no two entries overlap.
// refuse builds the refusal of the tier's field it is handed.
func checkFarmData(entries []string, refuse func(field, want string) error) error {
	for i, entry := range entries {
		rel, below := strings.CutPrefix(entry, homePrefix)
		if !below || rel == "." || !fs.ValidPath(rel) {
			return refuse(TierFarmDataLeaf, fmt.Sprintf(
				"%q; want a directory below your home, written %s<path> with no \"..\", no trailing slash and never the home itself", entry, homePrefix))
		}
		overlaps := func(other string) bool {
			return other == entry || strings.HasPrefix(other, entry+"/") || strings.HasPrefix(entry, other+"/")
		}
		if at := slices.IndexFunc(entries[:i], overlaps); at >= 0 {
			return refuse(TierFarmDataLeaf, fmt.Sprintf("%q overlaps %q; want each directory once, and none inside another", entry, entries[at]))
		}
	}
	return nil
}

// FarmDataIn returns the farm data directories that content, a hub's gate.yaml, lists for the tier named tier.
// The entries are returned as they are spelled, unchecked.
func FarmDataIn(content []byte, tier string) ([]string, error) {
	var file struct {
		Tiers map[string]struct {
			FarmData []string `yaml:"farm_data"`
		} `yaml:"tiers"`
	}
	if err := yaml.Unmarshal(content, &file); err != nil {
		return nil, fmt.Errorf("read %s: %w", tierKeyName(tier), err)
	}
	return file.Tiers[tier].FarmData, nil
}

// FarmDataBelowHome returns entries, a loaded tier's farm data directories, as slash paths below the user's home.
func FarmDataBelowHome(entries []string) []string {
	below := make([]string, len(entries))
	for i, entry := range entries {
		below[i] = strings.TrimPrefix(entry, homePrefix)
	}
	return below
}
