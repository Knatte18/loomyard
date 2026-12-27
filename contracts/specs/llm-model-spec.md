# LLM model-spec — provider/model/parameter notation

> **Status: Contract — pinned.** The notation every agent-spawning config in the stack uses to say *which* LLM runs a role: Weaver's ladder, burler reviewers and Bouncer judges, loom's producers. The plan itself is model-agnostic (see `contracts/stencils/loom/loom-template-plan.md`), so the config side needs a precise notation of its own. The registry loader and spec parser implement this spec.

## Grammar

```
<alias>[item,item,...]        where item is  <effort>  |  key=value
```

- The alias is one word, resolved via the [registry](#the-registry--modelsyaml).
- The bracket part is optional;
  the canonical short form is `model[effort]`, where the bare token in the bracket names the effort.
- The long form `effort=<level>` stays parseable and means the same as the bare token.
- A parameter other than effort, such as `v=4.5`, keeps its `key=value` spelling, since the short form names effort alone.

```yaml
implementer: sonnet                    # registry defaults apply
implementer: sonnet[high]              # override effort
reviewer:    opus[max]
```

**Escape form** for models not (yet) in the registry — no registry edit needed to try a new model id:

```
<provider>:<model-id>[item,item,...]        where item is the same shape as above
```

```yaml
implementer: claude:claude-sonnet-4-5[high]
```

## The registry — `models.yaml`

A dedicated config file, readable and editable on its own.
It resolves via `configengine.ConfigFile`, like all module config under `_lym/config/`.
Each entry maps an alias to:

- **engine** — which shuttle provider engine the alias requires (e.g. `claude`),
- **model** — the model string passed to that engine,
- **defaults** — values for optional parameters (effort, …) used when a spec's bracket doesn't set them.

```yaml
# models.yaml
sonnet:
  engine: claude
  model: sonnet          # provider-side alias — resolves to newest (see below)
  defaults:
    effort: medium
opus:
  engine: claude
  model: opus
  defaults:
    effort: high
```

An alias is added by hand, in the editor, or with `lym config models --set`:

```
lym config models --set 'opus48={engine: claude, model: claude-opus-4-8, defaults: {effort: high}}'
lym config models --set opus48.defaults.effort=max
lym config models --unset opus48
```

**Built-in fallback:** Go ships a built-in default set of aliases for the claude and codex engines,
so everything works with **no file present**,
and a hub whose operator-owned `models.yaml` predates an alias still resolves it.
The Claude built-ins carry **no parameter defaults**;
operator defaults (e.g. `effort`) live only in the seeded `models.yaml`.
The Codex built-ins carry `effort: medium`, so a Codex spec that names no effort never launches at the provider's own default.
`models.yaml` overrides and extends the built-in set when it exists.

## Newest by default; pinning is deliberate

An alias tracks the **newest** model.
The registry passes the provider-side alias through, so there is no version-number maintenance treadmill.
The Claude CLI resolves `--model sonnet` to the newest Sonnet itself.
Pinning is always an active choice:

- **In the registry** — set an explicit model id, such as `model: claude-sonnet-5`.
  Use it to steer away from a fresh release you don't trust yet.
  It is one line in one file.
- **Per spec** — `sonnet[v=4.5]`.
  The provider engine translates the generic `version` param to its own id scheme.
  claudeengine's rule is generic over any bare single-word model value, not a closed alias list.
  An operator-added alias therefore translates on an old binary with no recompile:
  `sonnet` + `4.5` → `claude-sonnet-4-5`, `fable` + `5` → `claude-fable-5`.
  Combining `v=` with a full model id (one containing a dash, e.g. the escape form) is a hard error:
  the id already pins its own version, so a second pin is a contradiction.
  Provider naming conventions live in the provider engine only — see [Provider seam](#provider-seam).

**Reproducibility trade-off:** the same plan run a month apart may hit different models.
Mitigation: engines record the **resolved model id** in the run artifacts (RunDir).
Any historical run can then be reconstructed and, if needed, re-pinned.

## Precedence — whole-spec replacement

The most specific config layer that sets a role wins **as a unit**:

```
a segment's own key (e.g. loom.code.judge)  >  the shared key (loom.review.judge)  >  (unset)
```

There is **no per-parameter merging across layers** — a losing spec contributes nothing.
Within the winning spec: **bracket param > registry default**.

Example — which effort does the Code-Review judge run at?

```yaml
# models.yaml:         sonnet defaults effort=medium
# loom.review.judge:   sonnet[high]
# loom.code.judge:     sonnet
```

The segment set the role, so its spec wins whole.
`sonnet` has no bracket, so no effort is set and the effort comes from the registry default → **medium**.
The shared key's `[high]` is irrelevant because its entire spec lost.
Per-param merge is not done: a reader would need three files to know one param's value,
and a stale bracket in an old layer would leak in invisibly.

Sharp edge, by design: overriding a role in a higher layer **silently discards** the lower layer's bracket params.
In the example above, the shared key's `[high]` vanished.
If a param must survive your override, restate it in the winning spec.

## Fail loud

Unknown alias, unknown param key, unrecognized provider → loud rejection, never silent ignoring.
Same discipline as the plan `format:` check;
claudeengine hard-errors on an invalid `--effort` for the same reason.

## What is *not* a parameter

- **`context`** — context-window size is not tunable for Claude models.
  A role that needs a large window points at a model/variant that *has* one;
  how that variant is realized is the provider engine's business.
  Ollama-style `num_ctx` tuning is out of scope until a non-Claude engine exists.

## Provider seam

Registry data is provider-invariant (alias → engine name + model string + param defaults).
Everything provider-*specific* lives in the provider engine, per `PATTERN-shuttle-provider-seam`:
CLI flags, `version` id translation and large-window variant realization.
For Claude, that engine is `internal/shuttleengine/claudeengine`.

## Roles that use this notation

`weaver.ladder` in weaver.yaml holds one model-spec per rung.
A batch's first attempt runs on the first rung, each failed attempt climbs one, and a verify fixer runs on the next.
Stack-wide roles elsewhere (burler reviewers, Bouncer judges, loom producers) use the same notation,
each in its own config section.

loom.yaml and motif.yaml give the Bouncer judge and seed passes keys of their own, each a model-spec validated only when non-empty:

- A per-segment judge key (`motif.discussion.judge`, `loom.code.judge`) left empty takes `loom.review.judge`.
- A per-segment seed key (`motif.discussion.seed`, `loom.code.seed`) left empty takes `loom.review.seed`,
  and `loom.review.seed` left empty takes that segment's resolved judge.

arras.yaml gives the plan segment's Bouncer passes `arras.plan.judge` and `arras.plan.seed`,
each validated only when non-empty.
An empty `arras.plan.judge` takes `loom.review.judge`.
An empty `arras.plan.seed` takes `loom.review.seed`, and that left empty takes the segment's resolved judge.

`landing.fixer` is the model-spec of the merge fixer session that Finalize runs.
It also serves the fix review session Finalize runs over an over-cap fixer change, and defaults to `opus[high]`.
`landing.fixer_timeout_min` bounds one of the fixer's turns or the fix review session.
