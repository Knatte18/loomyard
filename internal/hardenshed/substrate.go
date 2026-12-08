// substrate.go names the substrates a campaign drives its modules on, and renders each one's brief for the seed.

package hardenshed

import "fmt"

// The values hardener.substrate takes, each a way a round drives a finding.
const (
	// SubstrateLymHub drives the modules on throwaway lym hubs under the run's sandbox root.
	// It is the substrate of lym's own modules.
	SubstrateLymHub = "lym-hub"
	// SubstrateLiveTier drives the modules through the repository's own live tests, in the tiers the live gate runs.
	SubstrateLiveTier = "live-tier"
	// SubstrateHarness drives the modules through the command hardener.harness names.
	SubstrateHarness = "harness"
)

// substrates lists every value hardener.substrate takes.
var substrates = []string{SubstrateLymHub, SubstrateLiveTier, SubstrateHarness}

// lymHubBrief is the substrate brief of a lym-hub campaign.
const lymHubBrief = "The campaign's substrate is `lym-hub`: a round drives the modules on throwaway lym hubs under the run's sandbox root.\n" +
	"\n" +
	"- The modules' verbs are `lym` commands: read them from each module's CLI package and from their `--help`.\n" +
	"- `lym harden sandbox new` builds a two-repository hub, and `lym harden sandbox new --single-repo` a one-repository hub.\n" +
	"  The setups are the layouts the modules serve: name one or both, and why.\n" +
	"- The deploy step: after every source change, a round builds the sandbox's lym through `lym harden sandbox new`," +
	" and invokes only the `.dev-bin` lym it prints against a sandbox hub; a lym found on the path is the wrong binary.\n" +
	"- A round makes every hub through `lym harden sandbox new`, and none outside the sandbox root.\n" +
	"  `lym fabric` runs its mutating verbs from a round's session only in a hub under that root, and refuses them anywhere else.\n" +
	"- The teardown check ends with `lym harden sandbox list`.\n" +
	"- When `tools/sandbox/` holds a `SANDBOX-<MODULE>-SUITE.md` for a module, a fix extends it with the behaviour the review surfaced" +
	" and keeps the sandbox coverage test green in the same change.\n"

// liveTierBrief is the substrate brief of a live-tier campaign.
const liveTierBrief = "The campaign's substrate is `live-tier`: a round drives the modules through the repository's own live tests," +
	" in the tiers the live gate runs, and makes no throwaway hub.\n" +
	"\n" +
	"- The modules' public surface is what their live tests drive: read it from the modules' code and from those tests.\n" +
	"- A round drives a scenario by writing a live test of it and running that one test alone, as the session's own instructions run a single test.\n" +
	"- The setups are the fixtures the live tests build: name each one a round drives, and why.\n" +
	"- The deploy step is whatever build the live tests run against after a source change, or none when they build the code themselves.\n" +
	"- The teardown check names the servers, processes and directories a live test can leave behind.\n"

// harnessBriefFormat is the substrate brief of a harness campaign, filled with the harness command.
const harnessBriefFormat = "The campaign's substrate is `harness`: a round drives the modules through the repository's own harness," +
	" the command `%s`, and makes no throwaway hub.\n" +
	"\n" +
	"- The modules' public surface is what that harness runs: read it from the modules' code, the harness's own docs and its help output.\n" +
	"- The setups are the configurations a round runs the harness in, such as the inputs, files or grants it is handed: name each one, and why.\n" +
	"- The deploy step is the build a round runs after every source change before it drives the harness again: name it, or say there is none.\n" +
	"- The teardown check names the servers, processes and directories the harness and the modules can leave behind.\n"

// substrateBrief renders the seed's brief of the substrate cfg names:
// how a round drives a finding, and the rules it keeps there.
// Only the lym-hub brief names lym's sandbox verbs.
// It panics on a substrate LoadConfig would have refused.
func substrateBrief(cfg Config) string {
	switch cfg.Substrate {
	case SubstrateLymHub:
		return lymHubBrief
	case SubstrateLiveTier:
		return liveTierBrief
	case SubstrateHarness:
		return fmt.Sprintf(harnessBriefFormat, cfg.Harness)
	}
	panic(fmt.Sprintf("hardenshed: substrate %q is none of %v, which LoadConfig refuses", cfg.Substrate, substrates))
}
