// template.go builds hubforge's per-binary hub templates and hands them out.
// A template is a fully wired hub built once per test binary and per key:
// a shape of the closed Shapes set, or a Registration a test package declares.
// CopyHub and CopyRegistered relocate a template into a test's own temp directory.
// SharedHub returns a shape's template itself for a test that only reads it.
// The build packs every repository of the template, so a copy copies a few pack files.
// A copy runs one git process, the amend that folds the relocated binding into the board's HEAD;
// it then writes that commit into the copy's records bare with file writes in process.
// SharedHub compares the fingerprint taken at build time to catch a write to a shared template;
// a copy checks only whether such a write was already seen.

package hubforge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// TemplatePairSlug is the slug of the one pair a pair-carrying Shape's template is built with.
const TemplatePairSlug = "pair"

// templatePrefix begins the last element of every template root.
// No tb.TempDir path element carries this prefix, so no copy path has a template root as a string prefix.
const templatePrefix = "hubforge-template-"

// oneRepositoryMark ends the name of a one-repository shape, so no such shape shares a name with a two-origin one.
const oneRepositoryMark = "@one-repository"

// Shape is the hub a template is built as: the anchor ("." or "backend") plus the ordered slugs of the pairs added to it.
// OneRepository builds the hub over one origin that holds the code, the records and the board.
// `lym fabric clone --single-repo` seeds that origin from the code repository on its main branch.
type Shape struct {
	Anchor        string
	Pairs         []string
	OneRepository bool
}

// name is the fixture name failures cite: the anchor, a plus sign and the comma-joined pair slugs.
// A one-repository shape's name ends in a mark.
func (s Shape) name() string {
	name := s.Anchor + "+" + strings.Join(s.Pairs, ",")
	if s.OneRepository {
		name += oneRepositoryMark
	}
	return name
}

// Shapes returns the closed set of shapes CopyHub and SharedHub accept:
// the "." and "backend" anchors, each with no pair and with the one pair TemplatePairSlug, all two-origin.
func Shapes() []Shape {
	var shapes []Shape
	for _, anchor := range []string{".", "backend"} {
		shapes = append(shapes, Shape{Anchor: anchor}, Shape{Anchor: anchor, Pairs: []string{TemplatePairSlug}})
	}
	return shapes
}

// Registration is a hub template a test package declares once, as a package-level value, and copies with CopyRegistered.
// Its template is the Base shape's hub with Build run on it, built on first use and once per test binary.
// It holds a start state the closed shape set cannot: commits, pushes and pairs under fixed slugs.
// A registration is identified by its address, and its Key is unique among the binary's registrations and shape names.
type Registration struct {
	// Key names the template in every failure about it.
	Key string
	// Base is the anchor, the ordered pair slugs and the hub kind the hub is built with before Build runs.
	Base Shape
	// Build brings the template's hub to its start state; a nil Build leaves the base hub as it is.
	// It captures no per-call data: a test derives the paths it needs from its copy's Hub,
	// and a start state that varies takes a registration of its own.
	// Its testing.TB fails the build on Cleanup, Setenv, TempDir, Chdir, ArtifactDir or a skip,
	// so no template state is tied to the first caller's lifetime or reaches a path outside the template.
	// It makes no process-wide change the TB cannot see, since every later copy or test in the binary would inherit it:
	// no os.Setenv, os.MkdirTemp, global git config, package-global seam setter or once-only registration.
	// It also reaches no code whose result such a registration changes, such as a Bolt replay.
	// It pushes every commit it makes on the board, and pushes nothing else to the board's upstream:
	// the build fails when the board's HEAD is not the tip of the board's upstream in the records bare.
	Build func(tb testing.TB, h *Hub)
}

// shapeRegistrations holds the registration each shape of Shapes is built through, keyed by the shape's name.
var shapeRegistrations = func() map[string]*Registration {
	registrations := map[string]*Registration{}
	for _, shape := range Shapes() {
		registrations[shape.name()] = &Registration{Key: shape.name(), Base: shape}
	}
	return registrations
}()

// shapeRegistration returns shape's registration.
// A shape outside Shapes fails tb with a message that points at NewHub and Registration.
func shapeRegistration(tb testing.TB, shape Shape) *Registration {
	tb.Helper()

	registration, ok := shapeRegistrations[shape.name()]
	if !ok {
		tb.Fatalf("hubforge: shape %q is outside Shapes(); build such a hub with NewHub or a Registration", shape.name())
	}
	return registration
}

// hubTemplate is one built template: the root that holds the bares and the hub, and the Hub built there.
// primeCwd is the directory the Hub's Location resolves from, and fingerprint is the digest of the tree at build time.
// boardRefs names the refs a copy writes the board's folded HEAD to.
// poisoned is set once a write to the shared tree is seen.
type hubTemplate struct {
	name        string
	root        string
	hub         *Hub
	primeCwd    string
	fingerprint string
	boardRefs   boardRefs
	poisoned    atomic.Bool
}

// boardRefs holds the full names of the three refs that carry the board's HEAD commit.
// branch is the board's local branch ref.
// upstream is the ref the board's branch merges from, in the records bare.
// tracking is the board's remote-tracking ref for upstream.
type boardRefs struct {
	branch   string
	upstream string
	tracking string
}

// templateSlot is the cache entry of one key: the registration that owns the key and the template built for it.
// mu serialises the key's build, so templates of different keys build at once.
// failed is set once the build failed, so no later caller rebuilds it.
type templateSlot struct {
	registration *Registration
	mu           sync.Mutex
	template     *hubTemplate
	failed       bool
}

// templateSlots holds one slot per key; templateSlotsMu guards the map only, never a build.
var (
	templateSlots   = map[string]*templateSlot{}
	templateSlotsMu sync.Mutex
)

// slotFor returns registration's slot, adding it on first use.
// It fails tb, naming the key, when another registration already holds the key.
func slotFor(tb testing.TB, registration *Registration) *templateSlot {
	tb.Helper()

	templateSlotsMu.Lock()
	slot, ok := templateSlots[registration.Key]
	if !ok {
		slot = &templateSlot{registration: registration}
		templateSlots[registration.Key] = slot
	}
	templateSlotsMu.Unlock()

	if slot.registration != registration {
		tb.Fatalf("hubforge: two different registrations share the key %q; give each its own key", registration.Key)
	}
	return slot
}

// templateFor returns registration's template.
// It builds the template on first use, in a directory that lives as long as the test binary.
// The caller whose build fails fails with the build's error, naming the key.
// Every later caller fails naming the key, and the template is not built again.
func templateFor(tb testing.TB, registration *Registration) *hubTemplate {
	tb.Helper()

	slot := slotFor(tb, registration)
	slot.mu.Lock()
	defer slot.mu.Unlock()

	if slot.template != nil {
		return slot.template
	}
	if slot.failed {
		tb.Fatalf("hubforge: template %q failed to build for an earlier caller, whose failure holds the build's error; it is not built again", registration.Key)
	}

	template, failures := buildTemplate(tb, registration)
	if len(failures) > 0 {
		slot.failed = true
		tb.Fatalf("hubforge: template %q failed to build: %s", registration.Key, strings.Join(failures, "; "))
	}
	slot.template = template
	return template
}

// buildTemplate builds registration's template on a goroutine of its own, under a templateBuildTB over tb.
// It returns the template, or the failures the build recorded.
func buildTemplate(tb testing.TB, registration *Registration) (*hubTemplate, []string) {
	buildTB := &templateBuildTB{TB: tb}
	var template *hubTemplate
	done := make(chan struct{})
	go func() {
		defer close(done)
		template = buildTemplateIn(buildTB, registration)
	}()
	<-done
	return template, buildTB.recordedFailures()
}

// buildTemplateIn builds registration's template in its own lymtemp root, never from a copy of another template.
// It copies the bares, clones the hub, adds the base shape's pairs and runs Build.
// A one-repository base copies the code bare alone, as the one origin, and seeds the hub's records and board into it.
// It then checks the board against its upstream tip, packs every repository and takes the fingerprint.
func buildTemplateIn(tb testing.TB, registration *Registration) *hubTemplate {
	tb.Helper()

	defer markFixtureBuild()()

	root, err := lymtemp.MkdirTemp(templatePrefix + "*")
	if err != nil {
		tb.Fatalf("mkdir: %v", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		tb.Fatalf("resolve root: %v", err)
	}

	oneRepository := registration.Base.OneRepository
	container := filepath.Join(root, "container")
	var hub *Hub
	var primeCwd string
	templateWarp, templateWeft := buildBareTemplate()
	if oneRepository {
		origin := filepath.Join(root, "bares", "origin")
		if err := copyDirRecursive(templateWarp, origin); err != nil {
			tb.Fatalf("copy the origin: %v", err)
		}
		if err := os.Mkdir(container, 0o755); err != nil {
			tb.Fatalf("mkdir container: %v", err)
		}
		hub, primeCwd = cloneHub(tb, registration.Base.Anchor, origin, origin, container, true)
	} else {
		warpBare := filepath.Join(root, "bares", "warp-bare")
		weftBare := filepath.Join(root, "bares", "weft-bare")
		if err := copyDirRecursive(templateWarp, warpBare); err != nil {
			tb.Fatalf("copy warp bare: %v", err)
		}
		if err := copyDirRecursive(templateWeft, weftBare); err != nil {
			tb.Fatalf("copy weft bare: %v", err)
		}
		if err := os.Mkdir(container, 0o755); err != nil {
			tb.Fatalf("mkdir container: %v", err)
		}
		hub, primeCwd = cloneHub(tb, registration.Base.Anchor, warpBare, weftBare, container, false)
	}
	for _, slug := range registration.Base.Pairs {
		AddPair(tb, hub, slug)
	}
	if registration.Build != nil {
		registration.Build(tb, hub)
	}
	refs := requireBoardAtUpstreamTip(tb, hub, oneRepository)
	packRepositories(tb, root)

	built, err := fingerprint(root)
	if err != nil {
		tb.Fatalf("fingerprint: %v", err)
	}
	return &hubTemplate{name: registration.Key, root: root, hub: hub, primeCwd: primeCwd, fingerprint: built, boardRefs: refs}
}

// requireBoardAtUpstreamTip fails tb unless the board's HEAD is the tip of the board's upstream in the records bare.
// The tip is read from the bare, never from the board's tracking ref,
// so a commit pushed into the bare from elsewhere counts.
// A copy folds its relocated binding into the board's HEAD and overwrites the upstream ref with that commit.
// That would drop any commit the bare holds beyond that HEAD.
// It returns the refs that commit is written to.
// A two-origin board's upstream is its branch under refs/heads/.
// A one-repository board's upstream is the ref its branch merges from, outside refs/heads/,
// and the copy never touches origin's code branch.
// The tracking ref is the one the board's @{upstream} names, which origin's fetch refspec maps from the upstream.
func requireBoardAtUpstreamTip(tb testing.TB, h *Hub, oneRepository bool) boardRefs {
	tb.Helper()

	board := h.BoardDir()
	branch := gitkit.CurrentBranch(tb, board)
	head := gitkit.RevParse(tb, board, "HEAD")
	upstream := "refs/heads/" + branch
	if oneRepository {
		upstream = gitkit.Git(tb, board, "config", "--get", "branch."+branch+".merge")
	}
	tip := gitkit.RevParse(tb, h.RecordsBare, upstream)
	if head != tip {
		tb.Fatalf("the board's HEAD %s is not the tip %s of %s in the records bare; push every board commit, and push nothing else to it", head, tip, upstream)
	}
	tracking := gitkit.Git(tb, board, "rev-parse", "--symbolic-full-name", "@{upstream}")
	return boardRefs{branch: "refs/heads/" + branch, upstream: upstream, tracking: tracking}
}

// packRepositories packs every repository under root, so it holds no loose object and no loose branch ref.
// A copy then copies a few pack files in place of the loose objects.
// No pack and no packed-refs file names a template path, so relocation rewrites neither.
// Unreachable objects go into a cruft pack: a repack of the reachable ones alone would leave them loose.
func packRepositories(tb testing.TB, root string) {
	tb.Helper()

	gitDirs, err := gitDirsUnder(root)
	if err != nil {
		tb.Fatalf("find the template's repositories: %v", err)
	}
	for _, gitDir := range gitDirs {
		gitkit.Git(tb, gitDir, "repack", "-d", "--cruft", "--quiet")
		gitkit.Git(tb, gitDir, "pack-refs", "--all")
	}
}

// gitDirsUnder returns every git directory under root, bare or not:
// a directory holding a HEAD file and an objects directory.
// It follows no link and does not descend into a git directory it found.
func gitDirsUnder(root string) ([]string, error) {
	var gitDirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		head, headErr := os.Stat(filepath.Join(path, "HEAD"))
		objects, objectsErr := os.Stat(filepath.Join(path, "objects"))
		if headErr != nil || objectsErr != nil || !head.Mode().IsRegular() || !objects.IsDir() {
			return nil
		}
		gitDirs = append(gitDirs, path)
		return filepath.SkipDir
	})
	return gitDirs, err
}

// templateBuildTB is the testing.TB a template build runs under, on a goroutine of its own.
// A failure is recorded instead of reported, and a fatal one ends the build's goroutine.
// A call that would tie template state to the calling test, or reach a path outside the template root, fails the build:
// Cleanup, Setenv, TempDir, Chdir, ArtifactDir and every skip.
// Logging and every other call reach the calling test.
type templateBuildTB struct {
	testing.TB
	mu       sync.Mutex
	failures []string
}

func (b *templateBuildTB) Helper() {}

func (b *templateBuildTB) Error(args ...any) {
	b.record(fmt.Sprint(args...))
}

func (b *templateBuildTB) Errorf(format string, args ...any) {
	b.record(fmt.Sprintf(format, args...))
}

func (b *templateBuildTB) Fail() {
	b.record("the build marked itself failed")
}

func (b *templateBuildTB) FailNow() {
	b.Fail()
	runtime.Goexit()
}

func (b *templateBuildTB) Fatal(args ...any) {
	b.Error(args...)
	runtime.Goexit()
}

func (b *templateBuildTB) Fatalf(format string, args ...any) {
	b.Errorf(format, args...)
	runtime.Goexit()
}

func (b *templateBuildTB) Failed() bool {
	return len(b.recordedFailures()) > 0
}

func (b *templateBuildTB) Skip(...any) {
	b.refuse("Skip")
}

func (b *templateBuildTB) Skipf(string, ...any) {
	b.refuse("Skipf")
}

func (b *templateBuildTB) SkipNow() {
	b.refuse("SkipNow")
}

func (b *templateBuildTB) Cleanup(func()) {
	b.refuse("Cleanup")
}

func (b *templateBuildTB) Setenv(string, string) {
	b.refuse("Setenv")
}

func (b *templateBuildTB) TempDir() string {
	b.refuse("TempDir")
	return ""
}

func (b *templateBuildTB) Chdir(string) {
	b.refuse("Chdir")
}

func (b *templateBuildTB) ArtifactDir() string {
	b.refuse("ArtifactDir")
	return ""
}

// refuse fails the build for a call no template build may make.
func (b *templateBuildTB) refuse(call string) {
	b.Fatalf("a template build may not call testing.TB's %s: its result would outlive the build or leave the template root", call)
}

// record adds one failure.
func (b *templateBuildTB) record(failure string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = append(b.failures, failure)
}

// recordedFailures returns the failures recorded so far.
func (b *templateBuildTB) recordedFailures() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.failures...)
}

// requireUnpoisoned fails tb, naming the fixture, when an earlier write poisoned the template.
func (template *hubTemplate) requireUnpoisoned(tb testing.TB) {
	tb.Helper()

	if template.poisoned.Load() {
		tb.Fatalf("hubforge: fixture %q was written to by an earlier test and is poisoned; take CopyHub or CopyRegistered in the test that writes", template.name)
	}
}

// requireIntact fails tb, naming the fixture, when an earlier write poisoned the template.
// It also fails, and poisons the template, when the tree no longer matches the build-time fingerprint.
func (template *hubTemplate) requireIntact(tb testing.TB) {
	tb.Helper()

	template.requireUnpoisoned(tb)
	current, err := fingerprint(template.root)
	if err != nil {
		tb.Fatalf("hubforge: fixture %q: fingerprint: %v", template.name, err)
	}
	if current != template.fingerprint {
		template.poisoned.Store(true)
		tb.Fatalf("hubforge: fixture %q changed since it was built; a test wrote to the shared hub, so every user of this fixture is suspect", template.name)
	}
}

// CopyHub returns a hub of shape that the test owns.
// It is the shape's template relocated into tb's temp directory, with every path inside it rewritten to the copy's.
// Every checkout of the copy is clean against its HEAD and upstream, as a fresh hub's is.
// A write to the copy touches nothing shared.
// It fails tb, naming the fixture, when the template failed to build or is poisoned.
// It takes no fingerprint, so a write to the shared template is caught only once its SharedHub test ends.
func CopyHub(tb testing.TB, shape Shape) *Hub {
	tb.Helper()

	return copyTemplate(tb, templateFor(tb, shapeRegistration(tb, shape)))
}

// CopyRegistered returns a hub that the test owns, holding the commits, pushes and pairs of registration's build.
// It is the registration's template relocated into tb's temp directory.
// Every path inside it is rewritten to the copy's.
// The board's binding is folded into its HEAD.
// Every checkout of the copy is clean against its HEAD and upstream.
// A write to the copy touches nothing shared.
// It fails tb, naming the key, when the template failed to build, for this caller or an earlier one.
// It also fails when another registration holds the key.
// It also fails when the template is poisoned.
func CopyRegistered(tb testing.TB, registration *Registration) *Hub {
	tb.Helper()

	return copyTemplate(tb, templateFor(tb, registration))
}

// copyTemplate relocates template into tb's temp directory and returns the copy's Hub.
// It fails tb, naming the fixture, when the template is poisoned.
func copyTemplate(tb testing.TB, template *hubTemplate) *Hub {
	tb.Helper()
	InstallRequiredSeams()

	template.requireUnpoisoned(tb)

	root, err := filepath.EvalSymlinks(tb.TempDir())
	if err != nil {
		tb.Fatalf("hubforge: copy of %q: resolve temp dir: %v", template.name, err)
	}
	if err := relocateHub(template.root, root); err != nil {
		tb.Fatalf("hubforge: copy of %q: %v", template.name, err)
	}
	hub := hubAt(tb, template, root)
	foldRelocatedBinding(tb, fabriclayout.BoltDir(hub.Path), hub.RecordsBare, template.boardRefs)
	return hub
}

// foldRelocatedBinding amends the board's HEAD commit to fold in the relocated `.lym-warp` binding.
// It then writes that commit into the copy's own records bare with no git process, as a push would leave both.
// The relocation rewrites the binding's working-tree file.
// The committed blob, compressed in the object store, still names the template's warp bare.
// The result leaves the board clean against its HEAD and upstream, and keeps its history as long as the template's.
// The amend names the binding file, so it stages the file itself.
// It requires a template packed at build time, so every loose object and the board's loose branch ref are the amend's.
// Git writes the reflog entries of HEAD and the branch for the amend.
func foldRelocatedBinding(tb testing.TB, boardDir, recordsBare string, refs boardRefs) {
	tb.Helper()

	gitkit.Git(tb, boardDir, "commit", "--amend", "--no-edit", "--quiet", "--", fabriclayout.WarpBindingFileName)
	if err := publishAmendedHead(boardDir, recordsBare, refs); err != nil {
		tb.Fatalf("hubforge: publish the amended board commit: %v", err)
	}
}

// publishAmendedHead copies the board's loose objects byte for byte into recordsBare's object store.
// It then points refs.upstream in recordsBare and refs.tracking in the board's common git dir at the board's HEAD commit.
// The tracking ref's reflog gains the entry a push writes, which a reader of pushed history goes by.
// The objects land before the refs, so no ref names a commit its store lacks.
// The HEAD commit is read from the board's loose branch ref file.
func publishAmendedHead(boardDir, recordsBare string, refs boardRefs) error {
	geometry, err := dotgit.Read(boardDir)
	if err != nil {
		return err
	}
	branchRef, err := os.ReadFile(filepath.Join(geometry.CommonDir, filepath.FromSlash(refs.branch)))
	if err != nil {
		return fmt.Errorf("read the board's loose branch ref: %w", err)
	}
	head := strings.TrimSpace(string(branchRef))

	if err := copyLooseObjects(filepath.Join(geometry.CommonDir, "objects"), filepath.Join(recordsBare, "objects")); err != nil {
		return err
	}
	content := []byte(head + "\n")
	if err := writeFileAtomically(filepath.Join(recordsBare, filepath.FromSlash(refs.upstream)), content, 0o644); err != nil {
		return err
	}
	if err := writeFileAtomically(filepath.Join(geometry.CommonDir, filepath.FromSlash(refs.tracking)), content, 0o644); err != nil {
		return err
	}
	return appendPushReflogEntry(geometry.CommonDir, refs.tracking, head)
}

// appendPushReflogEntry appends to ref's reflog in the git dir commonDir the entry a push moving ref to head writes.
// The entry's old value is the newest entry's new value, and its identity is the newest entry's.
// It fails when ref has no reflog entry to take them from.
func appendPushReflogEntry(commonDir, ref, head string) error {
	logPath := filepath.Join(commonDir, "logs", filepath.FromSlash(ref))
	data, err := os.ReadFile(logPath)
	if err != nil {
		return fmt.Errorf("read the reflog of %s: %w", ref, err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	newest, _, _ := strings.Cut(lines[len(lines)-1], "\t")
	// An entry reads `<old> <new> <name> <<email>> <seconds> <zone>` before its tab.
	fields := strings.Fields(newest)
	if len(fields) < 5 {
		return fmt.Errorf("the newest reflog entry of %s is malformed: %q", ref, newest)
	}
	identity := strings.Join(fields[2:len(fields)-2], " ")
	entry := fmt.Sprintf("%s %s %s %d +0000\t%s\n", fields[1], head, identity, time.Now().Unix(), gitrepo.PushReflogSubject)
	log, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open the reflog of %s: %w", ref, err)
	}
	_, writeErr := log.WriteString(entry)
	if err := errors.Join(writeErr, log.Close()); err != nil {
		return fmt.Errorf("append to the reflog of %s: %w", ref, err)
	}
	return nil
}

// copyLooseObjects copies every loose object file of the object store src into the object store dst, byte for byte.
// An object dst already holds is skipped.
// The pack and info directories are not loose objects and stay out.
func copyLooseObjects(src, dst string) error {
	fanouts, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, fanout := range fanouts {
		if !fanout.IsDir() || len(fanout.Name()) != 2 {
			continue
		}
		objects, err := os.ReadDir(filepath.Join(src, fanout.Name()))
		if err != nil {
			return err
		}
		for _, object := range objects {
			target := filepath.Join(dst, fanout.Name(), object.Name())
			if _, err := os.Stat(target); err == nil {
				continue
			}
			data, err := os.ReadFile(filepath.Join(src, fanout.Name(), object.Name()))
			if err != nil {
				return err
			}
			if err := writeFileAtomically(target, data, 0o444); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeFileAtomically writes data to path through a temporary file in the same directory and a rename.
// It creates the directory as needed, and a reader sees the old file or the whole new one.
func writeFileAtomically(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "tmp_write_*")
	if err != nil {
		return err
	}
	_, writeErr := temp.Write(data)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr, os.Chmod(temp.Name(), perm)); err != nil {
		_ = os.Remove(temp.Name())
		return err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		_ = os.Remove(temp.Name())
		return err
	}
	return nil
}

// SharedHub returns the template's own hub for a test that only reads it:
// a file read, a link read or an in-process go-git read.
// Any other access is a write.
// The test's cleanup then fails naming the fixture and poisons the template.
// The error says the blame may land on a parallel sharer.
// It fails tb, naming the fixture, when the template is poisoned or its tree changed since it was built.
func SharedHub(tb testing.TB, shape Shape) *Hub {
	tb.Helper()

	template := templateFor(tb, shapeRegistration(tb, shape))
	template.requireIntact(tb)

	tb.Cleanup(func() {
		current, err := fingerprint(template.root)
		if err != nil {
			tb.Errorf("hubforge: fixture %q: fingerprint after the test: %v", template.name, err)
			return
		}
		if current != template.fingerprint {
			template.poisoned.Store(true)
			tb.Errorf("hubforge: shared fixture %q was written to; the blame may land on a parallel sharer, and the fixture is poisoned for the rest of the binary", template.name)
		}
	})
	return template.hub
}

// hubAt builds the Hub for template relocated to root, rebasing every path of the template's own Hub.
// It also registers the junction teardown for the Hub's path.
func hubAt(tb testing.TB, template *hubTemplate, root string) *Hub {
	tb.Helper()

	rebase := func(path string) string {
		rel, err := filepath.Rel(template.root, path)
		if err != nil {
			tb.Fatalf("hubAt: %s is outside the template root %s: %v", path, template.root, err)
		}
		return filepath.Join(root, rel)
	}

	loc, err := lymcwd.Resolve(rebase(template.primeCwd))
	if err != nil {
		tb.Fatalf("hubAt: lymcwd.Resolve(%s): %v", rebase(template.primeCwd), err)
	}

	RegisterTeardown(tb, rebase(template.hub.Path))

	return &Hub{
		Path:        rebase(template.hub.Path),
		Anchor:      template.hub.Anchor,
		Location:    loc,
		Topology:    fabricengine.NewTopology(fabricengine.Config{}),
		CodeBare:    rebase(template.hub.CodeBare),
		RecordsBare: rebase(template.hub.RecordsBare),
		WeftBase:    rebase(template.hub.WeftBase),
		Container:   rebase(template.hub.Container),
		Mutations:   template.hub.Mutations,
	}
}

// relocateHub copies the tree at src into the existing, empty dst and rewrites it to stand at dst.
// Regular files are copied without following links.
// The src path, in both separator spellings, is replaced by dst in every text file.
// Each link is recreated, after the files so a junction's target exists, with its target rewritten the same way.
// It fails when any file or link of the copy still names src.
func relocateHub(src, dst string) error {
	replacer := pathReplacer(src, dst)

	type link struct{ path, target string }
	var links []link

	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		copyPath := filepath.Join(dst, rel)

		isLink, err := fslink.IsLink(path)
		if err != nil {
			return err
		}
		if isLink {
			target, err := fslink.RawTarget(path)
			if err != nil {
				return err
			}
			links = append(links, link{path: copyPath, target: replacer.Replace(target)})
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(copyPath, info.Mode().Perm()|0o700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is neither a regular file, a directory nor a link", path)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(data, []byte{0}) {
			data = []byte(replacer.Replace(string(data)))
		}
		if err := os.WriteFile(copyPath, data, info.Mode().Perm()); err != nil {
			return err
		}
		return os.Chmod(copyPath, info.Mode().Perm())
	})
	if err != nil {
		return fmt.Errorf("relocate %s to %s: %w", src, dst, err)
	}

	for _, l := range links {
		if err := fslink.CreateDirLink(l.path, l.target); err != nil {
			return fmt.Errorf("relocate %s to %s: %w", src, dst, err)
		}
	}

	stale, err := findRootReference(dst, src)
	if err != nil {
		return fmt.Errorf("verify relocation of %s to %s: %w", src, dst, err)
	}
	if stale != "" {
		return fmt.Errorf("relocation of %s to %s left %s naming the template root", src, dst, stale)
	}
	return nil
}

// pathReplacer rewrites src to dst in both separator spellings.
func pathReplacer(src, dst string) *strings.Replacer {
	pairs := []string{src, dst}
	if filepath.ToSlash(src) != src {
		pairs = append(pairs, filepath.ToSlash(src), filepath.ToSlash(dst))
	}
	return strings.NewReplacer(pairs...)
}

// findRootReference returns the first file or link under dir whose content or link target names root.
// It matches root in either separator spelling, and returns "" when none does.
func findRootReference(dir, root string) (string, error) {
	needles := [][]byte{[]byte(root)}
	if filepath.ToSlash(root) != root {
		needles = append(needles, []byte(filepath.ToSlash(root)))
	}
	names := func(data []byte) bool {
		for _, needle := range needles {
			if bytes.Contains(data, needle) {
				return true
			}
		}
		return false
	}

	found := ""
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		isLink, err := fslink.IsLink(path)
		if err != nil {
			return err
		}
		if isLink {
			target, err := fslink.RawTarget(path)
			if err != nil {
				return err
			}
			if names([]byte(target)) {
				found = path
				return filepath.SkipAll
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if names(data) {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

// fingerprint returns a digest of the sorted entries of every regular file under root.
// Each entry holds the file's relative path, size and modification time.
// A link is not followed and not listed.
func fingerprint(root string) (string, error) {
	var entries []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entries = append(entries, fmt.Sprintf("%s\x00%d\x00%d", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		return "", err
	}

	sort.Strings(entries)
	sum := sha256.Sum256([]byte(strings.Join(entries, "\n")))
	return hex.EncodeToString(sum[:]), nil
}
