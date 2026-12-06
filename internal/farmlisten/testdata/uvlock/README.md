# Recorded uv.lock files

`tree-sitter-analyzer.uv.lock` is a cut of the `uv.lock` of github.com/aimasteracc/tree-sitter-analyzer
at commit 1bf410c7a6123b69c6d4cda46cfa1d5248b18ea5 (2026-10-23), which `uv lock` wrote with lock format `version = 1`, `revision = 5`.
The writing uv's own version is not recorded in the lock.
The cut keeps the header, the whole entries of the packages `mcp`, `networkx` (both versions), `psutil`, `pywin32` and `tomli`,
and the project's own entry.
Of the project's dependency lines it keeps those naming those packages, and of `mcp`'s the `pywin32` line.
It drops every other package entry and line, and the project's optional dependencies, development groups and metadata tables.
No line is changed.

`pydantic.uv.lock` is a cut of the `uv.lock` of github.com/pydantic/pydantic
at commit 10737eebc71a7d079cbd8f8522315c912e89a029 (2026-12-03), which `uv lock` wrote with lock format `version = 1`, `revision = 5`.
The cut keeps the header without its `[manifest]` table, the whole entries of the packages `linkify-it-py`, `markdown-it-py`, `mdformat`,
`mdit-py-plugins`, `mkdocs-llmstxt`, `mkdocs-material`, `email-validator`, `backrefs`, `coverage` and `tomli`, and the project's own entry.
It drops the dependency lines of `email-validator`, `linkify-it-py` and `markdown-it-py`, and of `mdformat`, `mdit-py-plugins`,
`mkdocs-llmstxt` and `mkdocs-material` all but one.
It drops the project's runtime dependencies, its `timezone` optional group, every dev group but `all`, its metadata tables,
and of the dev group `all` every line but those naming `coverage`, which asks for its extra `toml`, `mkdocs-llmstxt` and `mkdocs-material`.
Of `coverage` and `tomli` it keeps the wheels for CPython 3.11 on Linux x86_64 and aarch64 and the `py3-none-any` one.
No line is changed.
