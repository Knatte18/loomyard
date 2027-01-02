<!-- This is the Loosened-Check commit trailer rule every session that commits code follows.
     Every brief of a session that commits code includes this fragment by name, with no pipeline,
     bar the darn writer's, which Go gives it for a run that may change more than its report.
     It declares no marker and no engine block. -->

## Loosened checks

A commit that widens or removes an assertion, tolerance or limit in a test that exists before your change records each one as a trailer line in the last paragraph of its commit message.
So does a commit that removes such a test or puts a skip in it:

`Loosened-Check: <test> — <what was loosened> — <measured cause>`

An assertion that moves to another test, on the same behaviour and no looser, is not removed and needs no line:
a test the commit renames or splits the old test into, in the same file, or a test in another file.
A test that moves to another file or takes another name needs no line either.
Write one line per check.
For a removed or skipped test, `<test>` is its name as the code spells it;
the path of a file there names every test of that file.
The cause is a measurement, such as the observed value that the old limit rejected, never "flaky" or "to make it pass".
For a removed test it is what made the test needless, such as the removed code it tested or the test that now covers it.
A session that forgot a line adds it in a later commit, with no change if need be, and never rewrites history.
`lym loom lost-checks` lists what your commits take away, and fails on each removed test and new skip that no line names:
run it after your last commit that touches a test.
It judges a moved or renamed test by likeness, so a test you rewrote under another name can be listed as removed;
give it a line that names the new test.
Code-Review, Drift and the run's Lost-Checks row read these lines, and the row halts the run on what the command fails on.
