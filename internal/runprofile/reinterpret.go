// reinterpret.go carries a hub's profiles.yaml across template changes the reconcile's follow alone gets wrong.
// The first is the move from one flat block per profile to one block per recipe.
// Then come the drop of the retired arras recipe's blocks and default, and the drop of the pawl default.
// Then come the arras blocks the profiles gained beside their tapestry blocks,
// and the move of the blocks and default the profiles held under the arras recipe's former name, jacquard.

package runprofile

import (
	"bytes"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// PerRecipeBlocksReinterpretationID names the change that gave each profile one block per recipe.
// A profile held one flat block before it, module name to keys.
const PerRecipeBlocksReinterpretationID = "profiles-per-recipe-blocks"

// ArrasDroppedReinterpretationID names the change that removed the retired arras recipe.
// That recipe ran Discussion and the split perch.
// The change drops every profile block and default of that recipe.
const ArrasDroppedReinterpretationID = "profiles-arras-dropped"

// retiredArrasRecipe names the retired arras recipe as a profile block key and a defaults key.
// The current arras recipe took the same name, so a block's keys tell the two apart.
const retiredArrasRecipe = "arras"

// PawlDefaultReinterpretationID names the change that stopped the starting profiles covering the pawl recipe.
// That recipe's rows hold no review perch a block could tune.
const PawlDefaultReinterpretationID = "profiles-pawl-default-dropped"

// ArrasBlocksReinterpretationID names the change that gave each profile holding a tapestry block an arras block.
// The ID holds the recipe's former name, jacquard, since a hub records the change as applied under it.
const ArrasBlocksReinterpretationID = "profiles-jacquard-blocks"

// arrasRecipe names the arras recipe, the run of tapestry's rows after Discussion, as a profile block key.
const arrasRecipe = "arras"

// JacquardRenamedReinterpretationID names the change that renamed the jacquard recipe arras.
// The change moves each profile's jacquard block and defaults.jacquard under arras.
const JacquardRenamedReinterpretationID = "profiles-jacquard-renamed-arras"

// formerArrasRecipe names the arras recipe's former name, jacquard, as a profile block key and a defaults key.
const formerArrasRecipe = "jacquard"

// loomModule and discussionArea name the loom module and its Discussion perch's old area in a recipe block.
// The motif module holds that area now.
// An arras block holds neither, since an arras run has no Discussion row.
// splitArea names the loom area of the retired arras recipe's split perch, which no current block holds.
const (
	loomModule     = "loom"
	discussionArea = "discussion"
	splitArea      = "split"
)

// ReinterpretFlatProfiles repairs the bytes of a hub profiles.yaml that its flat profiles keep from loading.
// A flat profile holds the old shape, module name to keys, with no recipe level.
// A flat profile the template names is replaced with the template's profile of that name.
// Most of its old keys no longer exist under the names it holds them by, so they are dropped,
// and the replacement is reported as one flagged line with a way forward.
// A flat profile the template does not name is flagged with its hand fix and left as it is.
// So is one written through an alias or a merge key, or one holding a YAML anchor.
// A profile of one block per recipe with a block that is no mapping is flagged for a hand fix and left as it is,
// so its valid recipe blocks are kept.
// It keeps comments and every other entry.
// A file with no flat profile is returned unchanged, with no line.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretFlatProfiles(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	var entries map[string]any
	if err := document.Decode(&entries); err != nil {
		return nil, nil, nil, fmt.Errorf("decode the profiles config: %w", err)
	}
	root := document.Content[0]
	shipped := templateEntries()
	replaced := false
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if name == DefaultsEntry {
			continue
		}
		flat, mixed := flatProfile(entries[name])
		if !flat && !mixed {
			continue
		}
		profileKey := configengine.KeyName(ModuleName, name)
		if mixed {
			flagged = append(flagged, fmt.Sprintf("%s: profile %s holds a recipe block beside a block that is no mapping, so the file does not load, "+
				"and it is left as it is, so its valid recipe blocks are kept; "+
				"way forward: in the editor `lym config profiles` opens, fix the block that is no mapping",
				profileKey, name))
			continue
		}
		template, named := shipped[name]
		if !named {
			flagged = append(flagged, fmt.Sprintf("%s: profile %s holds the old flat shape, module name to keys, so the file does not load; "+
				"way forward: give it one block per recipe, recipe name to module name to keys, with `lym config profiles --set %s='<json object>'`, "+
				"or remove it in the editor `lym config profiles` opens",
				profileKey, name, name))
			continue
		}
		profileNode := mappingValue(root, name)
		if profileNode == nil || profileNode.Kind != yaml.MappingNode || holdsAnchor(profileNode) {
			flagged = append(flagged, fmt.Sprintf("%s: profile %s holds the old flat shape, module name to keys, so the file does not load, "+
				"and it is written through an alias, a merge key or a YAML anchor, so it is left as it is; "+
				"way forward: in the editor `lym config profiles` opens, replace it with the template's %s profile",
				profileKey, name, name))
			continue
		}
		var block yaml.Node
		if err := block.Encode(template); err != nil {
			return nil, nil, nil, fmt.Errorf("encode the template's profile %s: %w", name, err)
		}
		setMappingValue(root, name, &block)
		replaced = true
		flagged = append(flagged, fmt.Sprintf("%s: profile %s held the old flat shape, module name to keys, which does not load, "+
			"so it is replaced with the template's %s profile and its old settings are dropped; "+
			"way forward: retune a recipe's block with `lym config profiles --set %s.<recipe>='<json object>'`",
			profileKey, name, name, name))
	}
	if !replaced {
		return existing, nil, flagged, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	return rewritten, nil, flagged, nil
}

// flatProfile reports whether value, a decoded top-level entry of a profiles file, is flat or mixed.
// The flat shape maps module name to keys, so every value one level below a recipe block's place is no mapping.
// A profile with a mapping there beside a value that is none is mixed, not flat:
// it is a profile of one block per recipe with a broken block.
func flatProfile(value any) (flat, mixed bool) {
	profile, ok := value.(map[string]any)
	if !ok {
		return false, false
	}
	var holdsMapping, holdsNonMapping bool
	for _, block := range profile {
		modules, ok := block.(map[string]any)
		if !ok {
			continue
		}
		for _, keys := range modules {
			if _, ok := keys.(map[string]any); ok {
				holdsMapping = true
			} else {
				holdsNonMapping = true
			}
		}
	}
	return holdsNonMapping && !holdsMapping, holdsNonMapping && holdsMapping
}

// ReinterpretArrasDropped repairs the bytes of a hub profiles.yaml that holds entries of the retired arras recipe.
// The current arras recipe took that recipe's name.
// The reconcile's template follow runs before this rewrite and may already have written the current recipe's blocks.
// A retired block holds a Discussion setting or a loom.split key, which no current block holds;
// the loom.split keys no longer exist, so a file holding one does not load.
// It drops every retired block, and drops defaults.arras when the profile it names is left with no arras block.
// A current block, and a default naming a profile that holds one, are kept.
// It keeps comments and every other key.
// It reports each drop as one flagged line, since a dropped block loses the settings the hub tuned in it.
// An entry it would drop that is written through an alias, a merge key or a YAML anchor is flagged for a hand edit.
// Such an entry is left as it is, and the other entries are still dropped.
// A file with nothing to drop is returned unchanged, with no line.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretArrasDropped(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	// The values are judged decoded, so an entry reached through an alias or a merge key counts.
	var entries map[string]any
	if err := document.Decode(&entries); err != nil {
		return nil, nil, nil, fmt.Errorf("decode the profiles config: %w", err)
	}
	root := document.Content[0]
	handEdit := func(key string) string {
		return fmt.Sprintf("%s: the retired arras recipe's entry does not load, "+
			"and it is written through an alias, a merge key or a YAML anchor, so it is left as it is; "+
			"way forward: remove it by hand in the editor `lym config profiles` opens", key)
	}
	dropped := false
	holdsCurrentArras := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if name == DefaultsEntry {
			continue
		}
		profile, _ := entries[name].(map[string]any)
		block, isHeld := profile[retiredArrasRecipe]
		if !isHeld {
			continue
		}
		if !retiredArrasBlock(block) {
			holdsCurrentArras[name] = true
			continue
		}
		key := configengine.KeyName(ModuleName, name+"."+retiredArrasRecipe)
		if !dropOwnArrasKey(mappingValue(root, name)) {
			flagged = append(flagged, handEdit(key))
			continue
		}
		dropped = true
		flagged = append(flagged, fmt.Sprintf("%s: dropped, since it is the retired arras recipe's block, and the settings the block held are lost; "+
			"way forward: none needed", key))
	}
	defaults, _ := entries[DefaultsEntry].(map[string]any)
	if held, isHeld := defaults[retiredArrasRecipe]; isHeld {
		if named, _ := held.(string); !holdsCurrentArras[named] {
			key := configengine.KeyName(ModuleName, DefaultsEntry+"."+retiredArrasRecipe)
			if dropOwnArrasKey(mappingValue(root, DefaultsEntry)) {
				dropped = true
				flagged = append(flagged, fmt.Sprintf("%s: %v is dropped, since that profile holds no block of the current arras recipe; "+
					"way forward: none needed", key, held))
			} else {
				flagged = append(flagged, handEdit(key))
			}
		}
	}
	if !dropped {
		return existing, nil, flagged, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	return rewritten, nil, flagged, nil
}

// dropOwnArrasKey removes the arras key from entry, a profile's or the defaults' mapping node.
// It reports whether it removed the key.
// It leaves entry as it is and reports false when entry is no plain mapping or holds a YAML anchor.
// It does the same when entry still holds the key through a merge key once its own key is gone.
func dropOwnArrasKey(entry *yaml.Node) bool {
	if entry == nil || entry.Kind != yaml.MappingNode || holdsAnchor(entry) || holdsBesideOwnKey(entry, retiredArrasRecipe) {
		return false
	}
	return removeMappingKey(entry, retiredArrasRecipe)
}

// retiredArrasBlock reports whether block, a decoded arras block, belongs to the retired arras recipe.
// Only that recipe's blocks held a Discussion setting, under module motif or loom.discussion, or a loom.split key:
// the current recipe's run has no Discussion row and no split perch.
func retiredArrasBlock(block any) bool {
	modules, _ := block.(map[string]any)
	if _, held := modules[loomengine.MotifModule]; held {
		return true
	}
	loom, _ := modules[loomModule].(map[string]any)
	_, discussion := loom[discussionArea]
	_, split := loom[splitArea]
	return discussion || split
}

// ReinterpretJacquardRenamed moves a hub profiles.yaml's jacquard blocks and default under arras, the recipe's new name.
// Each profile's jacquard block is laid over its arras block, which the template follow may already have written.
// A value the hub set under jacquard wins and the template's values fill the rest; the jacquard block is then removed.
// defaults.jacquard replaces defaults.arras the same way.
// It keeps comments and every other key, and returns one rewrote line per moved block or default.
// An entry written through an alias, a merge key or a YAML anchor is flagged for a hand edit and left as it is.
// A file with no jacquard block or default is returned unchanged, with no line.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretJacquardRenamed(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	// The values are judged decoded, so an entry reached through an alias or a merge key counts.
	var entries map[string]any
	if err := document.Decode(&entries); err != nil {
		return nil, nil, nil, fmt.Errorf("decode the profiles config: %w", err)
	}
	root := document.Content[0]
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		entry, _ := entries[name].(map[string]any)
		former, isHeld := entry[formerArrasRecipe]
		if !isHeld {
			continue
		}
		formerKey := configengine.KeyName(ModuleName, name+"."+formerArrasRecipe)
		newKey := configengine.KeyName(ModuleName, name+"."+arrasRecipe)
		node := mappingValue(root, name)
		if node == nil || node.Kind != yaml.MappingNode || holdsAnchor(node) || holdsBesideOwnKey(node, formerArrasRecipe) {
			flagged = append(flagged, fmt.Sprintf("%s: the jacquard recipe is now arras, "+
				"and the entry is written through an alias, a merge key or a YAML anchor, so it is left as it is; "+
				"way forward: in the editor `lym config profiles` opens, move it to %s by hand", formerKey, newKey))
			continue
		}
		moved := former
		if name != DefaultsEntry {
			moved = overlaid(entry[arrasRecipe], former)
		}
		var value yaml.Node
		if err := value.Encode(moved); err != nil {
			return nil, nil, nil, fmt.Errorf("encode %s: %w", newKey, err)
		}
		setMappingValue(node, arrasRecipe, &value)
		removeMappingKey(node, formerArrasRecipe)
		rewrote = append(rewrote, fmt.Sprintf("%s: moved to %s, since the jacquard recipe is now arras; way forward: none needed", formerKey, newKey))
	}
	if len(rewrote) == 0 {
		return existing, nil, flagged, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	return rewritten, rewrote, flagged, nil
}

// overlaid returns top laid over base.
// Where both hold a mapping, the two are overlaid key by key, base filling only the keys top lacks;
// anywhere else top's value wins.
func overlaid(base, top any) any {
	baseMapping, baseIsMapping := base.(map[string]any)
	topMapping, topIsMapping := top.(map[string]any)
	if !baseIsMapping || !topIsMapping {
		return top
	}
	merged := maps.Clone(baseMapping)
	for key, value := range topMapping {
		merged[key] = overlaid(baseMapping[key], value)
	}
	return merged
}

// ReinterpretPawlDefault repairs the bytes of a hub profiles.yaml that its pawl default keeps from loading.
// It drops defaults.pawl when the profile it names holds no pawl block.
// It keeps comments and every other key.
// It reports the drop as one flagged line with a way forward.
// A default written through an alias or a merge key is flagged for a hand edit, and the file is left as it is.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretPawlDefault(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return dropUncoveredDefault(existing, shedrun.RecipePawl)
}

// dropUncoveredDefault drops recipe's default from the profiles file existing.
// It does so only when the profile that default names holds no block for recipe.
// It keeps comments and every other key.
// The drop does not keep what the default meant, so it is reported as one flagged line with a way forward.
// A default written through an alias or a merge key is flagged for a hand edit, and the file is left as it is.
// A file with no such default is returned unchanged, with no line.
func dropUncoveredDefault(existing []byte, recipe string) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	// The values are judged decoded, so a block reached through an alias or a merge key counts.
	var entries map[string]any
	if err := document.Decode(&entries); err != nil {
		return nil, nil, nil, fmt.Errorf("decode the profiles config: %w", err)
	}
	defaults, _ := entries[DefaultsEntry].(map[string]any)
	name, named := defaults[recipe].(string)
	if !named {
		return existing, nil, nil, nil
	}
	profile, _ := entries[name].(map[string]any)
	if _, covered := profile[recipe]; covered {
		return existing, nil, nil, nil
	}
	defaultsNode := mappingValue(document.Content[0], DefaultsEntry)
	if defaultsNode == nil || holdsBesideOwnKey(defaultsNode, recipe) || !removeMappingKey(defaultsNode, recipe) {
		line := fmt.Sprintf("%s.%s: %s names a profile with no %s block, so the file does not load, and it is written through an alias or a merge key; "+
			"way forward: remove that default by hand with `lym config profiles`", DefaultsEntry, recipe, name, recipe)
		return existing, nil, []string{line}, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	line := fmt.Sprintf("%s.%s: %s is dropped, even where another notice lists it as kept, since profile %s holds no %s block, "+
		"so such a task naming no profile now runs on the hub's own config; "+
		"way forward: to keep a default, add the block with `lym config profiles --set %s.%s='<json object>'`, then set the default again",
		DefaultsEntry, recipe, name, name, recipe, name, recipe)
	return rewritten, nil, []string{line}, nil
}

// ReinterpretArrasBlocks gives the arras blocks of a hub profiles.yaml the values the hub set for tapestry runs.
// Each profile holding a tapestry block gets an arras block.
// The new block holds that block's settings but loom.discussion and module motif.
// That block replaces any arras block that differs.
// A profile whose tapestry block the operator tuned so keeps that tuning for arras runs.
// defaults.arras is set to the profile defaults.tapestry names when that profile then holds an arras block.
// It is dropped otherwise.
// It keeps comments and every other key, and returns one rewrote line per changed block or default.
// An aliased profile or defaults entry is rewritten in the mapping its alias names.
// One supplied through a merge key is flagged for a hand edit and left as it is.
// So is an arras block or default that would change and holds a YAML anchor.
// Replacing it could leave an alias with no anchor.
// A file whose arras blocks and default already match is returned unchanged, with no line.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretArrasBlocks(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	// The values are judged decoded, so a block reached through an alias or a merge key counts.
	var entries map[string]any
	if err := document.Decode(&entries); err != nil {
		return nil, nil, nil, fmt.Errorf("decode the profiles config: %w", err)
	}
	root := document.Content[0]
	holdsArras := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if name == DefaultsEntry {
			continue
		}
		profile, _ := entries[name].(map[string]any)
		current, held := profile[arrasRecipe]
		holdsArras[name] = held
		tapestry, ok := profile[shedrun.RecipeTapestry].(map[string]any)
		if !ok {
			continue
		}
		want := arrasSettings(tapestry)
		if reflect.DeepEqual(current, want) {
			continue
		}
		blockKey := configengine.KeyName(ModuleName, name+"."+arrasRecipe)
		profileNode := ownMapping(root, name)
		if profileNode == nil {
			flagged = append(flagged, fmt.Sprintf("%s: profile %s holds a %s block but is supplied through a merge key, so it gained no %s block from it; "+
				"way forward: add the block by hand with `lym config profiles --set %s.%s='<json object>'`",
				blockKey, name, shedrun.RecipeTapestry, arrasRecipe, name, arrasRecipe))
			continue
		}
		if old := mappingValue(profileNode, arrasRecipe); old != nil && holdsAnchor(old) {
			flagged = append(flagged, fmt.Sprintf("%s: profile %s's %s block carries a YAML anchor another entry may alias, so it is left as it is; "+
				"way forward: in the editor `lym config profiles` opens, write out the anchor and each alias of it, then set the block there",
				blockKey, name, arrasRecipe))
			continue
		}
		var block yaml.Node
		if err := block.Encode(want); err != nil {
			return nil, nil, nil, fmt.Errorf("encode the %s block of profile %s: %w", arrasRecipe, name, err)
		}
		setMappingValue(profileNode, arrasRecipe, &block)
		holdsArras[name] = true
		rewrote = append(rewrote, fmt.Sprintf("%s: set to the profile's %s block without loom.%s and module %s, so its %s runs take the values its %s runs took; "+
			"way forward: none needed, or tune the block apart with `lym config profiles`",
			blockKey, shedrun.RecipeTapestry, discussionArea, loomengine.MotifModule, arrasRecipe, shedrun.RecipeTapestry))
	}

	defaultLines, defaultFlags := reinterpretArrasDefault(ownMapping(root, DefaultsEntry), entries[DefaultsEntry], holdsArras)
	rewrote = append(rewrote, defaultLines...)
	flagged = append(flagged, defaultFlags...)
	if len(rewrote) == 0 {
		return existing, nil, flagged, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	return rewritten, rewrote, flagged, nil
}

// reinterpretArrasDefault sets or drops defaults.arras in defaultsNode.
// It sets it to the profile defaults.tapestry names when holdsArras says that profile holds an arras block.
// It drops it otherwise.
// holdsArras describes the profiles after the blocks' rewrite.
// defaults is the decoded defaults entry.
// A nil defaultsNode stands for a defaults entry supplied through a merge key.
// It returns one rewrote line for a change.
// It returns one flagged line for a change it leaves to a hand edit:
// a default supplied through a merge key or holding a YAML anchor.
func reinterpretArrasDefault(defaultsNode *yaml.Node, defaults any, holdsArras map[string]bool) (rewrote, flagged []string) {
	entries, _ := defaults.(map[string]any)
	tapestryDefault, named := entries[shedrun.RecipeTapestry].(string)
	current, held := entries[arrasRecipe]
	defaultKey := configengine.KeyName(ModuleName, DefaultsEntry+"."+arrasRecipe)
	mergeFlag := fmt.Sprintf("%s: the default is supplied through a merge key, so it is left as it is; "+
		"way forward: set it by hand with `lym config profiles` to the profile %s names, or remove it when that profile holds no %s block",
		defaultKey, configengine.KeyName(ModuleName, DefaultsEntry+"."+shedrun.RecipeTapestry), arrasRecipe)
	anchorFlag := fmt.Sprintf("%s: the default carries a YAML anchor another entry may alias, so it is left as it is; "+
		"way forward: in the editor `lym config profiles` opens, write out the anchor and each alias of it, then set or remove the default there",
		defaultKey)
	var own *yaml.Node
	if defaultsNode != nil {
		own = mappingValue(defaultsNode, arrasRecipe)
	}
	anchored := own != nil && holdsAnchor(own)
	if named && holdsArras[tapestryDefault] {
		if current == tapestryDefault {
			return nil, nil
		}
		if defaultsNode == nil {
			return nil, []string{mergeFlag}
		}
		if anchored {
			return nil, []string{anchorFlag}
		}
		setMappingValue(defaultsNode, arrasRecipe, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: tapestryDefault})
		return []string{fmt.Sprintf("%s: set to %s, the profile a %s task naming no profile takes; way forward: none needed",
			defaultKey, tapestryDefault, shedrun.RecipeTapestry)}, nil
	}
	if !held {
		return nil, nil
	}
	// Dropping an own key a merge key also supplies would leave the merged default in force.
	if defaultsNode == nil || holdsBesideOwnKey(defaultsNode, arrasRecipe) {
		return nil, []string{mergeFlag}
	}
	if anchored {
		return nil, []string{anchorFlag}
	}
	removeMappingKey(defaultsNode, arrasRecipe)
	return []string{fmt.Sprintf("%s: dropped, since %s names no profile holding an %s block, so an %s task naming no profile runs on the hub's own config; "+
		"way forward: to keep a default, set it with `lym config profiles` to a profile holding an %s block",
		defaultKey, configengine.KeyName(ModuleName, DefaultsEntry+"."+shedrun.RecipeTapestry), arrasRecipe, arrasRecipe, arrasRecipe)}, nil
}

// arrasSettings returns an arras block's settings for a profile whose tapestry block holds tapestry:
// every module's keys but module motif and the loom module's Discussion area,
// and no loom module when that area was its only key.
// Both are left out, so the derived block holds no Discussion setting whether the block move has reached the file or not.
func arrasSettings(tapestry map[string]any) map[string]any {
	settings := maps.Clone(tapestry)
	delete(settings, loomengine.MotifModule)
	loom, ok := settings[loomModule].(map[string]any)
	if !ok {
		return settings
	}
	loom = maps.Clone(loom)
	delete(loom, discussionArea)
	if len(loom) == 0 {
		delete(settings, loomModule)
	} else {
		settings[loomModule] = loom
	}
	return settings
}

// encodeDocument writes document back to YAML bytes at the template's two-space indent.
func encodeDocument(document *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, fmt.Errorf("write the profiles config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("write the profiles config: %w", err)
	}
	return out.Bytes(), nil
}

// mappingValue returns the value node mapping holds under key, nil when it holds none.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// holdsAnchor reports whether node or any node under it defines a YAML anchor.
func holdsAnchor(node *yaml.Node) bool {
	return node.Anchor != "" || slices.ContainsFunc(node.Content, holdsAnchor)
}

// holdsBesideOwnKey reports whether mapping still holds key once its own key is left out, as through a merge key.
// mapping must be part of a document that decodes.
func holdsBesideOwnKey(mapping *yaml.Node, key string) bool {
	rest := *mapping
	rest.Content = slices.Clone(mapping.Content)
	removeMappingKey(&rest, key)
	var entries map[string]any
	// The whole document decoded, so this part of it does.
	_ = rest.Decode(&entries)
	_, held := entries[key]
	return held
}

// ownMapping returns the mapping node root holds under key as its own key, following an alias to its anchored mapping.
// A write to an anchored mapping reaches every entry aliasing it, as each holds the same values.
// It returns nil when root holds key only through a merge key, or holds no mapping under it.
func ownMapping(root *yaml.Node, key string) *yaml.Node {
	node := mappingValue(root, key)
	if node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	return node
}

// setMappingValue sets key's value in mapping to value.
// It writes in place when mapping holds key as its own key, and appends the pair otherwise.
func setMappingValue(mapping *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1] = value
			return
		}
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

// removeMappingKey removes key and its value from mapping, and reports whether mapping held it as its own key.
// A nil mapping holds none.
func removeMappingKey(mapping *yaml.Node, key string) bool {
	if mapping == nil {
		return false
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = slices.Delete(mapping.Content, i, i+2)
			return true
		}
	}
	return false
}
