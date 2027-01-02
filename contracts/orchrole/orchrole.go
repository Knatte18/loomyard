// Package orchrole holds the orch role: the hub orchestrator's procedure, and its on-demand files.
// The procedure is one text for every orch in every repository, whatever its config and autonomy level.
// What a level asks of the orch reaches it as the autonomy module's mail, never as role text.
// The role and its on-demand files are rendered from these embedded bytes alone and never seeded to a board copy.
// So no hub can edit them; a repository's own orch rules reach the orch through heddle instead.
// The package imports nothing, so an engine and the stencil tests both import it without a cycle.
package orchrole

import _ "embed"

// Role is the orch role's text: a leading comment, then the procedure with the `decision_note_title` marker its render fills.
//
//go:embed orch-role.md
var Role []byte

var (
	//go:embed role-away.md
	away []byte
	//go:embed role-beams.md
	beams []byte
	//go:embed role-benches.md
	benches []byte
	//go:embed role-chases.md
	chases []byte
	//go:embed role-findings.md
	findings []byte
	//go:embed role-hibernate.md
	hibernate []byte
	//go:embed role-intake.md
	intake []byte
	//go:embed role-knock-offs.md
	knockOffs []byte
	//go:embed role-landing-halts.md
	landingHalts []byte
	//go:embed role-landings.md
	landings []byte
	//go:embed role-operator-tools.md
	operatorTools []byte
	//go:embed role-other-hubs.md
	otherHubs []byte
	//go:embed role-pull-request.md
	pullRequest []byte
	//go:embed role-raddle-split.md
	raddleSplit []byte
	//go:embed role-review-request.md
	reviewRequest []byte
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
	"role-away.md":           away,
	"role-beams.md":          beams,
	"role-benches.md":        benches,
	"role-chases.md":         chases,
	"role-findings.md":       findings,
	"role-hibernate.md":      hibernate,
	"role-intake.md":         intake,
	"role-knock-offs.md":     knockOffs,
	"role-landing-halts.md":  landingHalts,
	"role-landings.md":       landings,
	"role-operator-tools.md": operatorTools,
	"role-other-hubs.md":     otherHubs,
	"role-pull-request.md":   pullRequest,
	"role-raddle-split.md":   raddleSplit,
	"role-review-request.md": reviewRequest,
	"role-row-reached.md":    rowReached,
	"role-run-calls.md":      runCalls,
	"role-slack.md":          slack,
	"role-stop-forks.md":     stopForks,
	"role-triage.md":         triage,
}
