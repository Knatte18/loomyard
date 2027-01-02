# A hub of one repository

`lym fabric clone --single-repo` keeps the records and the board in your project's own repository.
Everyone who can read the project can read them.

## Where they lie

- The records and the board are under `refs/lym/heads/` and `refs/lym/tags/`, and the board is the branch `main` there.
- The archive tags of removed code branches are under `refs/lym/code-tags/`.
- On another machine, a plain `lym fabric clone <project-url>` joins such a hub.

## Hazards

- GitHub's branch and tag lists do not show `refs/lym/`.
- Branch protection and rulesets do not cover `refs/lym/`.
- A `git push --mirror` from either store deletes the other's refs on origin.
- A `git clone --mirror` carries the records along with the code.
- A bare `git push` in the records store pushes every local tag into the namespace.
- `--single-repo` over the code repository of an existing two-repository hub starts a separate hub.
