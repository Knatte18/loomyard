<!-- This is the one text of the `## Rename mechanic` section that a plan with a `Rename` card carries.
     loom-block-plan-cards includes it with the bare {{template "loom-fragment-rename-mechanic"}}, and loom-plan-spec names it.
     Its fenced section is the text internal/planparser writes into a joined plan, word for word.
     It declares no marker and no engine block. -->

### `## Rename mechanic` — reproduce verbatim when any card is type `Rename`

A `Rename` card's bullets are `` `old` -> `new` `` pairs.
A genuinely new file with no predecessor belongs in a separate `Create` card, never folded into a `Rename` pair.

```markdown
## Rename mechanic

1. For a file pair (both sides file self glyphs or paths), run `mv <old> <new>` and then `git add -- <old> <new>` FIRST, before any other change to the moved file.
2. Then make ONLY surgical edits (package declaration, imports, identifier
   retargeting) — no unrelated rewrites.
3. A genuinely new file with no predecessor belongs in a separate `Create` card, never folded
   into the `Rename` pair.
4. Never write the relocated file from scratch and delete the original — that loses
   git history exactly as an unstructured create+delete pair would.
5. For a symbol pair, run the hub's structure-aware rename tool the implementer prompt names (`language.rename_tools`), never a text or regex replace, then grep for zero remaining old-name references and confirm the symbol's doc comment opening names the new name.
```
