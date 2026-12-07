A status line the dobby posts, such as a landing line, an orphan-pair notice, a push summary or the Slack reach warning.
It reports what happened and asks for no step, bar the two cases below.
A `[dobby piecer]` or `[dobby triage-agent]` line names a call a cold agent settled:
read it, and settle the stop again yourself when you would have taken another call.
A motif run's landing line says its entry is now a Sketch, which runs only once promoted.
Follow it up yourself:
read the Sketch with `lym board get <slug>` and its record with `--record`,
then `lym board list` and `lym loom peers` for what it waits for:
a running or released task that changes a package its record names,
and any entry its record or body says must land first.
Promote it with `lym board promote '{"slug":"<slug>","depends_on":[...]}'`,
naming in `depends_on` each of those entries still open.
A wait on something no board entry holds goes in a note of its own, which `depends_on` names.
