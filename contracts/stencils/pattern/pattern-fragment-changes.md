<!-- This is the declared-changes fragment of a PATTERN directive.
     internal/pattern.Directive reads it through stencilstore.Read when the caller passes declared changes.
     It strips this banner and fills the pattern_change_list marker with the declared bullet lines joined by newlines.
     The result fills the optional pattern_changes marker of the role's directive stencil.
     This file declares only that marker, and the marker is required. -->

### Declared PATTERN changes

This task declares these changes to PATTERN entries, and its own diff makes them, bar those of local entries:

{{.pattern_change_list}}

- A local entry is one `PATTERN.local.md` holds and `PATTERN.md` lacks, and any entry of a repository that has `PATTERN.local.md` and no `PATTERN.md`. No step and no commit of the task makes its change: the task's landing writes the declared text.
- An entry listed here is followed and judged by its listed new text, never by the overview's current text.
- An entry listed as `background` keeps its rule line, and its background is read with the first quoted text replaced by the second. Only a local entry is listed so.
- An entry listed as `removes` no longer binds.
- A departure from a listed entry cites the listed text.
- Only the entries listed here are judged by their listed text; every other entry is judged by the overview's current text.
