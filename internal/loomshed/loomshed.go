// loomshed.go declares loom's durable row names and nothing else.

package loomshed

// The producer names, verbatim per the rows of the loom recipes under contracts/recipes.
// Each name is the durable on-disk identity in current_producer.
// A later rename breaks resume for any in-flight task.
// So every row is built from these constants, never a repeated string literal.
//
// The recipe files spell the same names as YAML strings; these constants remain the authority.
// NameFinalize names a generic producer, not loom's own; it is declared here because the loom recipes name it too.
//
// Do not move these constants to a package that imports this one:
// this package reads them itself, so the move would make an import cycle.
const (
	NamePreflight         = "Preflight"
	NameDiscussionWrite   = "Discussion-Write"
	NameDiscussionBouncer = "Discussion-Bouncer"
	NamePlanWrite         = "Plan-Write"
	NamePartsWrite        = "Parts-Write"
	NamePartsPlanWrite    = "Parts-Plan-Write"
	NamePlanBouncer       = "Plan-Bouncer"
	NameWeave             = "Weave"
	NameDescribe          = "Describe"
	NameDarnWrite         = "Darn-Write"
	NameSamplerSession    = "Sampler-Session"
	NameRecordWrite       = "Record-Write"
	NameRecordSeed        = "Record-Seed"
	NameAheadCheck        = "Ahead-Check"
	NameAheadAwait        = "Ahead-Await"
	NameDependencyAwait   = "Dependency-Await"
	NameFinalize          = "Finalize"

	NameDiscussionBurlerReview = "Discussion-Burler-Review"
	NameDiscussionBurlerFix    = "Discussion-Burler-Fix"
	NameGoalApproval           = "Goal-Approval"
	NamePlanBurlerReview       = "Plan-Burler-Review"
	NamePlanBurlerFix          = "Plan-Burler-Fix"

	NameCodeBouncer      = "Code-Bouncer"
	NameCodeBurlerReview = "Code-Burler-Review"
	NameCodeBurlerFix    = "Code-Burler-Fix"
	NamePRReview         = "PR-Review"

	// NameHardenBouncer, NameHardenBurlerReview and NameHardenBurlerFix are the hardener recipe's Harden-Review ring.
	NameHardenBouncer      = "Harden-Bouncer"
	NameHardenBurlerReview = "Harden-Burler-Review"
	NameHardenBurlerFix    = "Harden-Burler-Fix"

	// NameMotif is the block row of the tapestry recipe that runs the motif recipe.
	NameMotif = "Motif"
	// NameArras is the block row of the tapestry recipe that runs the arras recipe, its rows after Discussion.
	NameArras = "Arras"

	// NameRaddleWrite is the raddle recipe's row of the agent session that proposes the split of a decision record.
	NameRaddleWrite = "Raddle-Write"
	// NameRaddleFile is the raddle recipe's Go row that files the approved proposal on the board.
	NameRaddleFile = "Raddle-File"

	// NameDossierFile is the darn recipe's Go row that makes the run's entry a dossier holding the writer's report.
	NameDossierFile = "Dossier-File"
	// NameNoChangeCheck is the darn recipe's Go row that halts a run whose task branch changes a repository path.
	NameNoChangeCheck = "No-Change-Check"
	// NameLostChecks is the Go row that halts a run whose change removes a test or adds a skip no trailer names.
	NameLostChecks = "Lost-Checks"

	NameDriftBaseline = "Drift-Baseline"
	NameDriftAwait    = "Drift-Await"
	NameDriftExpect   = "Drift-Expect"
	NameDriftVerify   = "Drift-Verify"
	NameDriftRecheck  = "Drift-Recheck"
)
