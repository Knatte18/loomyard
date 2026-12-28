// fingerprint.go identifies what a gate config declares, for the records of passed gates:
// one tier's declaration, and all that a verify command's calls run.

package gateslot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// VerifyFingerprint returns a hash of what the config has the gate calls of command run.
// It also reports whether a pass of command may stand for a later run of it.
// command is one or more `lym gate` calls.
// The hash covers the tiers, scope and lints of each gate key the calls name.
// It covers the declaration of every tier, with the tier's language and build step.
// It also covers the build step of each of the hub's languages, and the paths that decide how far a run is narrowed.
// It leaves out slots, parallel, timeouts, fixers, memory caps, farm settings and package budgets.
// A pass may not stand for a later run when a key the calls name sets reuse to false.
func (c Config) VerifyFingerprint(command string) (fingerprint string, reuses bool) {
	type keyDeclaration struct {
		Tiers []int
		Scope string
		Lints []string
	}
	type tierDeclaration struct {
		Fingerprint string
		DiffOnly    bool
		WatchPaths  []string
		InputPaths  []string
		Language    string
		Build       BuildStep
	}
	reuses = true
	keys := map[string]keyDeclaration{}
	for _, name := range gateKeysOf(command) {
		key := c.Gates[name]
		keys[name] = keyDeclaration{Tiers: key.Tiers, Scope: key.Scope, Lints: key.Lints}
		reuses = reuses && key.Reuses()
	}
	tiers := map[string]tierDeclaration{}
	for name, tier := range c.Tiers {
		build := withoutTimeout(c.BuildOf(tier))
		tiers[name] = tierDeclaration{
			Fingerprint: TierFingerprint(tier, build, c.InertPaths),
			DiffOnly:    tier.DiffOnly, WatchPaths: tier.WatchPaths, InputPaths: tier.InputPaths,
			Language: c.scoperOf(tier), Build: build,
		}
	}
	languages := map[string]BuildStep{}
	for _, name := range c.HubLanguages() {
		languages[name] = withoutTimeout(c.languageBuild(name))
	}
	return hashDeclaration(struct {
		Keys      map[string]keyDeclaration
		Tiers     map[string]tierDeclaration
		Languages map[string]BuildStep
		LowPaths  []string
		HighPaths []string
	}{keys, tiers, languages, c.Risk.LowPaths, c.Risk.HighPaths}), reuses
}

// withoutTimeout returns build with no timeout.
func withoutTimeout(build BuildStep) BuildStep {
	build.TimeoutMin = 0
	return build
}

// gateKeysOf returns the gate keys that the `--gate` flags of command name, in order.
func gateKeysOf(command string) []string {
	var keys []string
	words := strings.Fields(command)
	for i, word := range words {
		if key, joined := strings.CutPrefix(word, "--gate="); joined {
			keys = append(keys, key)
		} else if word == "--gate" && i+1 < len(words) {
			keys = append(keys, words[i+1])
		}
	}
	return keys
}

// hashDeclaration returns the hex SHA-256 of declaration's JSON form.
func hashDeclaration(declaration any) string {
	data, err := json.Marshal(declaration)
	if err != nil {
		panic(fmt.Sprintf("gateslot: encode a gate declaration: %v", err))
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// TierFingerprint returns a hash of tier's declaration without its parallel, timeouts and slots.
// A changed command, env, targets, counter, results, filter or carry setting therefore never carries a pass over.
// build is hashed only for a tier with shared_build, and inert only when non-empty.
// Optional keys are hashed only at a non-default value, so a tier that sets none of them keeps its fingerprint.
func TierFingerprint(tier Tier, build BuildStep, inert []string) string {
	declaration := struct {
		About       string
		Command     string
		Dir         string
		Env         map[string]string
		AllTargets  string
		Counter     string
		Covers      []int
		PrebuiltLym bool
		Manual      bool
		Results     string     `json:",omitempty"`
		Filter      string     `json:",omitempty"`
		SharedBuild bool       `json:",omitempty"`
		NoCarry     bool       `json:",omitempty"`
		Build       *BuildStep `json:",omitempty"`
		Inert       []string   `json:",omitempty"`
	}{
		About: tier.About, Command: tier.Command, Dir: tier.Dir, Env: tier.Env, AllTargets: tier.AllTargets, Counter: tier.Counter, Covers: tier.Covers, PrebuiltLym: tier.PrebuiltLym, Manual: tier.Manual,
		Results: tier.Results, Filter: tier.Filter, SharedBuild: tier.SharedBuild, NoCarry: tier.NoCarry, Inert: inert,
	}
	if tier.SharedBuild {
		declaration.Build = &build
	}
	return hashDeclaration(declaration)
}
