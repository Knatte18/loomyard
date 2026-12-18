<!-- This is the channel a forward file's instruction names for putting an item to the operator
     where stopclass.OperatorReach answers board-and-slack: at full, where the operator is not assumed present.
     It holds no markers, and is read whole into the instruction's {{.reach}} marker
     by internal/relayengine and internal/autonomyengine. -->

Put the item to the operator in both of these places, each naming every entry and the exact commands the operator runs:

- on the board, one user note per entry, filed with `lym board upsert` with `"kind":"note"` and `"labels":["user"]`;
- on Slack, one keyless knock-off line per instruction, `[operator] knock-off <slug>:` with the first entry's slug,
  its body naming every entry, posted with `lym creel post` to `<shortname>:SLACK`.

Your chat or pane report does not count as putting the item to the operator.
