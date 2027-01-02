// render.go renders heddle's file targets into a worktree's anchor directory.
// It also collects the prompt passages of a prompt target.

package heddleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// Marker opens every file heddle renders, so a later render knows the file is its own to replace or remove.
// In a skill's file it follows the frontmatter, which must open that file.
const Marker = "<!-- rendered by lym heddle: change it with lym heddle set, never by hand -->"

// DefaultBoltLockWait is how long a render waits for the Bolt write lock when its Renderer sets no wait.
const DefaultBoltLockWait = 30 * time.Second

const (
	// tempDirName is the anchor's directory where a render stages its files before renaming them onto their targets.
	tempDirName = ".heddle"
	// tempSuffix ends the name of a file inside tempDirName.
	tempSuffix = ".tmp"
	// renderLockName is the per-worktree lock file a render holds, under the scratch directory's heddle directory.
	renderLockName = "render.lock"
	// renderVerb is the command every render refusal names as the way to run it again.
	renderVerb = "lym heddle render"
)

// RenderRequest is one worktree to render.
// Anchor is the worktree's anchor directory, where the file targets render.
// The repository's own CLAUDE and AGENTS files are read there too.
// It is the worktree's root when the worktree has no anchor.
// ScratchDir is the pair's never-tracked directory.
// BoltDir is the Bolt checkout holding the store.
// Excluded lists the anchor-relative paths that the worktree's exclude list names.
// Only names the file targets to render, all of them when empty.
type RenderRequest struct {
	Anchor     string
	ScratchDir string
	BoltDir    string
	Excluded   []string
	Only       []string
}

// Report lists the files a render wrote and removed, as anchor-relative paths, and the warnings it raised.
// Unwritten lists the files of the targets that held text and were left unwritten, each with a warning.
// A directory in Unwritten stands for every file the render had for it.
type Report struct {
	Written   []string
	Removed   []string
	Unwritten []string
	Warnings  []string
}

// Renderer renders and reads the store.
// BoltLockWait is how long a read waits for the Bolt write lock, zero meaning DefaultBoltLockWait.
type Renderer struct {
	BoltLockWait time.Duration
}

// Render writes the file targets of req into its anchor from the entries of the shipped and repository layers.
// It also uses the entries derived from the agents.yaml the anchor and the Bolt checkout resolve.
// An entry whose condition does not hold for the repository at the anchor is left out.
// An entry whose condition does not read is left out with a warning.
// Two renders of one worktree serialize, and the last one's text stands whole.
// A target with no entry loses its marked file.
// A target the exclude list does not cover, or whose file lacks the marker, is left alone with a warning.
// A JSON-object target's entries merge into the keys its file already holds, so that file needs no marker.
// A shared target has no file of its own: its entries render into the files of the targets it renders into.
// The pattern-file target renders an overview and a file per background, and writes only those whose text changed.
func (r Renderer) Render(req RenderRequest) (Report, error) {
	var report Report
	lockDir := filepath.Join(req.ScratchDir, lymdirs.HeddleDirName)
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		return report, fmt.Errorf("create %s: %w", lockDir, err)
	}
	renderLock, err := lock.AcquireWriteLock(filepath.Join(lockDir, renderLockName))
	if err != nil {
		return report, err
	}
	defer func() { _ = renderLock.Release() }()

	layers, err := r.read(req.BoltDir)
	if err != nil {
		return report, err
	}
	layers.addDerived(configengine.Dirs{Anchor: req.Anchor, Board: req.BoltDir})
	entries, skipped := applicable(layers.Ordered(), trackQueryAt(req.Anchor))
	for _, warning := range append([]string{layers.OverrideWarning, layers.DerivedWarning}, skipped...) {
		if warning != "" {
			report.warn(warning)
		}
	}

	tempDir := filepath.Join(req.Anchor, tempDirName)
	blocked, err := tempDirBlocked(tempDir)
	if err != nil {
		return report, err
	}
	if blocked {
		report.warn(fmt.Sprintf("%s holds something heddle did not write, so no file is written; way forward: move or remove it, then run `%s`", tempDir, renderVerb))
	}

	for _, target := range targetTable {
		if target.Delivery != DeliveryFile || len(target.RendersInto) > 0 || (len(req.Only) > 0 && !slices.Contains(req.Only, target.Name)) {
			continue
		}
		var err error
		switch {
		case target.JSONObject:
			err = renderObjectTarget(&report, req, target, entries, blocked)
		case target.Name == PatternFileTarget:
			err = renderPatternTarget(&report, req, entries, blocked)
		default:
			err = renderTextTarget(&report, req, target, entries, blocked)
		}
		if err != nil {
			return report, err
		}
	}
	if !blocked {
		if err := removeTempDir(tempDir); err != nil {
			return report, err
		}
	}
	return report, nil
}

// warn adds a warning once.
func (r *Report) warn(text string) {
	if !slices.Contains(r.Warnings, text) {
		r.Warnings = append(r.Warnings, text)
	}
}

// leaveUnwritten notes that the anchor-relative path rel was left unwritten, with warning unless it is empty.
func (r *Report) leaveUnwritten(rel, warning string) {
	if warning != "" {
		r.warn(warning)
	}
	r.Unwritten = append(r.Unwritten, rel)
}

// renderTextTarget renders the entries aimed at the text target into its one file at req's anchor.
// It notes the outcome in report.
// A true blocked means the staging directory is blocked: the file is left unwritten, with no warning of its own.
func renderTextTarget(report *Report, req RenderRequest, target Target, entries []LayeredEntry, blocked bool) error {
	text, held, err := fileText(target, req.Anchor, entries)
	if err != nil {
		return err
	}
	if !held {
		return removeRendered(report, req.Anchor, target.File)
	}
	if warning, refused := stagingRefusal(req, target.File, blocked); refused {
		report.leaveUnwritten(target.File, warning)
		return nil
	}
	return writeMarked(report, req.Anchor, target.Name, target.File, text)
}

// stagingRefusal returns the warning that keeps what the exclude list names as listed unwritten, and whether one does.
// A blocked staging directory refuses with no warning of its own, so it is not warned of twice.
func stagingRefusal(req RenderRequest, listed string, blocked bool) (warning string, refused bool) {
	if blocked {
		return "", true
	}
	for _, needed := range []string{listed, tempDirName} {
		if !slices.Contains(req.Excluded, needed) {
			return fabricengine.ExcludeWayForward(needed), true
		}
	}
	return "", false
}

// readMarked reads the file at path and reports whether it exists and whether heddle rendered it.
func readMarked(path string) (exists, marked bool, err error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("read %s: %w", path, err)
	}
	return true, renderedByHeddle(string(content)), nil
}

// RenderedFile reports whether heddle rendered the whole file at path, so that its next render overwrites an edit of it.
// Such a file holds the marker, or is one of the Bolt checkout's rendered files beside the store.
// A file heddle only merges keys into is none, and neither is a path with no file.
func RenderedFile(path string) (bool, error) {
	exists, marked, err := readMarked(path)
	if err != nil || !exists || marked {
		return marked, err
	}
	dir, name := filepath.Split(path)
	boltFile := slices.ContainsFunc(BoltFiles(), func(file BoltFile) bool { return file.Name == name })
	return boltFile && fileExists(filepath.Join(dir, FileName)), nil
}

// removeRendered removes the file at the anchor-relative slash path rel when heddle rendered it, and notes it in report.
func removeRendered(report *Report, anchor, rel string) error {
	path := filepath.Join(anchor, filepath.FromSlash(rel))
	_, marked, err := readMarked(path)
	if err != nil || !marked {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	report.Removed = append(report.Removed, rel)
	return nil
}

// writeMarked writes text, which holds the heddle marker, to the anchor-relative slash path rel.
// It notes the outcome in report.
// A file there that heddle did not render is left untouched with a warning.
// target is the name of the target the text belongs to.
func writeMarked(report *Report, anchor, target, rel, text string) error {
	path := filepath.Join(anchor, filepath.FromSlash(rel))
	exists, marked, err := readMarked(path)
	if err != nil {
		return err
	}
	if exists && !marked {
		report.leaveUnwritten(rel, fmt.Sprintf("%s exists and was not rendered by heddle, so it is left untouched; way forward: move or remove it, then run `%s`", path, renderVerb))
		return nil
	}
	if err := writeRendered(filepath.Join(anchor, tempDirName), target, path, text); err != nil {
		return err
	}
	report.Written = append(report.Written, rel)
	return nil
}

// read loads the layers from boltDir.
// It waits for the Bolt write lock only when a store file is absent, blank or does not decode,
// since a git operation may have caught that file in mid-move.
// It never sees a half-written store save.
// A file absent or blank after the whole BoltLockWait is taken for a lasting state.
// One read cannot tell such a file from one a git operation has in mid-move at that instant.
// A read made without the lock can also see origin's heddle.json
// while a Bolt pull has not yet re-applied the local commits.
// It can also catch heddle.yaml mid-rewrite, which drops the override layer.
func (r Renderer) read(boltDir string) (Layers, error) {
	if layers, whole, err := readLayers(boltDir); err == nil && whole {
		return layers, nil
	}
	wait := r.BoltLockWait
	if wait == 0 {
		wait = DefaultBoltLockWait
	}
	lockPath, err := fabricengine.BoltLockPath(boltDir, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return Layers{}, err
	}
	boltLock, acquired, err := lock.AcquireWriteLockWithin(lockPath, wait)
	if err != nil {
		return Layers{}, err
	}
	if !acquired {
		layers, err := ReadLayers(boltDir)
		if err != nil {
			return Layers{}, fmt.Errorf("the Bolt checkout stayed locked for %s (%s) and the store did not read: %w; way forward: run `%s` again once the lock is free", wait, lock.HolderNote(lockPath), err, renderVerb)
		}
		return layers, nil
	}
	defer func() { _ = boltLock.Release() }()
	return ReadLayers(boltDir)
}

// applicableAt returns the layers' entries in render order whose condition holds for the repository at anchor.
// An entry whose condition does not read is left out and logged.
func applicableAt(layers Layers, anchor string) []LayeredEntry {
	entries, skipped := applicable(layers.Ordered(), trackQueryAt(anchor))
	for _, warning := range skipped {
		logger.Warn("heddleengine: an entry's condition did not read (non-fatal)", "anchor", anchor, "warning", warning)
	}
	return entries
}

// tempDirBlocked reports whether dir is a file, or a directory holding anything but files that end in tempSuffix.
func tempDirBlocked(dir string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", dir, err)
	}
	if !info.IsDir() {
		return true, nil
	}
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", dir, err)
	}
	for _, dirEntry := range dirEntries {
		if !dirEntry.Type().IsRegular() || !strings.HasSuffix(dirEntry.Name(), tempSuffix) {
			return true, nil
		}
	}
	return false, nil
}

// writeRendered writes text to tempDir/<name>.tmp, overwriting a leftover, and renames it onto path.
// name is the target's name, so the staged file sits directly in tempDir whatever directory path lies in.
// It creates path's directory when it is missing.
func writeRendered(tempDir, name, path, text string) error {
	for _, dir := range []string{tempDir, filepath.Dir(path)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	tempPath := filepath.Join(tempDir, name+tempSuffix)
	if err := os.WriteFile(tempPath, []byte(text), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", tempPath, err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("rename %s onto %s: %w", tempPath, path, err)
	}
	return nil
}

// removeTempDir removes the leftover files of dir that end in tempSuffix and then dir, when it exists.
func removeTempDir(dir string) error {
	dirEntries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, dirEntry := range dirEntries {
		if err := os.Remove(filepath.Join(dir, dirEntry.Name())); err != nil {
			return fmt.Errorf("remove %s: %w", filepath.Join(dir, dirEntry.Name()), err)
		}
	}
	if err := os.Remove(dir); err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}
	return nil
}

// renderedByHeddle reports whether content is a file heddle rendered:
// it opens with Marker, or with a frontmatter block and then Marker, as a skill target's file does.
func renderedByHeddle(content string) bool {
	if rest, found := strings.CutPrefix(content, frontmatterFence+"\n"); found {
		if _, body, closed := strings.Cut(rest, "\n"+frontmatterFence+"\n"); closed {
			content = strings.TrimLeft(body, "\n")
		}
	}
	return strings.HasPrefix(content, Marker)
}

// frontmatterFence opens and closes a skill file's frontmatter.
const frontmatterFence = "---"

// skillFrontmatter returns the frontmatter that opens the file of the skill target target:
// the skill's name and description, which a session's skill listing shows.
func skillFrontmatter(target Target) string {
	return strings.Join([]string{frontmatterFence, "name: " + target.Skill, "description: " + target.SkillDescription, frontmatterFence}, "\n")
}

// fileText builds the text a text target renders to at anchor from the layered entries that name it.
// It reports false when none does.
// It opens with the heddle marker, which a skill target's frontmatter precedes.
// The shipped layer's texts follow under their own heading.
// The repository's follow them, under a heading of their own only when the shipped section precedes them.
// The claude-file target imports the AGENTS.md files the anchor holds when the anchor holds no CLAUDE.md.
// The codex-file target opens with the anchor's AGENTS.md when it exists.
// It never carries the anchor's CLAUDE.md, which is written for Claude Code alone.
// An entry reaches the target when it names it, or names a shared target that renders into it.
func fileText(target Target, anchor string, entries []LayeredEntry) (text string, held bool, err error) {
	var shipped, repository []string
	for _, entry := range entries {
		if !reachesFileTarget(target.Name, entry.Targets) {
			continue
		}
		text := strings.Trim(entry.Text, "\n")
		if entry.Layer == LayerRepository {
			repository = append(repository, text)
		} else {
			shipped = append(shipped, text)
		}
	}
	sections := []struct {
		heading string
		texts   []string
	}{{shippedHeading, shipped}, {repositoryHeading, repository}}
	var texts []string
	for i, section := range sections {
		if len(section.texts) == 0 {
			continue
		}
		if i == 0 || len(texts) > 0 {
			texts = append(texts, section.heading)
		}
		texts = append(texts, section.texts...)
	}
	if len(texts) == 0 {
		return "", false, nil
	}
	parts := []string{Marker}
	if target.Skill != "" {
		parts = []string{skillFrontmatter(target), Marker}
	}
	switch target.Name {
	case claudeFileTarget:
		if !fileExists(filepath.Join(anchor, "CLAUDE.md")) && !fileExists(filepath.Join(anchor, ".claude", "CLAUDE.md")) {
			var imports []string
			for _, agents := range []string{"AGENTS.md", ".claude/AGENTS.md"} {
				if fileExists(filepath.Join(anchor, filepath.FromSlash(agents))) {
					imports = append(imports, "@"+agents)
				}
			}
			if len(imports) > 0 {
				parts = append(parts, strings.Join(imports, "\n"))
			}
		}
	case codexFileTarget:
		agents, err := os.ReadFile(filepath.Join(anchor, "AGENTS.md"))
		switch {
		case err == nil:
			parts = append(parts, strings.Trim(string(agents), "\n"))
		case !errors.Is(err, os.ErrNotExist):
			return "", false, fmt.Errorf("read AGENTS.md: %w", err)
		}
	}
	return strings.Join(append(parts, texts...), "\n\n") + "\n", true, nil
}

// fileExists reports whether path names an existing file or directory.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Show returns the text the named target renders to for the worktree anchor, from heddle's layers.
// It writes nothing.
// A prompt target gives its passages joined by blank lines, and a target with no entry gives no text.
// A JSON-object target gives the object its entries fold to, before any merge into the file.
// The pattern-file target gives its overview and then each background file, joined by blank lines.
// The entries derived from the agents.yaml the anchor and boltDir resolve are among them.
// An entry whose condition does not hold for the repository at anchor is left out.
func (r Renderer) Show(boltDir, target, anchor string) (string, error) {
	named, ok := LookupTarget(target)
	if !ok {
		return "", fmt.Errorf("unknown target %q; way forward: use one of %s", target, strings.Join(TargetNames(), ", "))
	}
	if len(named.RendersInto) > 0 {
		return "", fmt.Errorf("target %q renders into the targets %s and has no text of its own; way forward: run `lym heddle show <target>` with one of them", target, strings.Join(named.RendersInto, ", "))
	}
	layers, err := r.read(boltDir)
	if err != nil {
		return "", err
	}
	if named.JSONObject {
		layers.addDerived(configengine.Dirs{Anchor: anchor, Board: boltDir})
	}
	entries := applicableAt(layers, anchor)
	if named.Delivery == DeliveryPrompt {
		var texts []string
		for _, passage := range passagesOf(entries, "", named.Name) {
			texts = append(texts, passage.Text)
		}
		return strings.Join(texts, "\n\n"), nil
	}
	if named.JSONObject {
		folded, held, _, _ := foldObjects(named, entries)
		if !held {
			return "", nil
		}
		return encodeObject(folded)
	}
	if named.Name == PatternFileTarget {
		var texts []string
		for _, file := range patternFiles(entries) {
			texts = append(texts, file.Text)
		}
		return strings.Join(texts, "\n"), nil
	}
	text, _, err := fileText(named, anchor, entries)
	return text, err
}

// Passage is one entry's text as it reaches a session, keyed by the entry's slug.
// Engine is empty when the entry reaches the session through a shared or engine-neutral target.
// Otherwise it names the session's engine.
// Every target the entry reaches the session through is then aimed at that engine alone.
type Passage struct {
	Slug   string
	Text   string
	Engine string
}

// Passages returns the entries aimed at prompt targets that reach a session of engine in strand role role.
// The session runs in the worktree whose anchor is anchor.
// An entry whose condition does not hold for the repository there is left out.
// An empty anchor names no repository, so it leaves out every entry with a condition.
// They come in render order, and an entry aimed at several of those targets gives its passage once.
// A session no prompt target reaches gets none.
func (r Renderer) Passages(boltDir, anchor, engine, role string) ([]Passage, error) {
	targets := promptTargetsFor(engine, role)
	if len(targets) == 0 {
		return nil, nil
	}
	layers, err := r.read(boltDir)
	if err != nil {
		return nil, err
	}
	return passagesOf(applicableAt(layers, anchor), engine, targets...), nil
}

// FileEntries returns the entries that render into the file target aimed at engine at the worktree anchor anchor.
// They come in render order, and an entry whose condition does not hold for the repository there is left out.
// An empty anchor names no repository, so it leaves out every entry with a condition.
// An engine no file target is aimed at gets none.
// It writes nothing.
func (r Renderer) FileEntries(boltDir, anchor, engine string) ([]Passage, error) {
	var targets []string
	for _, target := range targetTable {
		if engine != "" && target.Delivery == DeliveryFile && target.File != "" && target.Engine == engine {
			targets = append(targets, target.Name)
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	layers, err := r.read(boltDir)
	if err != nil {
		return nil, err
	}
	return passagesOf(applicableAt(layers, anchor), engine, targets...), nil
}

// passagesOf returns the entries that reach one of targets, in the order of entries.
// An entry counts when it names one of targets or a shared target rendering into one.
// engine is the session's engine, which fills Passage.Engine for an entry whose reaching targets are all aimed at it.
func passagesOf(entries []LayeredEntry, engine string, targets ...string) []Passage {
	var passages []Passage
	for _, entry := range entries {
		if slices.ContainsFunc(targets, func(name string) bool { return reachesFileTarget(name, entry.Targets) }) {
			passages = append(passages, Passage{
				Slug:   entry.Slug,
				Text:   strings.Trim(entry.Text, "\n"),
				Engine: keyedEngine(entry.Targets, targets, engine),
			})
		}
	}
	return passages
}

// keyedEngine returns engine when every target in aimed that reaches one of reached is aimed at one engine alone,
// and the empty string when one of them is shared or engine-neutral.
func keyedEngine(aimed, reached []string, engine string) string {
	for _, name := range aimed {
		if !slices.ContainsFunc(reached, func(into string) bool { return reachesFileTarget(into, []string{name}) }) {
			continue
		}
		if target, ok := LookupTarget(name); ok && target.Engine == "" {
			return ""
		}
	}
	return engine
}
