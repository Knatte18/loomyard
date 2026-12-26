// records.go reads the tracked records of one run for the hub view:
// those the rows of its recipe wrote in its task worktree, and those they have yet to write.

package viewcli

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// The groups a run's records are listed under.
const (
	groupDecision    = "Decision record"
	groupPlan        = "Plan"
	groupReviews     = "Review findings"
	groupFriction    = "Friction notes"
	groupDescription = "Change description"
)

// markdownExt is the extension of the record files the view lists.
const markdownExt = ".md"

// recordsOf returns the reader of the records of a run of the hub whose prime is prime.
func recordsOf(prime *lymcwd.Location) func(slug string) ([]hubview.RunRecord, error) {
	return func(slug string) ([]hubview.RunRecord, error) { return readRecords(prime, slug) }
}

// readRecords reads the tracked records of the run of slug from its task worktree, in the order the view lists them:
// the decision record, the plan, the review findings, the friction notes, the change description and the dossier.
// A record a row of the run's recipe writes and that is not written yet is listed with that row and no path.
func readRecords(prime *lymcwd.Location, slug string) ([]hubview.RunRecord, error) {
	pair := pairOf(prime, slug)
	if pair == nil {
		return nil, fmt.Errorf("the task worktree of %s is not on this machine, so its records are not read here", slug)
	}
	_, rows := readRecipe(pair, slug)
	// writer returns the first of names that is a row of the run's recipe, empty for none.
	writer := func(names ...string) string {
		at := slices.IndexFunc(names, func(name string) bool { return slices.Contains(rows, name) })
		if at < 0 {
			return ""
		}
		return names[at]
	}
	anchor := pair.AnchorPath()
	lymDir := filepath.Join(anchor, lymdirs.LymDirName)
	var records []hubview.RunRecord
	// single adds record from its file at path, or as not written yet when no file is there and a row writes it.
	single := func(record hubview.RunRecord, path string) {
		record.Name = recordName(lymDir, path)
		if written, ok := writtenAt(lymDir, path); ok {
			record.Path, record.Written = path, written
		} else if record.Row == "" {
			return
		}
		records = append(records, record)
	}
	decisionRow := writer(loomshed.NameDiscussionWrite, loomshed.NameRecordWrite, loomshed.NameRecordSeed)
	single(hubview.RunRecord{Group: groupDecision, Label: "record", Row: decisionRow}, loomengine.DiscussionDecisionRecord(pair))
	single(hubview.RunRecord{Group: groupDecision, Label: "support log", Row: decisionRow}, loomengine.DiscussionSupportLog(pair))
	records = append(records, markdownFiles(groupPlan, lymDir, planparser.PlanDir(anchor), writer(loomshed.NamePlanWrite))...)
	records = append(records, markdownFiles(groupPlan, lymDir, partsparser.Dir(anchor), writer(loomshed.NamePartsWrite))...)
	records = append(records, reviewRecords(lymDir, loomengine.LoomReviewsDir(pair), rows)...)
	records = append(records, markdownFiles(groupFriction, lymDir, loomengine.LoomFrictionDir(pair), "")...)
	single(hubview.RunRecord{Group: groupDescription, Label: "summary", Row: writer(loomshed.NameDescribe)},
		summaryparser.Path(loomengine.LandingDir(pair)))
	single(hubview.RunRecord{Group: groupDescription, Label: "dossier"}, loomengine.DossierPath(pair))
	return records, nil
}

// recordName returns the key of the record at path: its slash-separated path under lymDir.
func recordName(lymDir, path string) string {
	// Every record path is built under lymDir, so Rel cannot fail.
	rel, _ := filepath.Rel(lymDir, path)
	return filepath.ToSlash(rel)
}

// writtenAt returns when the record at path was last written, and whether one is written there.
// Only a regular file counts, reached by no link that leaves lymDir, so a record never reads a file outside it.
func writtenAt(lymDir, path string) (time.Time, bool) {
	root, err := os.OpenRoot(lymDir)
	if err != nil {
		return time.Time{}, false
	}
	defer root.Close()
	info, err := root.Lstat(recordName(lymDir, path))
	if err != nil || !info.Mode().IsRegular() {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// markdownFiles returns a record of group for each markdown file of dir, a directory under lymDir, in name order.
// A dir that holds none gives the one record row has yet to write, and nothing when no row writes one.
func markdownFiles(group, lymDir, dir, row string) []hubview.RunRecord {
	var records []hubview.RunRecord
	for _, entry := range readDirQuietly(dir) {
		if filepath.Ext(entry.Name()) != markdownExt {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		written, ok := writtenAt(lymDir, path)
		if !ok {
			continue
		}
		records = append(records, hubview.RunRecord{
			Name: recordName(lymDir, path), Group: group, Label: strings.TrimSuffix(entry.Name(), markdownExt),
			Path: path, Row: row, Written: written,
		})
	}
	if len(records) == 0 && row != "" {
		name := recordName(lymDir, dir)
		records = append(records, hubview.RunRecord{Name: name, Group: group, Label: name, Row: row})
	}
	return records
}

// reviewRecords returns a record for the findings of each review round under dir, which holds one directory per review.
// The directory dir lies under lymDir.
// A review's records are those of the Bouncer row of rows whose directory holds them, by round.
// A Bouncer row of rows whose review wrote no round yet gives the record it has yet to write.
func reviewRecords(lymDir, dir string, rows []string) []hubview.RunRecord {
	bouncers := map[string]string{}
	var order []string
	for _, row := range rows {
		subdir, bouncer, err := loomrecipe.BouncerRunSubdir(row)
		if err != nil {
			logger.Warn("view: the recipes do not read, so no review is named by its row", "row", row, "error", err)
			break
		}
		if bouncer && !slices.Contains(order, subdir) {
			bouncers[subdir] = row
			order = append(order, subdir)
		}
	}
	for _, entry := range readDirQuietly(dir) {
		if entry.IsDir() && !slices.Contains(order, entry.Name()) {
			order = append(order, entry.Name())
		}
	}
	var records []hubview.RunRecord
	for _, subdir := range order {
		var rounds []hubview.RunRecord
		for _, entry := range readDirQuietly(filepath.Join(dir, subdir)) {
			round, ok := shedadapters.ParseRoundReviewName(entry.Name())
			if !ok {
				continue
			}
			path := filepath.Join(dir, subdir, entry.Name())
			written, ok := writtenAt(lymDir, path)
			if !ok {
				continue
			}
			rounds = append(rounds, hubview.RunRecord{
				Name: recordName(lymDir, path), Group: groupReviews, Label: fmt.Sprintf("%s round %d", subdir, round),
				Path: path, Row: bouncers[subdir], Written: written, Round: round,
			})
		}
		slices.SortFunc(rounds, func(a, b hubview.RunRecord) int { return cmp.Compare(a.Round, b.Round) })
		if len(rounds) == 0 && bouncers[subdir] != "" {
			rounds = append(rounds, hubview.RunRecord{
				Name: recordName(lymDir, filepath.Join(dir, subdir)), Group: groupReviews, Label: subdir + " review", Row: bouncers[subdir],
			})
		}
		records = append(records, rounds...)
	}
	return records
}

// readDirQuietly returns the entries of dir in name order.
// A dir that does not exist holds none, and one that does not read holds none with a warning.
func readDirQuietly(dir string) []os.DirEntry {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("view: a directory of a run's records does not read", "dir", dir, "error", err)
	}
	return entries
}
