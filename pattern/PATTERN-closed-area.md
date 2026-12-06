# PATTERN-closed-area

A hub that runs in a closed area is booted by its supervisor inside one Landlock ruleset,
and a task session inside that area may narrow the ruleset's domain to its own pair.

## Closed area

Rule: Running a hub in an area: supervisor-booted; one Landlock ruleset per hub bars connects, grants set by `areaengine`; a task session narrows to its pair only via `lym area session`, minus the hub's tmux socket, and starts no hub-wide daemon; host exits are supervisor verbs.

- Grants set by `areaengine`: the ruleset's grants come from lym geometry and the area file.
- No hub-wide daemon: a narrowed session starts no daemon that needs more than its pair and the Bolt checkout.
  Every process the session starts inherits its narrowed domain,
  so such a daemon would serve the whole hub from one pair's folders and could not reach the hub's tmux socket.
  `hubgeom.RefuseHubDaemonFromNarrowedSession` refuses the start, which `TestNarrowedSession` in `internal/hubgeom` holds;
  `runpusher` starts only the session's own pair's pusher, which its `TestStart` holds.
