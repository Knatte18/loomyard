// Package sourceformat rewrites source files to their language's canonical formatting,
// so no agent spends a turn on formatting and no gate checks it.
//
// # Formatters
//
// A file's extension picks its language row, and the row's formatter kind picks the formatter.
// Each kind is a formatter alone, never a linter or a lint fix:
// a formatter keeps the code's behaviour, while a lint fix such as import sorting can change it.
// The one exception is C#, whose raw and verbatim strings keep the line breaks of the source:
// a formatter that sets another line break, as an `.editorconfig` can ask, changes their values.
//
//   - `go-format` rewrites a Go file to its go/format form and needs no `gofmt` binary.
//   - `ruff-format` runs `ruff format`:
//     each file takes the ruff in the `.venv` beside the nearest `pyproject.toml` above it that has one,
//     else the one in the worktree root's `.venv`.
//     A project takes the ruff on PATH when no `pyproject.toml` above the file has a `.venv` beside it.
//   - `node-package` runs the formatter the worktree's package manifest declares:
//     prettier, else Biome's formatter, from the worktree's `node_modules`; a manifest that declares neither formats nothing.
//   - `dotnet-whitespace` runs `dotnet format whitespace` in folder mode, which changes only whitespace.
//   - `rustfmt` runs `rustfmt` over the crates `cargo metadata` names, and rewrites a file only when `cargo fmt` would.
//     Each file takes the edition of its crate, and the config rustfmt finds from the crate's root file.
//     A file that is no crate's root file and that no crate declares as a module is left alone,
//     as is a module skipped where it is declared.
//     A crate that does not parse is left alone,
//     with a note when a requested file is its root file or lies in its package's directory.
//     A formatting rustfmt completes while it reports a fault is written, with no note.
//
// A program comes from the worktree's own environments or from PATH, as its kind says; nothing is downloaded.
// `dotnet`, `cargo` and `rustfmt` always come from PATH.
// The repository's own formatter config decides the style.
// A file that the project's ruff, prettier or Biome config excludes is left alone.
// prettier and Biome run from the worktree root.
// So prettier's exclusions are those of the `.prettierignore` there, and Biome 1's those of the config there.
// Biome 2 also applies a nested config, and ruff applies the config nearest each file.
// A file in rustfmt's `ignore` list is left alone where rustfmt applies the list, which only a nightly does.
// So is a C# file that an `.editorconfig` marks as generated code.
// A file of any language under a `testdata` directory is a fixture a test reads, so it is never rewritten.
// A missing program skips the files it would format, and the outcome names the skip.
// A program that fails leaves its files as it left them and adds a note, save where `rustfmt` above says otherwise.
// Formatting never fails its caller.
// Every program run has a timeout.
// A program whose files are too many for one command runs several times, each over some of them.
//
// # The format step
//
// Step formats the files a branch changed since a base.
// It runs only on a clean worktree and commits every rewritten file in one commit.
// A rewrite it cannot commit is put back.
// So is a tracked source file a program rewrote without being asked.
// It records the tree before that commit and the tree after it in the formatted-trees record.
// With the record, a pass of the earlier tree carries to the later one:
// the two differ by formatting alone, and a formatter keeps behaviour.
// A formatting that changed the text of a C# string literal is committed and not recorded, so no pass carries over it.
// The whole text counts, so a changed layout in an interpolation hole does too.
// The record keeps the pairs written last and never refuses a key it does not know.
//
// # Other rewrites
//
// A step that rewrites source files by other means than a formatter is no part of this package.
// Tool and Rewrite serve such a step: the runs of its program, and the commit that carries a pass over.
// A caller of Rewrite has checked that its rewrite keeps behaviour, string literals aside, which Rewrite checks.
package sourceformat
