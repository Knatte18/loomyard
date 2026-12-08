# PATTERN-closed-area

A hub that runs in a closed area is booted by its supervisor,
and the confinement that fences the area lives in tenter, never in lym's own code.

## Closed area

Rule: Running a hub in an area: supervisor-booted; lym builds and applies no Landlock or seccomp restriction, the confinement is tenter's, and until lym calls tenter every area start refuses; grants set by `areaengine`; a narrowed task session starts no hub-wide daemon; host exits are supervisor verbs.

- No confinement in lym: a start reaches `areaengine.CheckConfinement`, which refuses while lym does not call tenter,
  so no hub runs in an area with no fence.
- Grants set by `areaengine`: the area's grants come from lym geometry, the area file and the area config's grant list.
  What the area reaches outside the hub beyond lym's own layout is an entry of `area.grants`, never a path in code:
  the template holds the defaults, and a hub's own `area.yaml` adds grants by name.
- No hub-wide daemon: a session narrowed to its pair starts no daemon that needs more than its pair and the Bolt checkout.
  Every process the session starts inherits its narrowed domain,
  so such a daemon would serve the whole hub from one pair's folders and could not reach the hub's tmux socket.
  `hubgeom.RefuseHubDaemonFromNarrowedSession` refuses the start, which `TestNarrowedSession` in `internal/hubgeom` holds;
  `runpusher` starts only the session's own pair's pusher, which its `TestStart` holds.
