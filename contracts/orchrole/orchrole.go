// Package orchrole holds the orch role: the hub orchestrator's procedure, and its on-demand files.
// The procedure is one text for every orch in every repository and at every autonomy level.
// Each orch's copy renders from what its worktree's config has active, which holds no autonomy level.
// What a level asks of the orch reaches it as the autonomy module's mail, never as role text.
// The role and its on-demand files are rendered from these embedded bytes alone and never seeded to a board copy.
// So no hub can edit them; a repository's own orch rules reach the orch through heddle instead.
// The package imports nothing, so an engine and the stencil tests both import it without a cycle.
package orchrole

import _ "embed"

// Role is the orch role's text: a leading comment, then the procedure with the `decision_note_title` marker its render fills.
// It also holds one condition per request mail, which renders the pointer to that mail's on-demand file.
// Its `request_unpointed` condition renders the line for a request mail no pointer names.
//
//go:embed orch-role.md
var Role []byte

var (
	//go:embed role-beams.md
	beams []byte
	//go:embed role-benches.md
	benches []byte
	//go:embed role-chases.md
	chases []byte
	//go:embed role-code-review.md
	codeReview []byte
	//go:embed role-drift-judge.md
	driftJudge []byte
	//go:embed role-findings.md
	findings []byte
	//go:embed role-hibernate.md
	hibernate []byte
	//go:embed role-intake.md
	intake []byte
	//go:embed role-landing-halts.md
	landingHalts []byte
	//go:embed role-operator-tools.md
	operatorTools []byte
	//go:embed role-pull-request.md
	pullRequest []byte
	//go:embed role-raddle-split.md
	raddleSplit []byte
	//go:embed role-record-review.md
	recordReview []byte
	//go:embed role-row-reached.md
	rowReached []byte
	//go:embed role-run-calls.md
	runCalls []byte
	//go:embed role-slack.md
	slack []byte
	//go:embed role-stop-forks.md
	stopForks []byte
	//go:embed role-triage.md
	triage []byte
)

// OnDemand holds the texts the session reads only for a rarer event.
// Each key is the file name its text renders to beside the role, the name the role calls it by.
// Each text is a leading comment, then a body with no marker.
var OnDemand = map[string][]byte{
	"role-beams.md":          beams,
	"role-benches.md":        benches,
	"role-chases.md":         chases,
	"role-code-review.md":    codeReview,
	"role-drift-judge.md":    driftJudge,
	"role-findings.md":       findings,
	"role-hibernate.md":      hibernate,
	"role-intake.md":         intake,
	"role-landing-halts.md":  landingHalts,
	"role-operator-tools.md": operatorTools,
	"role-pull-request.md":   pullRequest,
	"role-raddle-split.md":   raddleSplit,
	"role-record-review.md":  recordReview,
	"role-row-reached.md":    rowReached,
	"role-run-calls.md":      runCalls,
	"role-slack.md":          slack,
	"role-stop-forks.md":     stopForks,
	"role-triage.md":         triage,
}
