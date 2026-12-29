// replayfiles.go replays the files a board commit changes beside the entry store:
// design files, decision records, dossier reports and raddle store files, each taken whole.

package boardengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// dossierReportLabel names a stored dossier report in a replay's findings.
const dossierReportLabel = "dossier report"

// applyDossierReports writes the commit's side of each stored dossier report into boardDir, and reports whether it wrote.
// While an entry of origin's store names the dossier, a report the commit removes stays.
// Its removal is then reported lost.
// A link the replay adds to a dossier whose report boardDir then lacks is dropped from its entry and reported lost.
func (r *replayRun) applyDossierReports(boardDir string, files []fabriclayout.ReplayFile) (bool, error) {
	wrote := false
	named := namedDossiers(r.store.tasks)
	for _, file := range files {
		slug, _ := dossierReportSlug(file.Path)
		if file.After == nil && slices.Contains(named, slug) {
			r.lost(file.Path, dossierReportLabel, "an entry on origin names the dossier", "")
			continue
		}
		applied, err := r.applyDesignFile(boardDir, dossierReportLabel, file)
		if err != nil {
			return false, err
		}
		wrote = wrote || applied
	}
	return wrote, r.dropUnstoredDossierLinks(boardDir)
}

// dropUnstoredDossierLinks drops each new link to a dossier whose report boardDir lacks, and reports it lost.
// A link is new when origin's entry of the same slug lacks it.
func (r *replayRun) dropUnstoredDossierLinks(boardDir string) error {
	origin := tasksBySlug(r.origin)
	for i, entry := range r.store.tasks {
		var unstored []string
		for _, slug := range entry.Dossiers {
			if slices.Contains(origin[entry.Slug].Dossiers, slug) {
				continue
			}
			_, err := os.Stat(filepath.Join(boardDir, DossierReportRel(slug)))
			if errors.Is(err, fs.ErrNotExist) {
				unstored = append(unstored, slug)
				r.lost(entry.Slug, DossiersKey, "origin no longer stores the dossier's report", slug)
			} else if err != nil {
				return fmt.Errorf("check the stored report of dossier %q: %w", slug, err)
			}
		}
		if len(unstored) > 0 {
			r.store.tasks[i].Dossiers = slugsNotIn(entry.Dossiers, unstored)
		}
	}
	return nil
}

// checkDossierClosed refuses the change that closes the dossier origin while the work it closes for is not on origin.
// That work is each task or project of the commit that names the dossier.
// A dossier closed with no such work in the commit passes.
func (r *replayRun) checkDossierClosed(origin, incoming Task) error {
	closes := IsDossier(origin.Kind, origin.Labels) && !isDone(origin) && isDone(incoming)
	if !closes || len(dossierWork(r.commit, origin.Slug)) == 0 || len(dossierWork(r.store.tasks, origin.Slug)) > 0 {
		return nil
	}
	return fmt.Errorf("the commit closes the dossier for work that did not land, so no task or project on origin names it")
}

// applyDesignFile writes the commit's side of one file beside the entry store into boardDir.
// It writes when origin's file still matches the merge base or the commit's parent, and it reports whether it wrote.
// label names the kind of file: "design file", "decision record", "dossier report" or "raddle store file".
// A design file or decision record must be a plain file name.
// A dossier report must be a path directly in the report store.
// A raddle store file must be a path directly in a store directory.
// A path of any other shape is refused.
// A file origin changed too stays as origin holds it and is reported lost.
func (r *replayRun) applyDesignFile(boardDir, label string, file fabriclayout.ReplayFile) (bool, error) {
	_, inRaddleStore := raddleStorePath(file.Path)
	_, isReport := dossierReportSlug(file.Path)
	inStore := inRaddleStore || isReport
	if file.Path == "" || (!inStore && file.Path != filepath.Base(file.Path)) {
		r.refuse(file.Path, label, fmt.Errorf("%s name %q is not a plain file name", label, file.Path))
		return false, nil
	}
	path := filepath.Join(boardDir, file.Path)
	current, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		current, err = nil, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", label, err)
	}
	if sameFile(current, file.After) {
		return false, nil
	}
	if !sameFile(current, file.Base) && !sameFile(current, file.Before) {
		r.lost(file.Path, label, "origin changed the file too", "")
		return false, nil
	}
	if file.After == nil {
		if err := os.Remove(path); err != nil {
			return false, fmt.Errorf("remove %s: %w", label, err)
		}
		if inStore {
			// The directory's removal fails while it still holds a file, and that file stays.
			_ = os.Remove(filepath.Dir(path))
		}
		return true, nil
	}
	if err := fsx.AtomicWrite(boardDir, file.Path, string(file.After)); err != nil {
		return false, fmt.Errorf("write %s: %w", label, err)
	}
	return true, nil
}

// sameFile reports whether two file contents are equal, an absent file (nil) differing from an empty one.
func sameFile(a, b []byte) bool {
	return (a == nil) == (b == nil) && bytes.Equal(a, b)
}

// storeSetAsideReason reports whether the files of one raddle store directory are set aside, with the reason.
// They are when the commit's store.json among them records as filed an entry whose add was refused or lost.
// The store is the done marker of the entries it names, so origin never holds one without them.
// A store.json that cannot be decoded sets them aside too, since origin would then refuse every slug-making write.
func (r *replayRun) storeSetAsideReason(files []fabriclayout.ReplayFile) (string, bool) {
	for _, file := range files {
		if filepath.Base(file.Path) != raddleStoreFileName || file.After == nil {
			continue
		}
		var record RaddleStoreEntry
		if err := json.Unmarshal(file.After, &record); err != nil {
			return fmt.Sprintf("its store.json cannot be decoded: %v", err), true
		}
		for _, slug := range record.Filed {
			switch {
			case r.refusedAdds[slug]:
				return fmt.Sprintf("the add of filed entry %q was refused", slug), true
			case r.lostAdds[slug]:
				return fmt.Sprintf("the add of filed entry %q was lost to the entry origin holds", slug), true
			}
		}
	}
	return "", false
}
