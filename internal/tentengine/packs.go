// packs.go tells which packs of a hub's policy the tent of a gate is started without.

package tentengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

const (
	// packsDirName is the folder beside the policy that holds its packs, each in a file of its own.
	packsDirName = "packs"
	// packFileSuffix ends the name of a pack's file.
	packFileSuffix = ".yaml"
	// defaultPack is the pack every tent has, which tenter leaves out of none.
	defaultPack = "default"
	// lymPack is the pack that lets an agent's session use lym, which no gate needs.
	lymPack = "lym"
)

// policyLines are the lines of a policy or a pack that say what a gate's tent leaves out.
type policyLines struct {
	Packs []string `yaml:"packs"`
	// Outside are the commands a program in a tent can have run outside it.
	Outside map[string]any `yaml:"outside"`
}

// PacksNoGateGets returns the packs of the hub's policy that a gate's tent is started without.
// They are the pack of lym and those of agentPacks, which serve an agent alone,
// and each pack that lets a tent have a command run outside it.
// A policy or a default pack that lists such a command is refused, since no start can leave out either.
func PacksNoGateGets(geometry Geometry, agentPacks []string) ([]string, error) {
	policy, err := policyDir(geometry)
	if err != nil {
		return nil, err
	}
	policyFile := filepath.Join(policy, policyFileName)
	lines, err := readPolicyLines(policyFile)
	if err != nil {
		return nil, err
	}
	if len(lines.Outside) > 0 {
		return nil, fmt.Errorf("a gate's tent cannot start: %s lists commands under outside, which would run what a test asks for outside its tent; "+
			"way forward: the operator moves them to a pack of their own in %s and names that pack under packs, since a gate's tent leaves such a pack out",
			policyFile, filepath.Join(policy, packsDirName))
	}
	if err := refuseDefaultPackWithDoor(filepath.Join(policy, packsDirName)); err != nil {
		return nil, err
	}
	var without []string
	for _, pack := range lines.Packs {
		if pack == defaultPack {
			continue
		}
		if pack == lymPack || slices.Contains(agentPacks, pack) {
			without = append(without, pack)
			continue
		}
		held, err := readPolicyLines(filepath.Join(policy, packsDirName, pack+packFileSuffix))
		// tenter makes the file of a pack it ships when it is missing, and none of those lists a command.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(held.Outside) > 0 {
			without = append(without, pack)
		}
	}
	return without, nil
}

// refuseDefaultPackWithDoor returns an error when the default pack in the folder packs lists a command under outside.
// A missing file lists none, since tenter then writes the one it ships.
func refuseDefaultPackWithDoor(packs string) error {
	path := filepath.Join(packs, defaultPack+packFileSuffix)
	held, err := readPolicyLines(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(held.Outside) > 0 {
		return fmt.Errorf("a gate's tent cannot start: %s lists commands under outside, and every tent has that pack; "+
			"way forward: the operator moves them to a pack of their own in %s and names that pack under packs, since a gate's tent leaves such a pack out",
			path, packs)
	}
	return nil
}

// readPolicyLines reads the policy or pack at path.
func readPolicyLines(path string) (policyLines, error) {
	var lines policyLines
	data, err := os.ReadFile(path)
	if err == nil {
		err = yaml.Unmarshal(data, &lines)
	}
	if err != nil {
		return policyLines{}, fmt.Errorf("a gate's tent cannot start: %s cannot be read: %w; way forward: the operator fixes the cause it names, and `tenter show` in the hub's folder checks the policy", path, err)
	}
	return lines, nil
}
