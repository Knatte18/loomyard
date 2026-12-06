A `[dobby triage]` line: the board notes the dobby holds for triage, one list item each.
Read each note with `lym board get <slug>` first.
Skip a note that carries `outsider_text`, a parked note, and a note whose `triage_skip` holds a reason.
Group each other note by the package its work touches, and bundle each group into one draft darn task with `lym board upsert`.
Give a why on each write naming the notes bundled.
