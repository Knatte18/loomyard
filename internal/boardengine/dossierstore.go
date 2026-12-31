// dossierstore.go holds the links from entries to the dossiers they came from, and the stored reports of those dossiers.
// It closes a dossier once a task or a project names it, and moves the waits on the dossier onto that work.

package boardengine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// DossiersKey is the board.json and upsert payload key of Task.Dossiers.
const DossiersKey = "dossiers"

const (
	// dossierStoreDirName is the directory beside board.json that holds the report of each dossier an entry names.
	dossierStoreDirName = "dossier"
	// dossierReportSuffix ends the file name of a stored report, after the dossier's slug.
	dossierReportSuffix = ".md"
)

// DossierReportRel returns the path of the stored report of the dossier slug.
// The path is slash-separated and relative to the board checkout's root.
func DossierReportRel(slug string) string {
	return dossierStoreDirName + "/" + slug + dossierReportSuffix
}

// dossierReportSlug returns the slug of the dossier whose stored report path is, and reports whether path is one:
// `dossier/<slug>.md` with no deeper segment, slash-separated and relative to the Bolt root.
func dossierReportSlug(path string) (string, bool) {
	name, inStore := strings.CutPrefix(path, dossierStoreDirName+"/")
	slug, isReport := strings.CutSuffix(name, dossierReportSuffix)
	return slug, inStore && isReport && slug != "" && !strings.Contains(slug, "/")
}

// DossierReport returns the whole report of the dossier slug, and whether the board or its store holds one.
// An open dossier's report is its body as it stands.
// A done dossier, or one that has left the board, has the report stored when an entry last named it open.
// It takes no lock.
func (b *Board) DossierReport(slug string) ([]byte, bool, error) {
	if err := ValidateStoredSlug(slug); err != nil {
		return nil, false, err
	}
	entry, _, err := b.GetTask(slug)
	if err != nil {
		return nil, false, err
	}
	onBoard := IsDossier(entry.Kind, entry.Labels)
	if onBoard && !isDone(entry) {
		return []byte(entry.Body), true, nil
	}
	stored, err := b.storedDossierReport(slug)
	if err != nil {
		return nil, false, err
	}
	if stored == nil && onBoard {
		stored = []byte(entry.Body)
	}
	return stored, stored != nil, nil
}

// storedDossierReport returns the stored report of the dossier slug, nil when none is stored.
func (b *Board) storedDossierReport(slug string) ([]byte, error) {
	report, err := os.ReadFile(filepath.Join(b.boardPath, DossierReportRel(slug)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the stored report of dossier %q: %w", slug, err)
	}
	return report, nil
}

// normalizeDossiers returns dossiers, the dossier slugs the entry slug names, trimmed and each once, nil for none.
// Each must be a slug a stored entry may have, and none the entry's own.
func normalizeDossiers(slug string, dossiers []string) ([]string, error) {
	var named []string
	for _, dossier := range dossiers {
		dossier = strings.TrimSpace(dossier)
		if dossier == "" || dossier == slug {
			return nil, fmt.Errorf("entry %q has %q in %s, which holds the slugs of other entries, the dossiers it came from: drop it",
				slug, dossier, DossiersKey)
		}
		if err := ValidateStoredSlug(dossier); err != nil {
			return nil, fmt.Errorf("entry %q names a dossier in %s: %w", slug, DossiersKey, err)
		}
		if !slices.Contains(named, dossier) {
			named = append(named, dossier)
		}
	}
	return named, nil
}

// checkDossierLinks refuses a write that newly names a dossier neither the board nor the store of reports holds.
// It also refuses one that gives a new or renamed entry the slug of a stored report,
// or that renames the dossier of one while an entry names it.
// loaded holds the entries before the write, under any rename the write made, and after those it leaves.
// renamedFrom and renamedTo are the slugs of a rename, empty for none.
func (b *Board) checkDossierLinks(loaded, after []Task, renamedFrom, renamedTo string) error {
	if renamedFrom != "" {
		report, err := b.storedDossierReport(renamedFrom)
		if err != nil {
			return err
		}
		if report != nil && slices.Contains(namedDossiers(after), renamedFrom) {
			return fmt.Errorf("dossier %q cannot be renamed, since its report is stored under its slug and entries name it; "+
				"way forward: keep the slug, and change the title with `lym board upsert`", renamedFrom)
		}
	}
	before, now := tasksBySlug(loaded), tasksBySlug(after)
	for _, task := range after {
		if _, existed := before[task.Slug]; !existed || task.Slug == renamedTo {
			report, err := b.storedDossierReport(task.Slug)
			if err != nil {
				return err
			}
			if report != nil {
				return fmt.Errorf("entry %q cannot take this slug, since the report of a dossier of that slug is stored; way forward: choose another slug", task.Slug)
			}
		}
		for _, slug := range task.Dossiers {
			if slices.Contains(before[task.Slug].Dossiers, slug) {
				continue
			}
			named, held := now[slug]
			if !held {
				named = before[slug]
			}
			if IsDossier(named.Kind, named.Labels) {
				continue
			}
			report, err := b.storedDossierReport(slug)
			if err != nil {
				return err
			}
			if report == nil {
				return fmt.Errorf("entry %q names %q in %s, and no dossier of that slug is on the board or has a stored report; "+
					"way forward: name the dossier by its slug, which `lym board list --label %s` shows", task.Slug, slug, DossiersKey, DossierType)
			}
		}
	}
	return nil
}

// settleDossiers marks done each open dossier a task or a project of store names.
// It moves the waits on such a dossier onto that work.
// It returns the reports the board must store, by dossier slug:
// that of each named dossier the write finds open or removes, and of each with none stored.
// loaded holds the entries before the write, under any rename the write made.
func (b *Board) settleDossiers(loaded []Task, store *Store) (map[string]string, error) {
	before := tasksBySlug(loaded)
	reports := map[string]string{}
	for _, slug := range namedDossiers(store.tasks) {
		dossier, held := store.GetTask(slug)
		if !held {
			dossier = before[slug]
		}
		if !IsDossier(dossier.Kind, dossier.Labels) {
			continue
		}
		stored, err := b.storedDossierReport(slug)
		if err != nil {
			return nil, err
		}
		if stored == nil || (!isDone(dossier) && string(stored) != dossier.Body) {
			reports[slug] = dossier.Body
		}
		work := dossierWork(store.tasks, slug)
		if !held || isDone(dossier) || len(work) == 0 {
			continue
		}
		if err := store.closeDossier(slug, work); err != nil {
			return nil, err
		}
	}
	return reports, nil
}

// namedDossiers returns, sorted, each dossier slug an entry of tasks names.
func namedDossiers(tasks []Task) []string {
	var named []string
	for _, task := range tasks {
		named = append(named, task.Dossiers...)
	}
	slices.Sort(named)
	return slices.Compact(named)
}

// dossierWork returns the tasks and projects of tasks that name the dossier slug, done ones included.
func dossierWork(tasks []Task, slug string) []Task {
	var work []Task
	for _, task := range tasks {
		if (task.Kind == KindTask || task.Kind == KindProject) && slices.Contains(task.Dossiers, slug) {
			work = append(work, task)
		}
	}
	return work
}

// closeDossier marks the dossier slug done and moves each open entry's wait on it onto work, the entries it led to.
// An entry a run holds and a running action keep the wait.
// A moved wait must close no cycle and name no isolated entry,
// and an action's wait must not move inside an open beam.
func (s *Store) closeDossier(slug string, work []Task) error {
	index, _ := s.index(slug)
	done := StatusDone
	s.tasks[index].Status = &done
	bySlug := tasksBySlug(s.tasks)
	for i, waiter := range s.tasks {
		if !slices.Contains(waiter.DependsOn, slug) || isDone(waiter) || RunHolds(waiter) || isRunningAction(waiter) {
			continue
		}
		moved := waiter
		moved.DependsOn = orEmpty(repointedDependencies(waiter.DependsOn, slug, dossierSuccessors(bySlug, waiter, slug, work)))
		err := s.validateWrite(s.tasks, moved)
		if err == nil && waiter.Kind == KindAction {
			err = actionWrite{after: bySlug}.checkAddedWaits(waiter.DependsOn, moved)
		}
		if err != nil {
			return fmt.Errorf("entry %q waits on dossier %q, and that wait cannot move onto the work that names the dossier: %w; "+
				"way forward: take the dossier out of the depends_on of %q with `lym board set-deps`, then write again", waiter.Slug, slug, err, waiter.Slug)
		}
		s.tasks[i] = moved
	}
	return nil
}

// dossierSuccessors returns the slugs waiter waits on in place of the dossier slug:
// the open entries of work, bar a project waiter stands under.
// It leaves out a member of another project among those, since waiting on that project covers it.
// It returns none for a waiter that names the dossier itself, and for a raddle task, which takes no new wait.
func dossierSuccessors(bySlug map[string]Task, waiter Task, slug string, work []Task) []string {
	if slices.Contains(waiter.Dossiers, slug) || (waiter.Kind == KindTask && waiter.Recipe == shedrun.RecipeRaddle) {
		return nil
	}
	var candidates []Task
	for _, entry := range work {
		if !isDone(entry) && !standsUnder(bySlug, waiter.Slug, entry.Slug) {
			candidates = append(candidates, entry)
		}
	}
	var successors []string
	for _, entry := range candidates {
		if !slices.ContainsFunc(candidates, func(other Task) bool { return standsUnder(bySlug, entry.Slug, other.Slug) }) {
			successors = append(successors, entry.Slug)
		}
	}
	return successors
}

// standsUnder reports whether the entry slug is a member of project at any depth.
// A loop among projects cannot make the search run forever.
func standsUnder(bySlug map[string]Task, slug, project string) bool {
	visited := map[string]bool{}
	for above := bySlug[slug].Project; above != "" && !visited[above]; above = bySlug[above].Project {
		if above == project {
			return true
		}
		visited[above] = true
	}
	return false
}

// writeDossierReports stores each of reports, keyed by dossier slug.
func (b *Board) writeDossierReports(reports map[string]string) error {
	for _, slug := range slices.Sorted(maps.Keys(reports)) {
		if err := fsx.AtomicWrite(b.boardPath, DossierReportRel(slug), reports[slug]); err != nil {
			return fmt.Errorf("store the report of dossier %q: %w", slug, err)
		}
	}
	return nil
}

// unnamedDossierReports returns the slugs of the dossiers whose stored report is no longer needed, in slug order.
// Such a dossier is off the board, and no entry of tasks names it.
func (b *Board) unnamedDossierReports(tasks []Task) ([]string, error) {
	slugs := []string{}
	files, err := os.ReadDir(filepath.Join(b.boardPath, dossierStoreDirName))
	if errors.Is(err, fs.ErrNotExist) {
		return slugs, nil
	}
	if err != nil {
		return slugs, fmt.Errorf("read the stored dossier reports: %w", err)
	}
	onBoard, named := tasksBySlug(tasks), namedDossiers(tasks)
	for _, file := range files {
		slug, isReport := dossierReportSlug(dossierStoreDirName + "/" + file.Name())
		if _, held := onBoard[slug]; !isReport || held || slices.Contains(named, slug) {
			continue
		}
		slugs = append(slugs, slug)
	}
	return slugs, nil
}

// dossierFiles returns the path of the stored report of each dossier t names, relative to the board directory;
// nil for none.
func dossierFiles(t Task) []string {
	var files []string
	for _, slug := range t.Dossiers {
		files = append(files, DossierReportRel(slug))
	}
	return files
}

// dossierLinks returns a markdown link to the stored report of each dossier t names.
func dossierLinks(t Task) []string {
	var links []string
	for _, slug := range t.Dossiers {
		links = append(links, fmt.Sprintf("[Dossier `%s`](%s)", slug, DossierReportRel(slug)))
	}
	return links
}
