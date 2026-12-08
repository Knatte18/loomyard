# PATTERN-closed-area

A hub that runs in a closed area is booted by its supervisor,
and the confinement that fences the area is tenter's, never lym's own code.

## Closed area

Rule: Running a hub in an area: supervisor-booted; tenter confines, lym handing it its whole grant list as rules and holding no Landlock or seccomp code; grants set by `areaengine`; a narrowed task session starts no hub-wide daemon; host exits are supervisor verbs.

- Confinement by tenter: the launcher and each attach client restrict themselves with `tenter.Restrict`,
  over the rules `areaengine.Ruleset` builds and the supervisor hands them.
  tenter grants nothing of its own, so those rules are everything the area reaches,
  and lym names its access by tenter's access names, never by a Landlock right.
- Grants set by `areaengine`: the area's grants come from lym geometry, the area file and the hub's grant list.
  What the area reaches outside the hub beyond lym's own layout is an entry of the grant list, never a path in code:
  the template holds the defaults, and the hub's grant list file beside its area file, outside the hub, adds grants by name.
  Only `lym config area` from a host shell writes that file, so no process inside an area widens its area's reach.
- No hub-wide daemon: a session narrowed to its pair starts no daemon that needs more than its pair and the Bolt checkout.
  Every process the session starts inherits its narrowed domain,
  so such a daemon would serve the whole hub from one pair's folders and could not reach the hub's tmux socket.
  `hubgeom.RefuseHubDaemonFromNarrowedSession` refuses the start, which `TestNarrowedSession` in `internal/hubgeom` holds;
  `runpusher` starts only the session's own pair's pusher, which its `TestStart` holds.
