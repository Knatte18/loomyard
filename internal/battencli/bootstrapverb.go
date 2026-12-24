// bootstrapverb.go declares batten's bootstrap-verb capability constant.

package battencli

// BootstrapVerb records that batten has no bootstrap verb.
//
// The empty value is the declaration, not an unfilled placeholder.
// batten has no `lym batten start`, so the driver of `lym batten run <slug>` is the process the operator typed,
// and there is no spawn seam to branch on a seed's driver.
// The value changes only once batten grows a bootstrap verb,
// and at that point `driver: llm` becomes supportable for batten.
const BootstrapVerb = ""
