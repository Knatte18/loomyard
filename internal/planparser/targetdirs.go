// targetdirs.go maps a card's refs, read-only, to the worktree directories, files and code locations they name.
// It lives here so every ref-shape and glyph-to-path decision stays inside this package.
// This placement follows the Planparser Sole-Parser and Glyph Conversion Chokepoint invariants.

package planparser

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// TargetDir is one worktree-relative directory a card's targets live in.
type TargetDir struct {
	// Dir is the slash-separated directory, "." for the worktree root.
	Dir string

	// DeleteOnly reports whether every target in Dir sits in a Delete group.
	DeleteOnly bool

	// NamesGo reports whether some non-Delete target in Dir is a .go path, a glyph or a handle naming Go source.
	// It is false under a plan with no glyph alphabet.
	NamesGo bool
}

// CardTargetDirs returns one entry per directory that the card's targets live in, in first-seen order.
// A path target maps to its own directory, or to itself when it names a directory.
// A glyph or `plan:` handle maps to its unit's path, or to that path's directory when the unit is a file.
// An external test package's unit maps to its package directory.
// A Rename group contributes its pairs' New side alone.
// Uses is excluded, since it is read rather than written.
// isFile reports whether a slash-separated worktree-relative path is a file on disk.
// A target spelled as a directory that isFile accepts is a file with no extension:
// it counts for the directory above it, and does not name Go source.
// A member glyph or handle names a package and never a file, so it keeps its directory.
// A nil plan reads as the default language.
func CardTargetDirs(plan *Plan, card Card, isFile func(path string) bool) []TargetDir {
	if plan == nil {
		plan = &Plan{}
	}
	var order []string
	byDir := map[string]*TargetDir{}

	add := func(raw string, deleted bool) {
		dir, namesGo, ok := targetDir(plan, raw)
		if !ok {
			return
		}
		// A ref without a file extension reads as a directory, and only the disk tells that it is a file.
		if _, member := RefMember(plan, raw); !member && isFile(dir) {
			dir, namesGo = path.Dir(dir), false
		}
		entry, seen := byDir[dir]
		if !seen {
			entry = &TargetDir{Dir: dir, DeleteOnly: true}
			byDir[dir] = entry
			order = append(order, dir)
		}
		if !deleted {
			entry.DeleteOnly = false
			entry.NamesGo = entry.NamesGo || namesGo
		}
	}

	for _, g := range card.TargetGroups {
		deleted := g.Type == CardTypeDelete
		if g.Type == CardTypeRename {
			for _, p := range g.Pairs {
				add(p.New, deleted)
			}
			continue
		}
		for _, ref := range g.Refs {
			add(ref, deleted)
		}
	}

	dirs := make([]TargetDir, 0, len(order))
	for _, dir := range order {
		dirs = append(dirs, *byDir[dir])
	}
	return dirs
}

// CardTargetPaths returns the worktree-relative path each of the card's targets names, in first-seen order.
// Each path is slash-separated.
// A path target is itself, whether it names a file or a directory.
// A glyph or `plan:` handle is its unit's path, the package directory for a Go package unit.
// A Rename group contributes its pairs' New side alone.
// Uses is excluded, since it is read rather than written.
// complete reports whether every target names a path for certain, so paths holds them all.
// A member of a unit that is no path, such as a C# namespace, names none.
// A name with no slash may also be read as a unit or a symbol that is no path:
// it then gives its spelling as a path, and complete is false.
// A nil plan reads as the default language.
func CardTargetPaths(plan *Plan, card Card) (paths []string, complete bool) {
	if plan == nil {
		plan = &Plan{}
	}
	complete = true
	add := func(raw string) {
		body := raw
		if stripped, isHandle := HandleBody(raw); isHandle {
			body = stripped
		}
		if isSymbolRef(raw) || readsAsDottedName(plan, body) {
			complete = false
		}
		unit, _, ok := refUnit(plan, raw)
		if !ok || unit == "" {
			complete = false
			if unit, ok = PathEntryPath(body); !ok || unit == "" {
				return
			}
		}
		if cleaned := path.Clean(unit); !slices.Contains(paths, cleaned) {
			paths = append(paths, cleaned)
		}
	}
	for _, g := range card.TargetGroups {
		if g.Type == CardTypeRename {
			for _, p := range g.Pairs {
				add(p.New)
			}
			continue
		}
		for _, ref := range g.Refs {
			add(ref)
		}
	}
	return paths, complete
}

// ModulePackages is one module's Go package arguments among a set of cards' targets.
type ModulePackages struct {
	// Dir is the module directory relative to the worktree, "." for the root module.
	Dir string

	// Packages are the module-relative package arguments, each once, in first-seen order.
	Packages []string
}

// CardPackages returns the Go package arguments that the cards' targets live in, grouped per module.
// The root module comes first when it has any, then each nested module in first-seen order.
// A directory drops out when every target in it is a Delete.
// It also drops out when every target the cards place in it is a removal, a Delete, a Move or a Rename's old side,
// and it directly holds no .go file in worktree.
// It also drops out when it neither names Go source nor directly holds a .go file in worktree,
// so a stencil or doc folder never reaches `go test`.
// It also drops out, whatever the cards write to it, when it is missing in worktree
// and a card numbered after the one targeting it removes it.
// A target that is a file on disk with no extension counts for the directory above it, and does not name Go source.
// A directory belongs to a nested module as the plan stands once the last card in cards has run.
func CardPackages(plan *Plan, cards []Card, worktree string) []ModulePackages {
	if len(cards) == 0 {
		return nil
	}
	modules := NestedModules(plan, cards[len(cards)-1].Number, worktree)
	removedFrom := map[string]bool{}
	writtenTo := map[string]bool{}
	for _, card := range cards {
		for _, ref := range removedRefs(card) {
			if dir, _, ok := targetDir(plan, ref); ok {
				removedFrom[dir] = true
			}
		}
		for _, ref := range writtenRefs(card) {
			if dir, _, ok := targetDir(plan, ref); ok {
				writtenTo[dir] = true
			}
		}
	}
	root := ModulePackages{Dir: "."}
	var nested []ModulePackages
	for _, card := range cards {
		for _, td := range CardTargetDirs(plan, card, worktreeFile(worktree)) {
			dir := td.Dir
			holdsGo := holdsGoFile(filepath.Join(worktree, filepath.FromSlash(dir)))
			removedPackage := removedFrom[dir] && !writtenTo[dir] && !holdsGo
			if td.DeleteOnly || removedPackage || !(td.NamesGo || holdsGo) || removedByLaterCard(plan, cards, card.Number, worktree, dir) {
				continue
			}
			module := ModuleOf(modules, dir)
			if module == "." {
				root.Packages = appendPackage(root.Packages, dir)
				continue
			}
			index := slices.IndexFunc(nested, func(m ModulePackages) bool { return m.Dir == module })
			if index < 0 {
				nested = append(nested, ModulePackages{Dir: module})
				index = len(nested) - 1
			}
			relative := "."
			if dir != module {
				relative = strings.TrimPrefix(dir, module+"/")
			}
			nested[index].Packages = appendPackage(nested[index].Packages, relative)
		}
	}
	if len(root.Packages) == 0 {
		return nested
	}
	return append([]ModulePackages{root}, nested...)
}

// appendPackage appends dir, spelled as a `go` package argument, to packages unless it is already there.
func appendPackage(packages []string, dir string) []string {
	arg := "."
	if dir != "." {
		arg = "./" + dir
	}
	if slices.Contains(packages, arg) {
		return packages
	}
	return append(packages, arg)
}

// removedRefs returns the refs whose code a card takes out of their place: its covers and its Move sources.
// A Move group lists the source alone, so the moved code leaves that source's directory.
func removedRefs(card Card) []string {
	refs := CardCovers(card)
	for _, group := range card.TargetGroups {
		if group.Type == CardTypeMove {
			refs = append(refs, group.Refs...)
		}
	}
	return refs
}

// removedByLaterCard reports whether dir, slash-separated and worktree-relative, is missing under worktree.
// It also needs a card in cards numbered after number to remove dir, through a cover or a Move source.
func removedByLaterCard(plan *Plan, cards []Card, number int, worktree, dir string) bool {
	if _, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(dir))); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for _, card := range cards {
		if card.Number <= number {
			continue
		}
		if slices.ContainsFunc(removedRefs(card), func(ref string) bool { return refRemovesDir(plan, ref, dir) }) {
			return true
		}
	}
	return false
}

// refRemovesDir reports whether removing ref can take away dir.
// A removed file, with or without an extension, can take away the directory it lies in.
// A removed directory or package can take away itself, every directory under it and the directory it lies in.
// A removed member takes away code, never a directory.
func refRemovesDir(plan *Plan, ref, dir string) bool {
	if _, member := RefMember(plan, ref); member {
		return false
	}
	scope, _, ok := RefScope(plan, ref)
	if !ok {
		return false
	}
	return path.Dir(scope) == dir || scope == dir || strings.HasPrefix(dir, scope+"/")
}

// writtenRefs returns the refs a card places code at: every target that is neither a Delete nor a Move source.
// A Rename group contributes its pairs' New side alone.
func writtenRefs(card Card) []string {
	var refs []string
	for _, group := range card.TargetGroups {
		switch group.Type {
		case CardTypeDelete, CardTypeMove:
		case CardTypeRename:
			for _, pair := range group.Pairs {
				refs = append(refs, pair.New)
			}
		default:
			refs = append(refs, group.Refs...)
		}
	}
	return refs
}

// worktreeFile returns the check that a worktree-relative path under worktree exists and is not a directory.
func worktreeFile(worktree string) func(string) bool {
	return func(relPath string) bool {
		info, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(relPath)))
		return err == nil && !info.IsDir()
	}
}

// holdsGoFile reports whether dir directly holds a .go file.
func holdsGoFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			return true
		}
	}
	return false
}

// RefFile returns the worktree-relative file a card ref names, and false when the ref names no file.
// A path ref with a file extension is itself, and a glyph or `plan:` handle whose unit is a file is that file.
// A directory or package unit and an unmappable ref have no file.
// A nil plan reads as the default language.
func RefFile(plan *Plan, ref string) (string, bool) {
	if plan == nil {
		plan = &Plan{}
	}
	unit, _, ok := refUnit(plan, ref)
	if !ok || !hasFileExtension(unit) {
		return "", false
	}
	return path.Clean(unit), true
}

// RefScope returns the worktree scope a card ref covers, and false when the ref names no unit.
// A unit or path with a file extension is that cleaned file, and isFile is true.
// Any other unit is its directory, with isFile false.
// The pseudo-unit of a Go external test package, taken from a glyph or `plan:` handle, names its package directory.
// A nil plan reads as the default language.
func RefScope(plan *Plan, ref string) (scope string, isFile bool, ok bool) {
	if plan == nil {
		plan = &Plan{}
	}
	unit, _, ok := refUnit(plan, ref)
	if !ok || unit == "" {
		return "", false, false
	}
	if hasFileExtension(unit) {
		return path.Clean(unit), true, true
	}
	return path.Clean(unit), false, true
}

// RefCovers reports whether cover covers target.
// cover is a ref a card removes or replaces: a Rename pair's old side or a Delete ref.
// target is a ref an earlier card writes.
// A cover naming a member, a glyph or `plan:` handle that is not a self glyph, covers a target naming the same member.
// A cover naming a file covers a target in that same file.
// It also covers a glyph or handle target whose package directory is the file's directory.
// A cover naming a directory covers a target whose directory lies at or under it.
// That holds for a plain directory path and for a package self glyph.
// A glyph-shaped ref no language of the plan can parse is compared by its spelling, read as a path,
// so a cover of a directory in that spelling still reaches it.
// Any other ref that maps to no unit neither covers nor is covered.
// A nil plan reads as the default language.
func RefCovers(plan *Plan, cover, target string) bool {
	if plan == nil {
		plan = &Plan{}
	}
	if member, ok := RefMember(plan, cover); ok {
		targetMember, targetOK := RefMember(plan, target)
		return targetOK && member == targetMember
	}

	coverScope, coverIsFile, ok := comparedScope(plan, cover)
	if !ok {
		return false
	}
	targetScope, targetIsFile, ok := comparedScope(plan, target)
	if !ok {
		return false
	}

	if coverScope == "." {
		return true
	}
	if coverIsFile {
		if targetIsFile {
			return targetScope == coverScope
		}
		_, targetFromGlyph, _ := refUnit(plan, target)
		return targetFromGlyph && targetScope == path.Dir(coverScope)
	}

	targetDir := targetScope
	if targetIsFile {
		targetDir = path.Dir(targetScope)
	}
	return targetDir == coverScope || strings.HasPrefix(targetDir, coverScope+"/")
}

// comparedScope returns the scope a cover comparison reads ref as.
// A glyph-shaped ref no language of the plan can parse is its own spelling.
// Removing it, or a directory that spelling lies in, therefore still counts as covering it.
func comparedScope(plan *Plan, ref string) (scope string, isFile bool, ok bool) {
	if UnparsedGlyph(plan, ref) {
		return path.Clean(ref), hasFileExtension(ref), true
	}
	return RefScope(plan, ref)
}

// CardCovers returns the refs a card removes or replaces: the Old side of each Rename pair and its Delete refs.
func CardCovers(card Card) []string {
	var covers []string
	for _, group := range card.TargetGroups {
		switch group.Type {
		case CardTypeDelete:
			covers = append(covers, group.Refs...)
		case CardTypeRename:
			for _, pair := range group.Pairs {
				covers = append(covers, pair.Old)
			}
		}
	}
	return covers
}

// RefMember returns the canonical glyph string of a ref that names a member.
// A glyph or `plan:` handle names a member when its body parses to a glyph that is not a self glyph.
// ok is false for any other ref.
// A nil plan reads as the default language.
func RefMember(plan *Plan, ref string) (string, bool) {
	if plan == nil {
		plan = &Plan{}
	}
	body := ref
	if b, handle := HandleBody(ref); handle {
		body = b
	}
	if _, ok := planLanguage(plan); !ok {
		return "", false
	}
	g, err := ParseRef(plan, body)
	if err != nil || g.IsSelf() {
		return "", false
	}
	return g.String(), true
}

// TargetHolds reports whether a card target holds a code location.
// member is the glyph found at the location, empty for a location inside no member.
// file is the location's repository-relative path.
// It holds when the target is member itself or a type member belongs to.
// It also holds when the target is the self glyph of member's unit (an external test unit read as its directory).
// It also holds when the target is file, written as a path or as its file self glyph.
// The member check runs one way: `pkg#T` holds `pkg#T.M`, and `pkg#T.M` does not hold `pkg#T`.
// A `plan:` handle compares as its body, and a nil plan reads as the default language.
func TargetHolds(plan *Plan, target, member, file string) bool {
	if plan == nil {
		plan = &Plan{}
	}
	body := target
	if b, handle := HandleBody(target); handle {
		body = b
	}
	if holdsFile(body, file) {
		return true
	}
	if member == "" || !plan.GlyphLanguage() {
		return false
	}
	memberGlyph, err := ParseRef(plan, member)
	targetGlyph, targetErr := ParseRef(plan, body)
	if err != nil || targetErr != nil || memberGlyph.IsSelf() {
		return false
	}
	if targetGlyph.IsSelf() {
		return targetGlyph.Unit == memberGlyph.Unit || (plan.namesGoCode(memberGlyph) && targetGlyph.Unit == GoPackageDir(memberGlyph.Unit))
	}
	if targetGlyph.Unit != memberGlyph.Unit {
		return false
	}
	targetChain := append(slices.Clone(targetGlyph.Owner), targetGlyph.Name)
	memberChain := append(slices.Clone(memberGlyph.Owner), memberGlyph.Name)
	return len(targetChain) <= len(memberChain) && slices.Equal(targetChain, memberChain[:len(targetChain)])
}

// holdsFile reports whether body, a target with any plan: handle stripped, names file.
// A self glyph names file through its path; any other body names it only as a plain path.
func holdsFile(body, file string) bool {
	if entryPath, ok := PathEntryPath(body); ok {
		return entryPath == file
	}
	return body == file
}

// targetDir maps one target ref to its directory and whether the ref names Go source.
// A Go source file names it, and so does a glyph's Go package unit; no ref does under a plan with no glyph alphabet.
// ok is false for a ref that cannot be mapped to a directory.
func targetDir(plan *Plan, raw string) (dir string, namesGo, ok bool) {
	unit, fromGlyph, ok := refUnit(plan, raw)
	if !ok || unit == "" {
		return "", false, false
	}
	if hasFileExtension(unit) {
		body := raw
		if stripped, isHandle := HandleBody(raw); isHandle {
			body = stripped
		}
		return unitDir(unit), plan.namesGoFile(body), true
	}
	return unitDir(unit), fromGlyph && plan.RefNamesGoCode(raw), true
}

// GoPackageDir maps a Go unit string to the directory its package lives in.
// The string may be a glyph's unit path or a handle's package half.
// An external test package's unit is `<dir>_test`, which has no directory of its own,
// so a last path segment ending in `_test` with no file extension loses that suffix.
// Any other unit is returned unchanged.
// It reads no disk, so a real package directory whose own name ends in `_test` maps to its sibling.
func GoPackageDir(unit string) string {
	if hasFileExtension(unit) {
		return unit
	}
	return strings.TrimSuffix(unit, "_test")
}

// GoPackageCounterpart returns ref's member glyph in the other Go package of the same directory:
// `<dir>_test` for a member of `<dir>`, and `<dir>` for a member of `<dir>_test`.
// It reports false for a ref that is not a Go member glyph or whose unit is a file.
// It reads no disk, so a real package directory whose own name ends in `_test` maps to its sibling.
func GoPackageCounterpart(plan *Plan, ref string) (string, bool) {
	parsed, err := ParseRef(plan, ref)
	if err != nil || parsed.IsSelf() || !plan.namesGoCode(parsed) || hasFileExtension(parsed.Unit) {
		return "", false
	}
	if dir := GoPackageDir(parsed.Unit); dir != parsed.Unit {
		parsed.Unit = dir
	} else {
		parsed.Unit += "_test"
	}
	return parsed.String(), true
}

// refUnit maps one ref to the unit or path spelling it names, and whether that spelling came from a glyph.
// The unit of a glyph naming a Go external test package is its package directory.
// ok is false for a ref that names no unit.
// A glyph-shaped ref no language of the plan can parse is such a ref.
// Under a language with no glyph alphabet, a code symbol is one.
func refUnit(plan *Plan, raw string) (unit string, fromGlyph, ok bool) {
	body := raw
	isHandle := false
	if b, handle := HandleBody(raw); handle {
		body = b
		isHandle = true
	}

	if _, langOK := planLanguage(plan); langOK {
		if g, err := ParseRef(plan, body); err == nil {
			unit, unitOK := g.UnitPath()
			if !unitOK {
				return "", false, false
			}
			if plan.namesGoCode(g) {
				unit = GoPackageDir(unit)
			}
			return unit, true, true
		}
	}
	if isHandle || UnparsedGlyph(plan, body) {
		return "", false, false
	}
	return body, false, true
}

// unitDir maps a non-empty unit or path spelling to its directory.
// A spelling with a file extension is a file, so its directory is the parent.
// A spelling without one is a directory itself.
func unitDir(unit string) string {
	if hasFileExtension(unit) {
		return path.Dir(path.Clean(unit))
	}
	return path.Clean(unit)
}
