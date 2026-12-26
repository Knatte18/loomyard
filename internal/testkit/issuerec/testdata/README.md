# issuerec recordings

Each JSON file here is GitHub's answer to `issueEditsQuery` of `internal/hubissues/issueedits.go`, unchanged.
All were recorded on 2026-12-26 from GitHub's GraphQL API, which has no version, with
`gh api graphql -f query='<issueEditsQuery>' -f owner=<owner> -f name=<name> -F number=<number>`.

- `edited.json`: `cli/cli` issue 68.
- `unedited.json`: `Knatte18/lym-test` issue 5.
- `missing.json`: `cli/cli` issue 99999999, which does not exist.

`TestRepo_ReadsRealGitHub` in `internal/hubissues` compares what the package reads from `cli/cli` issue 68 with the recording.
