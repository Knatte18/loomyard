// noteproject.go places a note that a run's agent files with no project in the project of the run's entry.

package boardengine

import (
	"fmt"
	"strings"
)

// placeRunNotes gives each note the write added the project of the writing session's run.
// It changes only notes in no project whose payload names no project, and only for a run of the board's own hub.
// loaded holds the entries before the write, store the entries it left, and payloads the entries as the caller gave them.
// It returns one line per note it placed, naming the project and how to choose another, and "" when it placed none.
func (b *Board) placeRunNotes(loaded []Task, store *Store, payloads []map[string]any) string {
	run := hubRunSlug(b.strandName, b.hubShortname)
	if run == "" {
		return ""
	}
	project := openProjectOfRun(tasksBySlug(store.tasks), run)
	if project == "" {
		return ""
	}
	namesProject := make(map[string]bool, len(payloads))
	for _, fields := range payloads {
		slug, _ := fields["slug"].(string)
		if _, named := fields["project"]; named {
			namesProject[slug] = true
		}
	}
	existed := tasksBySlug(loaded)
	var lines []string
	for i := range store.tasks {
		note := &store.tasks[i]
		if _, held := existed[note.Slug]; held || note.Kind != KindNote || note.Project != "" || namesProject[note.Slug] {
			continue
		}
		note.Project = project
		lines = append(lines, fmt.Sprintf("note %q names no project, so it is filed in %q, the project of this run's entry %q: "+
			"choose another with `lym board upsert '{\"slug\":\"%s\",\"project\":\"<project>\"}'`, or none with \"project\":\"\"",
			note.Slug, project, run, note.Slug))
	}
	return strings.Join(lines, "\n")
}

// openProjectOfRun returns the slug of the project that the run of the entry run works in.
// That is the entry itself when it is a project, and otherwise the project it names.
// It is "" when there is none.
// It is also "" when that project is done, off the board or held by a run, since it then takes no new member.
func openProjectOfRun(entries map[string]Task, run string) string {
	slug := entries[run].Project
	if entries[run].Kind == KindProject {
		slug = run
	}
	project, found := entries[slug]
	if !found || project.Kind != KindProject || isDone(project) || RunHolds(project) {
		return ""
	}
	return slug
}
