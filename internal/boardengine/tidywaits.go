// tidywaits.go lists the waits between tasks the board-tidy agent may drop.
// It refuses that agent every other change of a task's waits.

package boardengine

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// CandidateWait is one wait between two open tasks that share no path, which may be needless.
type CandidateWait struct {
	// Task is the slug of the waiting task, and Dependency the slug of the task it waits on.
	Task       string
	Dependency string
	// Fingerprint changes when the title, brief, body or touches of either task does.
	// A change of either task's waits or status leaves it as it is.
	Fingerprint string
}

// CandidateWaits lists, in board order, the waits that could be dropped among the tasks beam drives.
// The empty beam is the prime.
// Each is one of `Board.PathFreeLinks` whose waiting task no run holds.
// Dropping it alone leaves no two open tasks that overlap without a wait between them, direct or through others.
func (b *Board) CandidateWaits(beam string) ([]CandidateWait, error) {
	tasks, err := b.ListTasksFull()
	if err != nil {
		return nil, err
	}
	pathsOf := b.expectedPaths()
	bySlug, edges := tasksBySlug(tasks), NewDependencies(tasks).WaitEdges()
	var candidates []CandidateWait
	for _, link := range pathFreeLinks(tasks, pathsOf) {
		task := bySlug[link.Task]
		if IsRunStatus(task.Status) || DrivingBeam(tasks, link.Task) != beam {
			continue
		}
		dropped := maps.Clone(edges)
		dropped[link.Task] = slices.DeleteFunc(slices.Clone(edges[link.Task]), func(dep string) bool { return dep == link.Dependency })
		if _, _, found := unorderedOverlap(tasks, edges, dropped, b.vocab, pathsOf); found {
			continue
		}
		fingerprint, err := waitFingerprint(task, bySlug[link.Dependency])
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, CandidateWait{Task: link.Task, Dependency: link.Dependency, Fingerprint: fingerprint})
	}
	return candidates, nil
}

// waitFingerprint returns the fingerprint of the wait of task on dependency.
func waitFingerprint(task, dependency Task) (string, error) {
	content, err := json.Marshal([]any{
		task.Title, task.Brief, task.Body, task.Touches,
		dependency.Title, dependency.Brief, dependency.Body, dependency.Touches,
	})
	if err != nil {
		return "", fmt.Errorf("fingerprint the wait of %q on %q: %w", task.Slug, dependency.Slug, err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(content)), nil
}

// unorderedOverlap returns the first two open tasks that overlap and wait on each other over before but not over after.
// before and after hold the slugs each entry waits on, and a wait counts in either direction and through other entries.
func unorderedOverlap(tasks []Task, before, after map[string][]string, vocab Vocabulary, pathsOf func(Task) []string) (one, other string, found bool) {
	ordered := func(edges map[string][]string, a, b string) bool { return Reaches(edges, a, b) || Reaches(edges, b, a) }
	for i, a := range tasks {
		if !isOpenTask(a) {
			continue
		}
		for _, b := range tasks[i+1:] {
			if isOpenTask(b) && ordered(before, a.Slug, b.Slug) && !ordered(after, a.Slug, b.Slug) &&
				ExpectedOverlap(pathsOf(a), pathsOf(b), ModuleLabels(a, vocab), ModuleLabels(b, vocab)).Found() {
				return a.Slug, b.Slug, true
			}
		}
	}
	return "", "", false
}

// isTidySession reports whether strandName is a board-tidy agent, of the prime or of a beam.
func isTidySession(strandName string) bool {
	name, err := agentname.Parse(strandName)
	return err == nil && agentname.MatchesRole(name.Role, agentname.RoleBoardTidy)
}

// checkTidyWaits refuses a net change of the board-tidy agent that adds a wait to a task.
// It refuses one that drops a wait `Board.PathFreeLinks` does not list.
// It refuses one that leaves two overlapping open tasks with no wait between them.
// That holds for a dropped wait and for the removal of an open task.
// Every other session passes, and so does every other field.
func (b *Board) checkTidyWaits(loaded, after []Task) error {
	if !isTidySession(b.strandName) {
		return nil
	}
	const keep = "way forward: leave the task's other waits as they stand, and keep a wait the board refuses to drop"
	pathsOf := b.expectedPaths()
	links := pathFreeLinks(loaded, pathsOf)
	before, kept := tasksBySlug(loaded), tasksBySlug(after)
	// A removed task takes its place in every order with it, also one that runs through its project.
	dropped := slices.ContainsFunc(loaded, func(task Task) bool {
		_, held := kept[task.Slug]
		return !held && isOpenTask(task)
	})
	for _, task := range after {
		prior, existed := before[task.Slug]
		if !existed || prior.Kind != KindTask {
			continue
		}
		for _, dep := range task.DependsOn {
			if !slices.Contains(prior.DependsOn, dep) {
				return fmt.Errorf("the board-tidy agent %s cannot make %q wait on %q, since it only drops waits; %s", b.strandName, task.Slug, dep, keep)
			}
		}
		for _, dep := range prior.DependsOn {
			if _, held := kept[dep]; !held || slices.Contains(task.DependsOn, dep) {
				continue
			}
			if !slices.ContainsFunc(links, func(link PathFreeLink) bool { return link.Task == task.Slug && link.Dependency == dep }) {
				return fmt.Errorf("the board-tidy agent %s cannot drop the wait of %q on %q, which is no wait between two open tasks known to share no path; %s",
					b.strandName, task.Slug, dep, keep)
			}
			dropped = true
		}
	}
	if !dropped {
		return nil
	}
	if one, other, found := unorderedOverlap(after, NewDependencies(loaded).WaitEdges(), NewDependencies(after).WaitEdges(), b.vocab, pathsOf); found {
		return fmt.Errorf("the board-tidy agent %s cannot drop this wait, since it alone orders %q and %q, which overlap; %s", b.strandName, one, other, keep)
	}
	return nil
}
