# Recorded pull request answers

Each `pull-*.json` is GitHub's answer to one read of a pull request, cut to the fields `headOf` reads.

Recorded 2026-12-16 from REST API version 2022-11-28 with:

```sh
gh api repos/<owner>/<repo>/pulls/<number> \
  --jq '{state, merged, html_url, title, body, head: {ref: .head.ref, repo: (if .head.repo == null then null else {full_name: .head.repo.full_name} end)}}'
```

| Recording | Pull request |
|---|---|
| `pull-open.json` | `Knatte18/lym-test` 6 |
| `pull-fork.json` | `octocat/Hello-World` 11923 |
| `pull-merged-repository-gone.json` | `cli/cli` 9844 |
| `pull-closed.json` | `Knatte18/lym-test` 4 |

`Knatte18/lym-test` is no longer in use.
To record its two answers again, read `Knatte18/lym-sandbox` 2 for `pull-open.json` and 1 for `pull-closed.json`,
and set the expected heads in `TestHeadOf` to match.
