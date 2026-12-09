"""Read every fork fan in the Claude Code transcripts and report whether each fork's first request reused its parent's cache.

A fork's transcript opens with a copy of its parent's spawning message; its first own request follows.
A fork misses when that request reads less than half of the parent's spawning prompt from cache.

    python3 -I forkcache.py fans [--since YYYY-MM-DD] [--project DIR]
        tallies first and later forks by the cache lifetime they asked for, hit or miss, and lists each fan when --project is given
    python3 -I forkcache.py cost --from YYYY-MM-DD --to YYYY-MM-DD
        prices the window's one-hour subagent writes: the first-fork misses above a cache read,
        and every other one-hour write of a fork or other subagent above a five-minute write

Dates are UTC days of the message timestamp. A message counts once per message id.
"""
import argparse
import collections
import glob
import json
import os

ROOTS = [os.path.expanduser(p) for p in ("~/.claude/projects", "~/.claude-account1/projects", "~/.claude-account2/projects")]

# USD per million tokens: five-minute write, one-hour write, cache read; the rows of claudeengine/pricing.go.
PRICES = {
    "claude-opus-5-5": (5, 8, 0.20),
    "claude-sonnet-5-5": (2.5, 4, 0.20),
    "claude-haiku-5-5": (0.125, 0.20, 0.01),
}

# A first fork counts as a miss in the cost mode when it writes over this many tokens and reads under a fifth of its prompt,
# the same rule as the 2026-12-02 spend study.
MISS_WRITE_FLOOR = 50_000


def usage_of(line):
    """Return the usage fields of one assistant transcript line."""
    message = line.get("message") or {}
    usage = message.get("usage") or {}
    creation = usage.get("cache_creation") or {}
    read = usage.get("cache_read_input_tokens") or 0
    write_5m = creation.get("ephemeral_5m_input_tokens") or 0
    write_1h = creation.get("ephemeral_1h_input_tokens") or 0
    fresh = usage.get("input_tokens") or 0
    return {
        "id": message.get("id"),
        "model": message.get("model"),
        "timestamp": line.get("timestamp") or "",
        "ttl": line.get("promptCacheRequested"),
        "read": read,
        "write_5m": write_5m,
        "write_1h": write_1h,
        "prompt": read + write_5m + write_1h + fresh,
    }


def main_session_ttl(session_path):
    """Return the cache lifetime the main conversation of a session transcript asked for, or None."""
    if not os.path.exists(session_path):
        return None
    for raw in open(session_path):
        if '"promptCacheRequested"' not in raw:
            continue
        line = json.loads(raw)
        if not line.get("isSidechain"):
            return line.get("promptCacheRequested")
    return None


def read_subagent(path):
    """Return whether one subagent transcript is a fork, its copied spawning message, and its own assistant messages.

    A subagent that is no fork starts on its own context, so it has no spawning message and None stands in for it.
    """
    spawn = None
    own = []
    is_fork = False
    for raw in open(path):
        line = json.loads(raw)
        if line.get("type") == "fork-context-ref":
            is_fork = True
            continue
        if line.get("type") != "assistant":
            continue
        usage = usage_of(line)
        if is_fork and spawn is None:
            spawn = usage
            continue
        if spawn is None or usage["id"] != spawn["id"]:
            own.append(usage)
    return is_fork, spawn, own


def subagent_paths(project=None):
    """Yield every subagent transcript path, under one project directory when project is given."""
    for root in ROOTS:
        pattern = os.path.join(root, project or "*", "*", "subagents", "agent-*.jsonl")
        yield from glob.glob(pattern)


def collect_fans(since, project):
    """Group the forks spawned since a UTC day into fans keyed by session and spawning message."""
    fans = collections.defaultdict(list)
    for path in subagent_paths(project):
        is_fork, spawn, own = read_subagent(path)
        if not is_fork or spawn is None or not own:
            continue
        if spawn["timestamp"][:10] < since:
            continue
        session_path = os.path.dirname(os.path.dirname(path)) + ".jsonl"
        fans[(session_path, spawn["id"])].append((spawn, own[0]))
    return fans


def report_fans(args):
    fans = collect_fans(args.since, args.project)
    tally = collections.Counter()
    for (session_path, _), forks in sorted(fans.items(), key=lambda item: item[1][0][0]["timestamp"]):
        parent_ttl = main_session_ttl(session_path)
        forks.sort(key=lambda fork: fork[0]["timestamp"])
        for order, (spawn, first) in enumerate(forks):
            hit = first["read"] >= spawn["prompt"] / 2
            position = "first" if order == 0 else "later"
            tally[(parent_ttl, first["ttl"], position, hit)] += 1
            if args.project:
                print(f"{spawn['timestamp']} {position:5} parent {parent_ttl} fork {first['ttl']} "
                      f"parent prompt {spawn['prompt']:>7} fork prompt {first['prompt']:>7} "
                      f"read {first['read']:>7} write 5m {first['write_5m']:>7} write 1h {first['write_1h']:>7}")
    print("parent ttl  fork ttl  position  outcome  forks")
    for (parent_ttl, fork_ttl, position, hit), count in sorted(tally.items(), key=str):
        print(f"{str(parent_ttl):10}  {str(fork_ttl):8}  {position:8}  {'hit' if hit else 'miss':7}  {count}")


def report_cost(args):
    seen = set()
    totals = collections.defaultdict(collections.Counter)
    for path in subagent_paths():
        is_fork, _, own = read_subagent(path)
        parent_ttl = main_session_ttl(os.path.dirname(os.path.dirname(path)) + ".jsonl")
        for index, usage in enumerate(own):
            if usage["id"] in seen or not (args.start <= usage["timestamp"][:10] <= args.end):
                continue
            seen.add(usage["id"])
            if usage["model"] not in PRICES:
                continue
            price_5m, price_1h, price_read = PRICES[usage["model"]]
            row = totals[(usage["model"], parent_ttl)]
            is_miss = is_fork and index == 0 and usage["write_1h"] > MISS_WRITE_FLOOR and usage["read"] < usage["prompt"] / 5
            if is_miss:
                row["misses"] += 1
                row["miss tokens"] += usage["write_1h"]
                row["miss $ above a read"] += usage["write_1h"] * (price_1h - price_read) / 1e6
            else:
                row["other 1h tokens"] += usage["write_1h"]
                row["other 1h $ above a 5m write"] += usage["write_1h"] * (price_1h - price_5m) / 1e6
    for (model, parent_ttl), row in sorted(totals.items(), key=str):
        print(model, "parent", parent_ttl, {key: round(value, 2) for key, value in sorted(row.items())})


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    modes = parser.add_subparsers(dest="mode", required=True)
    fans = modes.add_parser("fans")
    fans.add_argument("--since", default="0000-00-00")
    fans.add_argument("--project", help="one project directory name under a config directory's projects/")
    fans.set_defaults(run=report_fans)
    cost = modes.add_parser("cost")
    cost.add_argument("--from", dest="start", required=True)
    cost.add_argument("--to", dest="end", required=True)
    cost.set_defaults(run=report_cost)
    args = parser.parse_args()
    args.run(args)


main()
