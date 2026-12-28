# `internal/configengine`

Loads, resolves and writes a module's YAML configuration under a base directory's `_lym/config/`.
It is the one place that knows the `_lym/` layout, and it enforces strict validation against a template.

## Layout

```
<anchor>/
├── _lym/
│   └── config/         git-TRACKED: the worktree layer's files, one <module>.yaml each
├── .lym/
│   └── config/         git-IGNORED: the local layer's <module>.local.yaml files
├── .env                git-IGNORED: local env values (KEY=value)

<hub>/_bolt/_lym/config/
└── <module>.yaml       hub-wide: one per hub (must match the module's template)
```

A module marked hub-wide in `configreg` (`Module.HubWide`) keeps one config file under the hub's board dir,
not one in each worktree's `_lym/config/`.

`Load` treats the base layer's directory as initialised when it holds `_lym/`.
Without it, `Load` returns an error wrapping `ErrNotInitialized` (messages under `FindBaseDir` below).
`LoadOrTemplate` resolves the caller's embedded template instead (see "Resolution model" below).
Resolution is **cwd-authoritative**: the cwd does **not** need to equal the git-repo root.

## Resolution model

`Dirs` tells the geometry:
`Anchor` is the reading worktree's anchor, and `Board` is the hub's board dir, empty standalone.
Both are told, never derived.
A per-worktree module stacks, lowest first, the template, the repo default, the worktree's tracked file
and the untracked local override;
a hub-wide module stacks the template, the hub file and the local override.
In a hub, a module with a machine key also stacks a machine file just below the local one,
and the prime has no worktree layer.
The package doc lists the layers in full.

**Two policies, one shared body:** `Load(dirs, spec)` is strict:
an absent base layer, `_lym/` directory or config file, is an error.
`LoadOrTemplate(dirs, spec)` degrades: either absence resolves the spec's template as the base.
Both read the base layer, stack the upper layers present, validate against the template,
and resolve environment variables, in the template fallback too.

**Flow (the strict path, shared by both entry points whenever a base file is present):**

1. Call `FindBaseDir` on the base layer's directory (`Board` when told, else `Anchor`) to check that `_lym/` exists there.
2. Read the base file (e.g., `_lym/config/loom.yaml`).
   If it is absent, `Load` returns an error naming the way forward for the file's kind, such as `lym config reconcile`;
   `LoadOrTemplate` takes the degrading path below.
3. Merge the present layers unexpanded in stack order,
   then fill in memory the template keys the merged stack lacks, via `yamlengine.FillMissing`.
   A shape mismatch or unparseable YAML returns an error naming the file and the key-path.
   A fill logs one `logger.Info` line (`configengine: filled missing keys from template`)
   with the module, the file and the filled key-paths;
   a hub's sparse base logs no fill, and neither does a name filled under a per-name map.
   No file is written;
   `lym config reconcile` stays the only writer of config files.
   Then run `yamlengine.MissingKeys(template, filled)` as a backstop:
   `FillMissing` never descends into lists,
   so this reports a template key missing inside a list element of mappings.
   The error names the file and the key-paths, without a reconcile hint,
   since reconcile carries lists whole and cannot add the key either.
4. Build the environment via `envsource.Build` on the expansion directory
   (`Board` for a hub-wide module, `Anchor` otherwise);
   it reads `.env` and overlays the OS env.
5. Resolve environment variables via `yamlengine.Resolve(filled, env)` (expands `${env:...}` markers).
6. Return the resolved bytes (see "What it returns" below).

**The degrading path (`LoadOrTemplate` only):**

`LoadOrTemplate` diverges from the flow above at exactly two points, each only on *proven* absence:
`errors.Is(err, ErrNotInitialized)` at step 1, and `os.IsNotExist(err)` at step 2.
It then takes the template as the base.
With upper layers present, it stacks them and runs steps 3-6 as under `Load`.
With none, it skips step 3 and resolves the template through steps 4-6.
Any other failure at either point, such as a stat error or a permission or IO read error,
propagates unchanged, as under `Load`.
A config file that exists but is invalid still errors as under `Load`;
only its *absence* degrades.

**Key properties:**

- **All defaults live in the template YAML file**, not in code.
  The template is embedded via `//go:embed` and passed to `Load`/`LoadOrTemplate` as the spec's template.
- **A key missing from the layer stack resolves to its template default.**
  A key-path is filled only if it is in the template, only with the template's own value,
  and only where the stack lacks the key and every ancestor it holds is a mapping.
  The fill is in memory.
- **Errors are strict on `Load`**: an absent base file, a shape mismatch,
  a template key missing inside a list element or an unset required env var
  is a hard error with a clear message naming the file and the problem.
  `LoadOrTemplate` errors on all of these except an absent base file, which resolves to the template.
- **Extra/stale keys in a default- or worktree-layer file are tolerated** by both entry points;
  the machine and local layers refuse them.
  A tolerated key's file is logged at Warn, once per file and key list in a process.
  The warning names how to remove the keys, for most keys a reconcile:
  `lym config reconcile --layer default --apply` from the hub's prime for a file under the board dir,
  `lym config reconcile --apply` for a worktree file.
- **A key present with an empty value counts as present** and is not flagged missing.

## Moved keys

A module that moves a key lists it in its `Spec.MovedKeys` table, the old name mapped to the new dotted path.
A layer holding an old name is refused on load as `key <module>.<old> was moved to <module>.<new>`,
and `Set` refuses to write one.
In every layer but the machine layer, the load refusal's way forward names that layer's reconcile command,
every reconcile moves such a key in the file, or drops it when it is null or its new path is set,
and `lym config <module> --unset <key>` removes it.
No reconcile touches a machine file.
The refusal there names `lym config <module> --layer machine --unset <old>` and then a `--set` of the new path,
in the machine layer when the new path is a machine key and in the hub's default layer otherwise.
[PATTERN-config-layers](../../pattern/PATTERN-config-layers.md) holds the rule for the move.

## Key names

A message, comment or doc names a key in full, `<module>.<dotted path>`, such as `loom.code.max_bounces`.
Go renders that name through `KeyName`, from named constants.

## Environment variable grammar

Config values use POSIX-style brace-delimited env markers:

- **`${env:NAME}`** (required): replaced with the value of `NAME` from the environment.
  An absent `NAME` is a hard error.
  A present but empty `NAME` gives the empty string.
- **`${env:NAME:-default}`** (optional): replaced with the value of `NAME` if present and non-empty;
  otherwise with the literal default text between `:-` and the closing `}`.
  The default is preserved verbatim, spaces and special characters included (no trimming, no quote-stripping).

**Interpolation:** Markers may appear inside a larger string:

```yaml
path: ${env:LYM_EXAMPLE_PATH:-../_bolt}/sub
url: https://${env:HOST:-localhost}:${env:PORT:-8080}
```

All markers in one value are expanded.
A value with no marker is a literal.

**No recursion or escaping:** Resolved text is never re-expanded.
There is no escape mechanism for a literal `${env:` or a literal `}` inside a default.

## `.env` loading

`envsource.Build(baseDir)` sources environment variables:
it reads `envsource.DotEnv(baseDir)` (typically `<cwd>/.env`) and overlays the OS environment.

- **Format**: `KEY=VALUE` lines, split on the first `=` only.
  Blank lines are skipped, and lines starting with `#` are comments.
- **Precedence: OS env wins.**
  A variable set in the process environment overrides the corresponding `.env` value.
- **If `.env` is absent**, only OS environment variables are used (no error).

## What it returns

Resolved YAML bytes (as returned by `yamlengine.Resolve`).
Each caller decodes them into its own config struct, with `Decode` unless it words decode errors itself;
a strict caller reads through `Load`, and a degrading caller through `LoadOrTemplate`.
Callers never see raw YAML or unexpanded tokens.

## Reconciling config files

`lym config reconcile --apply` from the code worktree reconciles all module configs against their templates.
The code worktree's `_lym` is a directory junction into its records sibling's `_lym`,
so that one command reaches the worktree's own and local config files;
no separate command in the records sibling is needed.
The files under the hub's board dir, which are the hub-wide modules' files and the per-worktree repo defaults,
are reconciled by `lym config reconcile --layer default`, applied from the hub's prime.
After a binary change, the hub reconcile also reconciles them.
The first start verb runs it, or the first verb outside `lym config` that loads the loom or arras config.
A `--set` or `--unset` of a `beam.autonomy_cells` entry also runs it
while the hub's `beam.yaml` uses the earlier names of the autonomy levels.

## The `_lym` token

[`internal/lymdirs` is the sole declarer](../../PATTERN.md) of the `"_lym"` token (`lymdirs.LymDirName`);
`internal/configengine` uses `lymdirs.LymDirName` like every other caller and does not declare or export the literal.
Every module joins its own private relative-path constant onto a `baseDir` directly
(e.g. `filepath.Join(baseDir, lymdirs.LymDirName, "plan")`), never onto a fused `"_lym/..."` literal;
see the per-segment join rule in [PATTERN-cwd-resolution](../../pattern/PATTERN-cwd-resolution.md).

## Exported functions

### `KeyName(module, path string) string`

Returns the full name of a config key, the module and the key's dotted path joined by a dot.

### `ConfigDir(baseDir string) string`

Returns `filepath.Join(baseDir, lymdirs.LymDirName, "config")`, the directory of the module configuration YAML files.

### `ConfigFile(baseDir, module string) string`

Returns `filepath.Join(ConfigDir(baseDir), module+".yaml")`,
a module's configuration file (e.g. `_lym/config/loom.yaml`).

### `StagingFile(baseDir, module string) string`

Returns `filepath.Join(baseDir, lymdirs.DotLymDirName, "config", module+".yaml")`.
This is the ephemeral `.lym` counterpart of `ConfigFile` at the mirrored subpath,
where an interactive edit works on a copy that is never tracked.

### `ConfigFileRel(module string) string`

Returns `filepath.Join(lymdirs.LymDirName, "config", module+".yaml")`.
This anchor-relative form builds records commit pathspecs; `ConfigFile`'s form is joined to the base.

### `FindBaseDir(cwd string) (string, error)`

Checks whether the given directory is an initialized Loomyard base directory.

**Behavior:** Checks strictly that `<cwd>/_lym` exists;
it never walks up to parent directories.
This is the cwd-authoritative model: the provided `cwd` must itself be initialized.

**Returns:** On success, `cwd` unchanged.
On failure, an empty string and an error.

**Error messages:**
- If `<cwd>/_lym` does not exist: `not initialized: _lym/ directory not found`.
  This error wraps the exported `ErrNotInitialized` sentinel;
  detect absence with `errors.Is(err, configengine.ErrNotInitialized)`, not by matching text.
- If stat fails for another reason, such as permission or IO: `stat _lym: <underlying error>`.
  It does not wrap `ErrNotInitialized`, since that failure is not absence.

**Note on error rewrapping:** Some strict callers of `Load` pass its error through `WithReconcileHint`,
which turns an `ErrNotInitialized` into `not initialized here; run "lym fabric reconcile"`
and returns any other error unchanged.
`WithReconcileHintForSession` does the same, and its message also says what a session refused that verb does.
`boardengine.LoadConfig` instead tests `errors.Is(err, configengine.ErrNotInitialized)`
and an absent file itself, and names the hub's `board.yaml`
in a message that starts `board config <path> not initialized; run "lym fabric reconcile"`.
Do not conflate:
- Raw `FindBaseDir` error: `not initialized: _lym/ directory not found`
- Strict-caller rewrapped: `not initialized here; run "lym fabric reconcile"`

### `Load(dirs Dirs, spec Spec) ([]byte, error)`

Loads and resolves a module's configuration from its layer stack under `dirs`.

**Behavior:** Follows the flow under "Resolution model" above.
A present file that fails to parse or resolve, or lacks a key inside a list element,
yields an error satisfying `ErrInvalid`.
`Decode` marks a failure to unmarshal the same way, and a caller marks its own validation failures with `MarkInvalid`.

**Error cases:**

- **Base config file absent:** an error naming the file and the way forward for its kind,
  such as `config file <path> not found; run "lym config reconcile"`.
- **Template key missing inside a list element:** `config file <path>: missing keys: <comma-separated key-paths>`,
  with no reconcile hint.
- **Shape mismatch against the template:** `config file <path>: <error naming the key-path>`.
- **Unset required env var:** `config file <path>: unset required env var "NAME"`.
- **Env build failure:** `config file <path>: build environment: <underlying error>`.
- **YAML syntax error:** `config file <path>: <parse/marshal error>`.

**Returns:** On success, the resolved YAML bytes.
On error, nil bytes and an error message.

### `LoadOrTemplate(dirs Dirs, spec Spec) ([]byte, error)`

Takes the same arguments and returns the same results as `Load`.
A provably absent base-layer `_lym/` directory or base file resolves the spec's template
through `envsource.Build` then `yamlengine.Resolve`;
see the "degrading path" under "Resolution model" above.
With no layer file present, the fill and `yamlengine.MissingKeys` are skipped,
since the bytes being resolved are the template.

**Error cases:** Those of `Load`, except that an absent config file or `_lym/` is no error.
With no layer file present, an error is keyed on the module: `<module> config template: <underlying error>`.

**Returns:** On success, the resolved YAML bytes: the on-disk config, or the resolved template on proven absence.
On error, nil bytes and an error message.

### `Set(dirs Dirs, spec Spec, layer Layer, pairs []yamlengine.KV) ([]string, error)`

Writes a list of key=value pairs into one layer of a module's config.
It is the non-interactive path of the `lym config <module> --set key=value` CLI, with no editor and no validation loop.

**Behavior:**

1. Checks that the layer applies and that `_lym/` exists at the layer's owner directory.
   Then scaffolds the file from the template when it is an absent standalone or seed-only base layer.
2. For a spec with `JSONEntries`, writes every layer through `yamlengine.SetEntries`, with no template key check.
   For a spec with an `EntryType`, writes every layer through `yamlengine.SetTypedEntries`,
   which takes any entry name and only the keys that type holds,
   and refuses a document that newly fails the spec's `CheckEntries`.
   Otherwise writes a standalone or seed-only base through `yamlengine.SetValues`,
   which validates every requested pair's key against the keys the template knows.
   When all keys are known, it applies the pairs and marshals the merged result.
   A hub's base layer and every layer above the base are sparse:
   only the keys set are written, through `yamlengine.SetSparse`, and nothing is scaffolded.
3. Through `SetValues` or `SetSparse`, rejects the whole call when any *requested* pair's key is unknown,
   removing a freshly scaffolded file and leaving an existing file untouched;
   see `internal/yamlengine`'s `SetValues` documentation for the full validation and preservation mechanism.
4. Checks a write to the local layer with `ValidateLocal`, one to the machine layer with `ValidateMachine`
   and one to a hub worktree file with `ValidateWorktree`.
   A hub worktree write may also not give the overlay selector a value other than the default file's.
   A refused write writes nothing.
5. Removes a freshly scaffolded file before returning any error, as `Edit` does on abort:
   a failed `--set` never leaves a new default-valued file on disk.

**Error cases:**

- **Not initialized:** Propagates `FindBaseDir`'s error.
- **Layer does not apply:** an error saying the layer of the module's config does not apply here.
- **Scaffold failure:** Propagates the underlying filesystem error.
- **Unknown config key(s):** `unknown config key(s): <requested keys> (known: <template's known keys>)`.
- **Key the entry type cannot hold:** `unknown config key <key>: <entry> holds no key <name>; it holds <keys>`,
  `unknown config key <key>: <name> holds one value, so no key lies under it`,
  or `config key "<key>" holds an empty segment: ...`.
- **Document newly fails `CheckEntries`:** `the <module> config would not load after this write: ...`,
  when a line of the check's error was not in its error before the write.
- **Read/write failure:** Propagates the underlying filesystem error.

**Returns:** On success, a nil error
and the sorted list of pre-existing top-level config keys not in the spec's template, which were preserved verbatim
(see `internal/yamlengine`'s `SetValues` documentation).
The list is nil/empty when there is no such key,
and always nil for a spec with `JSONEntries` or an `EntryType`.
On any error return, the returned `[]string` is always nil.

### `Unset(dirs Dirs, spec Spec, layer Layer, keys []string) error`

Removes dotted keys from one layer's file of a module, through `yamlengine.RemoveKeys`.
It is the non-interactive path of `lym config <module> --unset key`,
so a removed key's value resolves from the layers below and the template.
A key the template lacks, a retired key included, is removed like any other.
A mapping the removal leaves empty is removed with its key,
except an entry of one of the spec's `ListMaps`, which stays as an empty mapping.

**Error cases:**

- **Not initialized:** Propagates `FindBaseDir`'s error.
- **Layer does not apply:** an error saying the layer of the module's config does not apply here.
- **Absent file or key:** an error naming the file and `lym config <module> --resolved`; nothing is written.

### `Edit(dirs Dirs, spec Spec, layer Layer, edit EditorFunc) error`

Opens one layer's file of a module in an editor, validates the YAML syntax, and loops on a validation failure.
An absent base layer is scaffolded first:
the header for a hub's sparse base, the template for a standalone or seed-only one.
An absent layer above the base is scaffolded empty.
On abort it removes any scaffolded file and returns `ErrAborted`.
Validation is syntactic only,
except that a saved local override must pass `ValidateLocal`, a saved machine override `ValidateMachine`
and a saved hub worktree file `ValidateWorktree` and the overlay selector rule of `Set`.
A refused save is put back to its previous bytes, or removed when the call created the file.

### `EditPath(path, template string, edit EditorFunc) error`

The interactive edit of a config file at a told path, with no `_lym/` check.
It scaffolds an absent `path` from `template`, creating its parent directory,
then runs the editor and loops on a YAML parse error.
An unchanged unparseable save returns `ErrAborted`, and every abort removes a file `EditPath` itself scaffolded.
Validation is syntactic only.
