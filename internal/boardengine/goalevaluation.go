// goalevaluation.go holds the answers the evaluations of an approved goal gave.
// It settles from them whether the goal is reached and whether the work still moves towards it.

package boardengine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The answers an evaluation gives a check.
const (
	AnswerPassed   = "passed"
	AnswerFailed   = "failed"
	AnswerNotTried = "not tried"
)

// The marks of a note filed under a goal.
const (
	// GoalNeedNeeded marks a note whose work the goal is not reached without.
	GoalNeedNeeded = "needed"
	// GoalNeedCanWait marks a note that stays a note until the goal is reached.
	GoalNeedCanWait = "can_wait"
)

// stalledEvaluations is the number of evaluations in a row without progress that stops the work under a goal.
const stalledEvaluations = 2

// stalledLimitName names the limit of a goal whose latest evaluations show no progress.
const stalledLimitName = "evaluations_without_progress"

// GoalEvaluation is what one evaluation of an approved goal found.
type GoalEvaluation struct {
	// Slug is the slug of the task that evaluated the goal.
	Slug string    `json:"slug"`
	At   time.Time `json:"at"`
	// Filed is when the evaluating task was added to the board, zero when the board does not know it.
	Filed time.Time `json:"filed,omitzero"`
	// Answers holds one answer for each check the goal had then.
	Answers []CheckAnswer `json:"answers"`
	// Findings are the marked notes the evaluation had filed when it gave its answers.
	Findings []GoalFinding `json:"findings,omitempty"`
	// Steps are the operator's steps the goal needed then: those open when the answers were given, and the run's own.
	Steps []string `json:"steps,omitempty"`
}

// CheckAnswer is the answer an evaluation gave one check.
type CheckAnswer struct {
	// Check is the check as the goal stated it then.
	Check  Check  `json:"check"`
	Answer string `json:"answer"`
	// Evidence is the command, reading or screenshot that shows the answer, or why the check was not tried.
	Evidence string `json:"evidence"`
}

// GoalFinding is one marked note an evaluation filed.
type GoalFinding struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Need  string `json:"need"`
}

// GivenAnswer is an answer as an evaluation hands it in, its check named by id.
type GivenAnswer struct {
	Check    string `json:"check"`
	Answer   string `json:"answer"`
	Evidence string `json:"evidence"`
}

// CheckStanding is where one check of a goal stands after the latest evaluation.
type CheckStanding struct {
	Check string `json:"check"`
	Must  bool   `json:"must"`
	// Answer is empty while no evaluation has answered the check as the goal states it now.
	Answer   string `json:"answer"`
	Evidence string `json:"evidence,omitempty"`
	// Accepted marks a should accepted as good enough.
	Accepted bool `json:"accepted,omitempty"`
	// Regressed marks a check that fails now and passed in an earlier evaluation.
	Regressed bool `json:"regressed,omitempty"`
	// Stuck marks a must that failed in the two latest evaluations.
	Stuck bool `json:"stuck,omitempty"`
}

// met reports whether the check no longer keeps the goal from being reached.
func (c CheckStanding) met() bool {
	return c.Answer == AnswerPassed || (c.Accepted && !c.Must)
}

// GoalStanding is where a goal stands after its evaluations.
type GoalStanding struct {
	// Reached reports that every must has passed and every should has passed or is accepted.
	Reached bool
	// Stalled reports that the latest evaluations in a row show no progress.
	Stalled bool
	// Checks holds every check of the goal: the regressed ones first, then the others not met, then those met.
	Checks []CheckStanding
}

// StandingOf returns where the goal of project stands after the evaluations made since its approval.
func StandingOf(project Task) (GoalStanding, error) {
	goal, err := ParseGoal(project.Body)
	if err != nil {
		return GoalStanding{}, err
	}
	evaluations := project.evaluationsSinceApproval()
	standing := GoalStanding{Reached: len(evaluations) > 0}
	for _, check := range goal.Checks {
		answered := standingOfCheck(check, evaluations)
		answered.Accepted = slices.ContainsFunc(project.GoalAccepted, func(accepted AcceptedCheck) bool { return accepted.Check == check.ID })
		standing.Reached = standing.Reached && answered.met()
		standing.Checks = append(standing.Checks, answered)
	}
	slices.SortStableFunc(standing.Checks, func(a, b CheckStanding) int { return cmp.Compare(a.rank(), b.rank()) })
	standing.Stalled = !standing.Reached && stalled(evaluations)
	return standing, nil
}

// rank returns the place of the check's group in a standing.
func (c CheckStanding) rank() int {
	switch {
	case c.Regressed:
		return 0
	case !c.met():
		return 1
	}
	return 2
}

// String says whether the goal is reached, and otherwise which checks keep it from that, the regressed ones first.
func (s GoalStanding) String() string {
	if s.Reached {
		return "the goal is reached"
	}
	var open []string
	for _, check := range s.Checks {
		if check.met() {
			continue
		}
		text := check.Check + " " + cmp.Or(check.Answer, "not answered")
		if check.Regressed {
			text += ", which passed before and comes first in the next round"
		}
		if check.Stuck {
			text += ", a must that failed twice in a row"
		}
		open = append(open, text)
	}
	return "the goal is not reached: " + strings.Join(open, "; ")
}

// evaluationsSinceApproval returns the evaluations of the project's goal made since its approval, oldest first.
func (t Task) evaluationsSinceApproval() []GoalEvaluation {
	// A merge of two machines' boards can bring back an evaluation from before the approval.
	since := slices.DeleteFunc(slices.Clone(t.GoalEvaluations), func(e GoalEvaluation) bool { return e.At.Before(t.GoalApproved) })
	slices.SortStableFunc(since, func(a, b GoalEvaluation) int { return a.At.Compare(b.At) })
	return since
}

// LatestEvaluation returns the latest evaluation of the project's goal since its approval, and whether there is one.
func (t Task) LatestEvaluation() (GoalEvaluation, bool) {
	evaluations := t.evaluationsSinceApproval()
	if len(evaluations) == 0 {
		return GoalEvaluation{}, false
	}
	return evaluations[len(evaluations)-1], true
}

// answerTo returns the answer the evaluation gave check as it is stated, and whether it gave one.
func (e GoalEvaluation) answerTo(check Check) (CheckAnswer, bool) {
	index := slices.IndexFunc(e.Answers, func(answer CheckAnswer) bool { return answer.Check == check })
	if index < 0 {
		return CheckAnswer{}, false
	}
	return e.Answers[index], true
}

// standingOfCheck returns where check stands after evaluations, oldest first, with no regard to an acceptance.
func standingOfCheck(check Check, evaluations []GoalEvaluation) CheckStanding {
	standing := CheckStanding{Check: check.ID, Must: check.Must}
	if len(evaluations) == 0 {
		return standing
	}
	latest, _ := evaluations[len(evaluations)-1].answerTo(check)
	standing.Answer, standing.Evidence = latest.Answer, latest.Evidence
	if latest.Answer != AnswerFailed {
		return standing
	}
	earlier := evaluations[:len(evaluations)-1]
	for i, evaluation := range earlier {
		answer, _ := evaluation.answerTo(check)
		standing.Regressed = standing.Regressed || answer.Answer == AnswerPassed
		standing.Stuck = check.Must && i == len(earlier)-1 && answer.Answer == AnswerFailed
	}
	return standing
}

// stalled reports whether the latest evaluations, given oldest first, show no progress.
// The first evaluation is what the later ones are measured against, so it never counts as one without progress.
func stalled(evaluations []GoalEvaluation) bool {
	if len(evaluations) <= stalledEvaluations {
		return false
	}
	for latest := len(evaluations) - stalledEvaluations; latest < len(evaluations); latest++ {
		if progressed(evaluations[:latest], evaluations[latest]) {
			return false
		}
	}
	return true
}

// progressed reports whether a check passed in now that had failed when an evaluation of earlier last tried it.
func progressed(earlier []GoalEvaluation, now GoalEvaluation) bool {
	return slices.ContainsFunc(now.Answers, func(answer CheckAnswer) bool {
		if answer.Answer != AnswerPassed {
			return false
		}
		for _, evaluation := range slices.Backward(earlier) {
			if before, given := evaluation.answerTo(answer.Check); given && before.Answer != AnswerNotTried {
				return before.Answer != AnswerPassed
			}
		}
		return false
	})
}

// filedAt returns when the evaluating task was added to the board, or when it gave its answers where that is unknown.
func (e GoalEvaluation) filedAt() time.Time {
	if e.Filed.IsZero() {
		return e.At
	}
	return e.Filed
}

// RecordEvaluation records given as the answers of the evaluation whose run the board's session belongs to.
// The goal is that of the nearest project above the run's task whose approved goal stands.
// given answers each check of the goal once.
// A second call from the same run replaces its first answers.
// It returns the project and the warning of a render that failed after the save.
func (b *Board) RecordEvaluation(given []GivenAnswer) (Task, string, error) {
	slug := hubRunSlug(b.strandName, b.hubShortname)
	own := *b
	own.goalWrite = true
	result, renderWarning, err := own.boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(slug)
		if slug == "" || !found || !store.tasks[index].Evaluation {
			return nil, fmt.Errorf("the session %q belongs to no run of an evaluation, and only that run answers the checks of a goal; "+
				"way forward: leave the answers to the next evaluation, which lym files once no work waits under the goal", b.strandName)
		}
		above, stands := NewGoals(store.tasks).Of(slug)
		if !stands {
			return nil, fmt.Errorf("the evaluation %q stands under no approved goal, so there is nothing to answer; way forward: say so in the change description and end the run", slug)
		}
		goal, err := ParseGoal(above.Body)
		if err != nil {
			return nil, err
		}
		answers, err := answersOf(goal, given)
		if err != nil {
			return nil, err
		}
		if unmarked := unmarkedNotesOf(store.tasks, slug); len(unmarked) > 0 {
			return nil, fmt.Errorf("the notes %s, filed by this run, carry no %s, which says whether the goal is reached without them; "+
				"way forward: mark each with `lym board upsert '{\"slug\":\"<slug>\",\"%s\":\"%s\"}'` or %q, then answer again",
				strings.Join(unmarked, ", "), goalNeedKey, goalNeedKey, GoalNeedNeeded, GoalNeedCanWait)
		}
		at, _ := store.index(above.Slug)
		project := &store.tasks[at]
		project.GoalEvaluations = append(
			slices.DeleteFunc(project.GoalEvaluations, func(e GoalEvaluation) bool { return e.Slug == slug }),
			GoalEvaluation{Slug: slug, At: entryTime(b.now()), Filed: store.tasks[index].Created, Answers: answers,
				Findings: findingsOf(store.tasks, slug), Steps: NewGoals(store.tasks).neededSteps(above.Slug, slug)})
		return *project, nil
	}, nil)
	if err != nil {
		return Task{}, "", err
	}
	return result.(Task), renderWarning, nil
}

// answersOf returns the answers of given in the order goal states its checks.
// It refuses answers that do not answer each check of goal once, with evidence.
func answersOf(goal Goal, given []GivenAnswer) ([]CheckAnswer, error) {
	const wayForward = "way forward: give each check `lym board goal` lists one answer, \"" +
		AnswerPassed + "\", \"" + AnswerFailed + "\" or \"" + AnswerNotTried + "\", with its evidence"
	byCheck := map[string]GivenAnswer{}
	for _, one := range given {
		if _, held := goal.Check(one.Check); !held {
			return nil, fmt.Errorf("the goal has no check %q; %s", one.Check, wayForward)
		}
		if _, twice := byCheck[one.Check]; twice {
			return nil, fmt.Errorf("check %s is answered twice; %s", one.Check, wayForward)
		}
		if one.Answer != AnswerPassed && one.Answer != AnswerFailed && one.Answer != AnswerNotTried {
			return nil, fmt.Errorf("check %s has the answer %q; %s", one.Check, one.Answer, wayForward)
		}
		if strings.TrimSpace(one.Evidence) == "" {
			return nil, fmt.Errorf("the answer to check %s gives no evidence; %s", one.Check, wayForward)
		}
		byCheck[one.Check] = one
	}
	answers := make([]CheckAnswer, 0, len(goal.Checks))
	for _, check := range goal.Checks {
		one, answered := byCheck[check.ID]
		if !answered {
			return nil, fmt.Errorf("check %s has no answer; %s", check.ID, wayForward)
		}
		answers = append(answers, CheckAnswer{Check: check, Answer: one.Answer, Evidence: strings.TrimSpace(one.Evidence)})
	}
	return answers, nil
}

// unmarkedNotesOf returns the slugs of the open notes of tasks that the run of the evaluation slug filed with no mark.
func unmarkedNotesOf(tasks []Task, slug string) []string {
	var unmarked []string
	for _, entry := range tasks {
		if entry.Kind == KindNote && entry.FiledBy == slug && entry.GoalNeed == "" && !isDone(entry) {
			unmarked = append(unmarked, entry.Slug)
		}
	}
	return unmarked
}

// neededSteps returns, sorted, the slugs of the operator's steps under project that the goal needs.
// Of those it takes the open ones and the ones the run of the evaluation slug filed.
func (g Goals) neededSteps(project, slug string) []string {
	var steps []string
	for step, entry := range g.bySlug {
		if isUserStep(entry) && entry.GoalNeed == GoalNeedNeeded && (!isDone(entry) || entry.FiledBy == slug) && g.under(step, project) {
			steps = append(steps, step)
		}
	}
	slices.Sort(steps)
	return steps
}

// findingsOf returns the notes of tasks that the run of the evaluation slug filed with a mark.
func findingsOf(tasks []Task, slug string) []GoalFinding {
	var findings []GoalFinding
	for _, entry := range tasks {
		if entry.FiledBy == slug && entry.GoalNeed != "" {
			findings = append(findings, GoalFinding{Slug: entry.Slug, Title: entry.Title, Need: entry.GoalNeed})
		}
	}
	return findings
}

// joinGoalEvaluations returns the evaluations of both a and b, oldest first.
// Of two by the same task it keeps the later.
func joinGoalEvaluations(a, b []GoalEvaluation) []GoalEvaluation {
	joined := slices.Clone(a)
	for _, evaluation := range b {
		index := slices.IndexFunc(joined, func(held GoalEvaluation) bool { return held.Slug == evaluation.Slug })
		switch {
		case index < 0:
			joined = append(joined, evaluation)
		case evaluation.At.After(joined[index].At):
			joined[index] = evaluation
		}
	}
	slices.SortStableFunc(joined, func(x, y GoalEvaluation) int {
		return cmp.Or(x.At.Compare(y.At), strings.Compare(x.Slug, y.Slug))
	})
	return joined
}

// checkGoalNeed returns nil for an entry whose goal mark is empty or a known one.
func checkGoalNeed(t Task) error {
	if t.GoalNeed == "" || t.GoalNeed == GoalNeedNeeded || t.GoalNeed == GoalNeedCanWait {
		return nil
	}
	return fmt.Errorf("%s %q has %s %q; way forward: give %q or %q, or set \"\" to clear it",
		t.Kind, t.Slug, goalNeedKey, t.GoalNeed, GoalNeedNeeded, GoalNeedCanWait)
}

// WaitsForGoal reports whether the entry note is marked as one that can wait and stands under an approved goal.
func (g Goals) WaitsForGoal(note Task) bool {
	return note.Kind == KindNote && note.GoalNeed == GoalNeedCanWait && g.Approved(note.Slug)
}

// WaitingNotes returns the open notes under project, whose goal is approved, marked as ones that can wait, by slug.
func (g Goals) WaitingNotes(project string) []GoalFinding {
	notes := []GoalFinding{}
	for slug, entry := range g.bySlug {
		if entry.GoalNeed == GoalNeedCanWait && !isDone(entry) && g.under(slug, project) {
			notes = append(notes, GoalFinding{Slug: slug, Title: entry.Title, Need: entry.GoalNeed})
		}
	}
	slices.SortFunc(notes, func(a, b GoalFinding) int { return strings.Compare(a.Slug, b.Slug) })
	return notes
}

// checkWaitingNotes refuses every session but the operator's a task made of a note that can wait.
// It does so until the goal above the note is reached.
// result is what the write returned; that of a merge names the entry the removed ones were folded into.
func checkWaitingNotes(strandName string, loaded, after []Task, result any) error {
	if strandName == "" {
		return nil
	}
	merge, _ := result.(mergeResult)
	goals, afterBySlug := NewGoals(loaded), tasksBySlug(after)
	for _, note := range loaded {
		if !goals.WaitsForGoal(note) || isDone(note) {
			continue
		}
		now, kept := afterBySlug[note.Slug]
		if !kept {
			now = merge.task
		}
		if now.Kind != KindTask {
			continue
		}
		project, _ := goals.Of(note.Slug)
		standing, err := StandingOf(project)
		if err != nil {
			return err
		}
		if standing.Reached {
			continue
		}
		payload, _ := json.Marshal(map[string]string{"slug": note.Slug, goalNeedKey: GoalNeedNeeded})
		return fmt.Errorf("note %q can wait, so it becomes no task before the goal of project %q is reached; "+
			"way forward: leave it a note, or, where the goal is not reached without it, mark it first with `lym board upsert '%s'`",
			note.Slug, project.Slug, payload)
	}
	return nil
}
