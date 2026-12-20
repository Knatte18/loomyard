// policylag.go names each key where a hub's approved grants file differs from the agent policy lym ships.
// It also answers that shipped policy checked.

package tenting

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Knatte18/tenter/tenter"
	"gopkg.in/yaml.v3"
)

// shippedAgentPolicy is the agent policy this binary was built with.
//
//go:embed agentpolicy/grants.yaml
var shippedAgentPolicy []byte

// AgentPolicyLag answers the keys where the grants file in configDir differs from the agent policy this binary ships.
// A hub's approved copy keeps its old content after a shipped change until someone edits it and the operator approves it,
// so the keys name what such a copy lags.
// A key is a dotted path of mapping keys, such as `network.local_tcp`, and names the shallowest entry that differs:
// one that only one of the two holds, or one whose values differ where either value is no mapping.
// Comments and the order of keys do not count, and the keys come sorted.
// A missing config directory or grants file answers none, since tenter refuses the start that finds either one missing.
// It fails when the file cannot be read or parsed.
func AgentPolicyLag(configDir string) ([]string, error) {
	path := filepath.Join(configDir, grantsFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tenting: read %s: %w; way forward: make the file readable", path, err)
	}
	var approved, shipped map[string]any
	if err := yaml.Unmarshal(data, &approved); err != nil {
		return nil, fmt.Errorf("tenting: parse %s: %w; way forward: fix the file, then approve it with %s", path, err, Confinement{ConfigDir: configDir}.ApproveLine())
	}
	if err := yaml.Unmarshal(shippedAgentPolicy, &shipped); err != nil {
		panic(fmt.Sprintf("tenting: the agent policy built into this binary does not parse: %v", err))
	}
	return differingKeys("", approved, shipped), nil
}

// ShippedAgentPolicy answers the agent policy this binary was built with, checked as tenter checks a grants file.
// It panics when that policy does not parse, since the build embeds it.
func ShippedAgentPolicy() tenter.Policy {
	policy, err := tenter.ParsePolicy(AgentPolicyFile, shippedAgentPolicy)
	if err != nil {
		panic(fmt.Sprintf("tenting: the agent policy built into this binary does not parse: %v", err))
	}
	return policy
}

// differingKeys answers the sorted keys below prefix where the mappings approved and shipped differ.
func differingKeys(prefix string, approved, shipped map[string]any) []string {
	var keys []string
	for _, name := range slices.Sorted(maps.Keys(mergedKeys(approved, shipped))) {
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		approvedValue, inApproved := approved[name]
		shippedValue, inShipped := shipped[name]
		approvedMapping, approvedIsMapping := approvedValue.(map[string]any)
		shippedMapping, shippedIsMapping := shippedValue.(map[string]any)
		switch {
		case inApproved && inShipped && approvedIsMapping && shippedIsMapping:
			keys = append(keys, differingKeys(key, approvedMapping, shippedMapping)...)
		case !inApproved || !inShipped || !reflect.DeepEqual(approvedValue, shippedValue):
			keys = append(keys, key)
		}
	}
	return keys
}

// mergedKeys answers the set of keys either mapping holds.
func mergedKeys(first, second map[string]any) map[string]bool {
	keys := map[string]bool{}
	for name := range first {
		keys[name] = true
	}
	for name := range second {
		keys[name] = true
	}
	return keys
}
