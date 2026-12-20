// shipped.go holds the shipped layer: lym's own instruction entries.
// They are embedded in the binary in heddle.json's format and, for the glossary and the board policy, as markdown.
// It also holds the layered read that puts them ahead of the repository's entries, with any lym override in force.

package heddleengine

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// The layers an entry comes from.
const (
	// LayerShipped is the read-only layer lym ships in its binary, changed only by a lym release.
	LayerShipped = "shipped"
	// LayerRepository is the repository's own layer, heddle.json in the Bolt checkout.
	LayerRepository = "repository"
	// LayerDerived holds the entries lym builds from the hub's config at each render, such as its effort defaults.
	LayerDerived = "derived"
)

// Headings open the sections of a file target both layers write to, so the repository's texts stay apart from lym's.
const (
	// shippedHeading opens the shipped layer's section.
	shippedHeading = "# LoomYard's own instructions"
	// repositoryHeading opens the repository layer's section when another section precedes it.
	repositoryHeading = "# This repository's instructions"
)

//go:embed shipped.json
var shippedJSON []byte

//go:embed glossary.md
var glossaryText string

// glossaryCoreText is the core of lym's glossary: the terms in everyday use, one defining clause each.
// It tells the reader how to print the full glossary.
//
//go:embed glossary-core.md
var glossaryCoreText string

//go:embed board-policy.md
var boardPolicyText string

const (
	// GlossarySlug is the slug of the shipped entry that carries the core of lym's glossary to every orch session.
	GlossarySlug = "lym-glossary"
	// glossaryOrder places the glossary after every entry of shipped.json.
	glossaryOrder = 300
	// BoardPolicySlug is the slug of the shipped entry that holds lym's board policy, the opening of the board-policy skill.
	BoardPolicySlug = "lym-board-policy"
	// boardPolicyOrder places the board policy after the glossary.
	boardPolicyOrder = 400
	// shellDirectorySlug is the slug of the shipped entry that tells a session never to `cd`.
	shellDirectorySlug = "lym-shell-directory"
)

// markdownEntries are the shipped entries whose text is embedded from a markdown file beside shipped.json,
// so their text is edited as markdown.
var markdownEntries = []Entry{
	{Slug: GlossarySlug, Text: strings.TrimRight(glossaryCoreText, "\n"), Order: glossaryOrder, Targets: []string{OrchPromptTarget}},
	{Slug: BoardPolicySlug, Text: strings.TrimRight(boardPolicyText, "\n"), Order: boardPolicyOrder, Targets: []string{boardPolicySkillTarget}},
}

// shippedStore is the shipped layer, decoded and checked once at package load.
var shippedStore = withMarkdownEntries(decodeShipped(shippedJSON), markdownEntries)

// Glossary returns lym's full glossary: one line per lym term, with its meaning and the words never to use for it.
// It is kept apart from shipped.json so a term is edited as markdown.
// It is read on demand, since an orch session's prompt carries only the glossary's core.
func Glossary() string {
	return glossaryText
}

// ShellDirectoryRule returns the shipped rule that forbids `cd`, without its heading.
// A prompt carries it word for word to an agent that reads no instruction file.
// It is the shipped text even where a lym override of the entry is in force.
// It panics when the shipped layer lacks the entry or the entry has no heading.
// Either is a bug in the lym build itself.
func ShellDirectoryRule() string {
	entry, found := shippedStore.Get(shellDirectorySlug)
	if !found {
		panic(fmt.Sprintf("heddleengine: the shipped layer holds no entry %q", shellDirectorySlug))
	}
	_, rule, headed := strings.Cut(entry.Text, "\n\n")
	if !headed {
		panic(fmt.Sprintf("heddleengine: the shipped entry %q has no heading", shellDirectorySlug))
	}
	return rule
}

// withMarkdownEntries returns store with entries added.
// It panics when an entry is invalid or its slug is taken, since either is a bug in the lym build itself.
func withMarkdownEntries(store Store, entries []Entry) Store {
	for _, entry := range entries {
		if err := ValidateEntry(entry); err != nil {
			panic(fmt.Sprintf("heddleengine: the shipped markdown entry %q is invalid: %v", entry.Slug, err))
		}
		if _, found := store.Get(entry.Slug); found {
			panic(fmt.Sprintf("heddleengine: the shipped layer holds the slug %q twice", entry.Slug))
		}
		store.Entries = append(store.Entries, entry)
	}
	return store
}

// decodeShipped decodes the embedded shipped layer and panics on any defect.
// A malformed shipped layer means a bug in the lym build itself.
// The defects are a decode failure, an entry that fails ValidateEntry, and two entries sharing a slug.
func decodeShipped(data []byte) Store {
	store, err := decodeBytes(data)
	if err != nil {
		panic(fmt.Sprintf("heddleengine: the shipped layer does not decode: %v", err))
	}
	seen := map[string]bool{}
	for _, entry := range store.Entries {
		if err := ValidateEntry(entry); err != nil {
			panic(fmt.Sprintf("heddleengine: the shipped layer holds an invalid entry: %v", err))
		}
		if seen[entry.Slug] {
			panic(fmt.Sprintf("heddleengine: the shipped layer holds the slug %q twice", entry.Slug))
		}
		seen[entry.Slug] = true
	}
	return store
}

// Layers is what a render reads besides the shipped layer.
// Repository is the repository's store.
// Overrides holds the lym overrides in force, and is empty while the hub's heddle.lym_override setting is off.
// OverrideWarning is set when the setting is on but the override file did not load.
// In that case Overrides is empty and the shipped texts stand.
// Derived holds the entries built from the hub's config, which a render or the overview adds;
// DerivedWarning is set when one could not be built.
type Layers struct {
	Repository      Store
	Overrides       Store
	OverrideWarning string
	Derived         []Entry
	DerivedWarning  string
}

// LayeredEntry is an entry with the layer it comes from.
// Overridden reports whether its text is a lym override's in place of the shipped one.
type LayeredEntry struct {
	Entry
	Layer      string
	Overridden bool
}

// Ordered returns the entries in render order:
// the shipped layer's in order, the derived ones, then the repository's in order.
// Each entry is marked with its layer.
// A shipped entry carries the text of its override when Overrides holds one that is not blank.
// This is the render order of every target.
func (l Layers) Ordered() []LayeredEntry {
	var layered []LayeredEntry
	for _, entry := range shippedStore.Ordered() {
		item := LayeredEntry{Entry: entry, Layer: LayerShipped}
		if override, found := l.Overrides.Get(entry.Slug); found && strings.TrimSpace(override.Text) != "" {
			item.Text = override.Text
			item.Overridden = true
		}
		layered = append(layered, item)
	}
	for _, entry := range l.Derived {
		layered = append(layered, LayeredEntry{Entry: entry, Layer: LayerDerived})
	}
	for _, entry := range l.Repository.Ordered() {
		layered = append(layered, LayeredEntry{Entry: entry, Layer: LayerRepository})
	}
	return layered
}

// ReadLayers loads the repository's store from the Bolt checkout boltDir.
// It also loads the lym overrides when the hub sets heddle.lym_override.
// An override file that does not load is left empty and sets its warning.
// The overrides only tune lym's own text, so they may not stop the repository's entries from reading.
// It takes no lock; the caller does.
func ReadLayers(boltDir string) (Layers, error) {
	layers, _, err := readLayers(boltDir)
	return layers, err
}

// readLayers loads the repository's store from the Bolt checkout boltDir,
// and the lym overrides when the hub sets heddle.lym_override, an override file that does not load setting its warning.
// whole reports whether every store file it loaded was present, held bytes that are not blank and decoded.
// It takes no lock.
func readLayers(boltDir string) (layers Layers, whole bool, err error) {
	repository, whole, err := loadFile(boltDir, FileName)
	if err != nil {
		return Layers{}, false, err
	}
	cfg, err := LoadConfig(configengine.Dirs{Board: boltDir})
	if err != nil {
		return Layers{}, false, err
	}
	layers = Layers{Repository: repository}
	if cfg.LymOverride {
		overrides, overridesWhole, err := loadFile(boltDir, OverrideFileName)
		if err != nil {
			layers.OverrideWarning = fmt.Sprintf("the lym overrides are ignored and the shipped texts stand: %v", err)
		}
		layers.Overrides = overrides
		whole = whole && overridesWhole && err == nil
	}
	return layers, whole, nil
}

// refuseShipped refuses a new repository entry under slug when the shipped layer holds it.
// Its message names the way forward.
// The caller asks it only for a slug its store holds no entry under.
// An entry that shares a shipped slug therefore stays open to change and removal.
func refuseShipped(slug string) error {
	if _, found := shippedStore.Get(slug); found {
		return fmt.Errorf("entry %q ships with lym and is read-only, so no entry can be created under it; way forward: give the new entry another slug, or tune the shipped text with `lym heddle set %s --layer %s` in a hub whose heddle.yaml sets %s", slug, slug, OverrideLayer, configengine.KeyName(configModule, LymOverrideKey))
	}
	return nil
}
