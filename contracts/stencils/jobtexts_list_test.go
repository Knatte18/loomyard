// jobtexts_list_test.go holds the repeated-line scan's list: the lines shipped texts already share.

package stencils

// repeatedLineList maps each set of shipped texts that shares lines to how many it may share.
// A key is the set's text names, sorted and joined by repeatedSetSeparator.
// An entry is only ever lowered or removed: a change that merges a job's copies takes its lines off.
var repeatedLineList = map[string]int{
	"autonomy-answerer + beam-template-piecer":                                  1,
	"autonomy-kind-notice + orch-role":                                          1,
	"autonomy-verdict-info + autonomy-verdict-operator + autonomy-verdict-orch": 1,
	"autonomy-verdict-operator + autonomy-verdict-orch":                         1,
	"beam-template-describe + landing-template-describe":                        1,
	"bouncer-fragment-decide-capped + bouncer-fragment-decide-open":             1,
	"bouncer-fragment-parent-review + burler-parent-consolidation":              1,
	"bouncer-template-judge + bouncer-template-seed + harden-template-seed":     2,
	"bouncer-template-judge + bouncer-template-seed":                            1,
	"burler-fix-self-check + twill-directive":                                   3,
	"burler-template-assist-reviewer + burler-template-assist-reviewer-fanned + burler-template-reviewer + burler-template-reviewer-assisted": 2,
	"burler-template-assist-reviewer + burler-template-assist-reviewer-fanned":                                                                2,
	"burler-template-reviewer + burler-template-reviewer-assisted":                                                                            4,
	"darn-fragment-make-change + darn-fragment-make-change-gated":                                                                             1,
	"darn-template-write + drift-template-expect + loom-template-ahead-check":                                                                 1,
	"friction-directive-implementer + friction-directive-interview + friction-directive-orchestrator":                                         2,
	"friction-directive-implementer + friction-directive-orchestrator":                                                                        1,
	"gatefix-body-darn + gatefix-body-guards":                                                                                                 1,
	"gatefix-body-discussion + gatefix-body-plan":                                                                                             2,
	"loom-block-plan-cards + loom-plan-spec":                                                                                                  2,
	"loom-fragment-parts-light + loom-fragment-parts-medium":                                                                                  1,
	"loom-fragment-self-check-discussion + loom-fragment-self-check-plan":                                                                     3,
	"loom-rubric-code-review + loom-rubric-code-review-brief + loom-rubric-discussion-review + loom-rubric-plan-review":                       1,
	"loom-rubric-code-review + loom-rubric-discussion-review + loom-rubric-plan-review":                                                       2,
	"loom-template-arbiter + shed-template-tackler":                                                                                           1,
	"loom-template-discussion + loom-template-discussion-advisor":                                                                             1,
	"loom-template-part-writer + loom-template-parts + loom-template-parts-chair":                                                             1,
	"loom-template-part-writer + loom-template-parts-chair + loom-template-plan":                                                              1,
	"loom-template-part-writer + loom-template-parts-chair":                                                                                   1,
	"loom-template-part-writer + loom-template-plan":                                                                                          1,
	"loom-template-parts-chair + loom-template-plan":                                                                                          1,
	"orch-role-beams + orch-role-intake + orch-role-triage":                                                                                   1,
	"pattern-directive-fixer + pattern-directive-judge":                                                                                       1,
	"plugins/ly/skills/distill/SKILL.md + plugins/ly/skills/refresh/SKILL.md":                                                                 1,
	"seat-directive-assistant + seat-directive-assistant-fanned":                                                                              2,
	"seat-directive-chair + seat-directive-writer-chair":                                                                                      1,
	"shed-template-driver-notify + shed-template-driver-notify-watched":                                                                       2,
	"twill-writer-fork + twill-writer-fork-gated":                                                                                             8,
	"weaver-body-verify-fix + webster-body-verify-fix":                                                                                        3,
	"weaver-template-batch + webster-body-implementer":                                                                                        1,
}
