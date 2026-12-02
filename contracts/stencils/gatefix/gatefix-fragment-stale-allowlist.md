<!-- This is the stale-allowlist rule every cold fixer that changes code follows.
     Each such fixer's job body includes this fragment by name, with no pipeline.
     It declares no marker and no engine block. -->

## A guard's stale allowlist entry

A guard or lint that checks the code against a list of allowed sites, such as an allowlist, an exemption table or a pinned path, fails when an earlier commit moved or renamed an allowed site.
Before you change code a guard flags, read the commits that touched the flagged file and the guard's list, with `git log -- <path>` and `git show <commit>`.
When a commit moved or renamed the site an entry names and kept its behaviour, update the entry to the site's new file or name, and change nothing in the code it allows.
Never change the behaviour of product code to satisfy a guard.
When you cannot tell whether the entry is stale or the guard caught a real fault, change neither: leave the failure, and name in your reply the entry, the code and the two ways to clear it.
