# Setting up a Go hub

This guide sets a hub up so that its gate runs `go test` over the packages a change reaches,
and over the whole module before a task lands.
The hub's side is its `gate.yaml`, `language.yaml` and `lenses.yaml`, which the operator sets from the prime.
The preset fits a repository with its `go.mod` at the worktree root.
The machine needs the Go release that `go.mod` names.

## The preset

`lym config preset go`, run from the hub's prime, writes this guide's setup into the hub's config,
replacing the value of each key it names.
For a hub that has another language, see [the languages page](README.md#setting-up-a-hub-of-several-languages).

For a module in a folder of its own, set the folder after the preset.
With no `go.mod` at the worktree root, the tier then runs whole on every change that is not inert:

```
lym config gate --layer default --set tiers.tier0.dir=backend
```

## The go scoper

A computed or `--base` scope of a tier of the `go` row is the packages that hold a changed file,
and every package whose build or tests import one of them.
A change runs every tier whole, naming the reason, when:

- there is no `go.mod` at the worktree root;
- it touches a `go.mod` or a `go.sum`;
- it touches a file under no package, unless the file is inert or ends in `.md`;
- the base commit is missing or no ancestor of `HEAD`, or `go list` fails.

A module nested in the root module runs too when the root's `go.mod` replaces it with its path inside the repository.
In a hub of several languages, see also [what a change runs](README.md#what-a-change-runs-in-each-language).

## Tiers

```yaml
tiers:
  tier0:
    about: the tests of the packages a change reaches under go test
    command: go test -json {targets} {args}
    all_targets: ./...
    counter: go-json
    timeout_min: 20
```

- The counter `go-json` reads the events `-json` prints, so keep the option.
- The preset sets no build step: `go test` compiles every package it is given, one with no test included.
- A call picks tests by name after `--`, as in `lym gate test ./internal/x -- -run TestName`.
- Every run executes the tests anew.
  `gate.tiers.<tier>.test_cache` set to true lets Go reuse the results of unchanged packages.
- `go test` stops a package's tests after 10 minutes.
  A project with slower ones adds `-timeout` to the command, and raises `timeout_min` with it.

## The other keys

- `gate.gates.weave` has scope `diff`, and the template's other keys keep the whole suite to the landing gates.
- `gate.inert_paths` is `["*.md", "docs/*"]`.
  A matched file that a test may read [counts all the same](README.md#inert-files-a-test-may-read).
- `gate.refuse_raw` is `[go test]`, so an agent's raw run is refused and steered to `lym gate test`.
- `language.skills` is `[scribe:golang-code, scribe:golang-testing]`, and `lenses.lens_set` is `go`.
