"""Measure which prompt-cache lifetime each Claude Code request asked for, where it switched, and what each choice cost.

Reads every transcript under the three config directories' `projects/`, main transcripts and the subagent transcripts
under `<session>/subagents/`, and keeps the assistant messages whose UTC day falls in the window.

    python3 -I ttlaudit.py [--from 2026-12-03] [--to 2026-12-09]

It prints, by role:
  - lifetimes: requests and cache-write tokens by the lifetime asked for, main conversation and subagents apart;
  - switches: main conversations whose lifetime changes;
    first forks whose one-hour request misses a five-minute parent;
  - subagent one-hour writes: their premium over a five-minute write, against the rewrites one hour saved;
  - main expiries: main-conversation requests that rewrite their prompt after a gap past five minutes,
    by what the session waited on, and the net of putting the role on one hour.

A message counts once per message id, main transcripts before subagent transcripts.
"""

import argparse
import collections
import datetime
import glob
import json
import os
import re

ROOTS = [os.path.expanduser(p) for p in ("~/.claude", "~/.claude-account1", "~/.claude-account2")]

# USD per million tokens: five-minute write, one-hour write, cache read; the rows of claudeengine/pricing.go.
# Fable 5.2 has no row there and is priced as Fable 5.1, as the 2026-12-02 spend study did.
PRICES = {
    "claude-fable-5-2": (12.5, 20, 0.25),
    "claude-fable-5-1": (12.5, 20, 0.25),
    "claude-opus-5-5": (5, 8, 0.20),
    "claude-sonnet-5-5": (2.5, 4, 0.20),
    "claude-haiku-5-5": (0.125, 0.20, 0.01),
}

FIVE_MINUTES = datetime.timedelta(minutes=5)
ONE_HOUR = datetime.timedelta(hours=1)

# The commit that gave forks their role's lifetime landed at this instant;
# a session launched before it keeps one-hour forks.
FORK_FIX = datetime.datetime(2026, 12, 9, 9, 9, 51, tzinfo=datetime.timezone.utc)

# A first fork misses when it writes over this many tokens at one hour and reads under a fifth of its prompt,
# the rule of the 2026-12-02 spend study and of forkcache.py's cost mode.
MISS_WRITE_FLOOR = 50_000

# A main-conversation request rewrites its prompt when it writes over this many tokens and over half its prompt.
REWRITE_FLOOR = 20_000


def role_of(title):
    """Return the role segment of a session title, its trailing number dropped, or "(untitled)"."""
    if not title:
        return "(untitled)"
    return re.sub(r"-\d+$", "", title.split(":")[-1])


def when_of(timestamp):
    return datetime.datetime.fromisoformat(timestamp.replace("Z", "+00:00"))


def read_requests(path, is_subagent):
    """Return the transcript's title, whether it is a fork, and its requests in order, one per message id.

    A request holds its first timestamp, model, asked lifetime, usage and the wait its tool calls started.
    A fork's first assistant message is the parent's spawning message, which is returned apart.
    """
    title = ""
    is_fork = False
    by_id = {}
    order = []
    spawn_id = None
    woke_by = ""
    compacted = False
    for raw in open(path, errors="replace"):
        if '"compact_boundary"' in raw or '"isCompactSummary":true' in raw:
            compacted = True
        if '"custom-title"' in raw:
            try:
                title = json.loads(raw).get("customTitle") or title
            except json.JSONDecodeError:
                pass
            continue
        if '"fork-context-ref"' in raw:
            is_fork = True
            continue
        if '"type":"user"' in raw and not woke_by:
            woke_by = typed_text(raw)
            continue
        if '"type":"assistant"' not in raw:
            continue
        try:
            line = json.loads(raw)
        except json.JSONDecodeError:
            continue
        if not is_subagent and line.get("isSidechain"):
            continue
        message = line.get("message") or {}
        mid = message.get("id")
        usage = message.get("usage")
        if not mid or not usage or message.get("model") in (None, "<synthetic>"):
            continue
        if is_fork and spawn_id is None:
            spawn_id = mid
        creation = usage.get("cache_creation") or {}
        request = by_id.get(mid)
        if request is None:
            request = {
                "id": mid,
                "when": when_of(line["timestamp"]),
                "model": message.get("model"),
                "ttl": line.get("promptCacheRequested"),
                "read": 0, "write_5m": 0, "write_1h": 0, "fresh": 0,
                "waits": set(),
                "calls": [],
                "woke_by": woke_by,
                "compacted": compacted,
                "spawn": mid == spawn_id,
            }
            by_id[mid] = request
            order.append(request)
            woke_by = ""
            compacted = False
        request["read"] = max(request["read"], usage.get("cache_read_input_tokens") or 0)
        request["write_5m"] = max(request["write_5m"], creation.get("ephemeral_5m_input_tokens") or 0)
        request["write_1h"] = max(request["write_1h"], creation.get("ephemeral_1h_input_tokens") or 0)
        request["fresh"] = max(request["fresh"], usage.get("input_tokens") or 0)
        for block in message.get("content") or []:
            if isinstance(block, dict) and block.get("type") == "tool_use":
                request["waits"].add(wait_kind(block))
                tool_input = block.get("input") or {}
                request["calls"].append(f"{block.get('name')}: {tool_input.get('command') or tool_input.get('description') or ''}"[:110])
    for request in order:
        request["prompt"] = request["read"] + request["write_5m"] + request["write_1h"] + request["fresh"]
    return title, is_fork, order


def typed_text(raw):
    """Return the opening of a user line's typed text, or "" for a tool result or an unreadable line."""
    try:
        content = (json.loads(raw).get("message") or {}).get("content")
    except json.JSONDecodeError:
        return ""
    if isinstance(content, str):
        return content[:110]
    for block in content or []:
        if isinstance(block, dict) and block.get("type") == "text":
            return block.get("text", "")[:110]
    return ""


def wait_kind(tool_use):
    """Name what a tool call makes the session wait on."""
    name = tool_use.get("name")
    command = (tool_use.get("input") or {}).get("command") or ""
    if name == "Bash":
        if "lym gate test" in command or "gate card-verify" in command:
            return "gate call"
        if "lym shuttle await" in command:
            return "shuttle await"
        if "--expect-reply" in command:
            return "creel post awaiting a reply"
        return "other Bash"
    if name in ("Agent", "Task"):
        return "subagent or fork"
    return "other tool"


WAITS = (
    "gate call", "shuttle await", "creel post awaiting a reply", "subagent or fork", "other Bash", "other tool",
    "turn end: re-prompt with gate findings", "turn end: creel mail", "turn end: Monitor event",
    "turn end: background subagent or command", "turn end: operator interrupt", "turn end: other typed message",
)


def wait_of(previous, current):
    """Name the wait between two requests: the first one's tool calls, or, when its turn ended, what started the next."""
    for kind in WAITS[:6]:
        if kind in previous["waits"]:
            return kind
    woke_by = current["woke_by"]
    if woke_by.startswith("Gate findings recorded"):
        return "turn end: re-prompt with gate findings"
    if "creel mail" in woke_by or woke_by.startswith("[creel]"):
        return "turn end: creel mail"
    if "Monitor event" in woke_by:
        return "turn end: Monitor event"
    if woke_by.startswith("<task-notification>"):
        return "turn end: background subagent or command"
    if woke_by.startswith("[Request interrupted"):
        return "turn end: operator interrupt"
    return "turn end: other typed message"


def money(x):
    return f"${x:,.2f}"


def mtok(n):
    return f"{n / 1e6:.1f}M"


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--from", dest="start", default="2026-12-03")
    parser.add_argument("--to", dest="end", default="2026-12-09")
    parser.add_argument("--list", default="", help="comma-separated roles whose expiries under one hour are listed one by one")
    args = parser.parse_args()
    listed = set(filter(None, args.list.split(",")))

    def in_window(request):
        return args.start <= request["when"].strftime("%Y-%m-%d") <= args.end

    seen = set()
    lifetimes = collections.Counter()
    main_switch_sessions = collections.Counter()
    expiries = collections.Counter()
    main_writes = collections.Counter()
    main_first = {}
    sessions_by_role = collections.Counter()
    titles = {}

    main_paths = []
    for root in ROOTS:
        main_paths += sorted(glob.glob(os.path.join(root, "projects", "*", "*.jsonl")))
    for path in main_paths:
        title, _, requests = read_requests(path, is_subagent=False)
        role = role_of(title)
        titles[path[: -len(".jsonl")]] = role
        if requests:
            main_first[path[: -len(".jsonl")]] = requests[0]["when"]
        kept = [r for r in requests if r["id"] not in seen]
        seen.update(r["id"] for r in kept)
        window = [r for r in kept if in_window(r) and r["model"] in PRICES]
        if not window:
            continue
        sessions_by_role[role] += 1
        if len({r["ttl"] for r in window}) > 1:
            main_switch_sessions[role] += 1
        for r in window:
            lifetimes[(role, "main", r["ttl"], "requests")] += 1
            lifetimes[(role, "main", r["ttl"], "5m")] += r["write_5m"]
            lifetimes[(role, "main", r["ttl"], "1h")] += r["write_1h"]
            price_5m, price_1h, price_read = PRICES[r["model"]]
            main_writes[(role, "write $")] += (r["write_5m"] * price_5m + r["write_1h"] * price_1h) / 1e6
            main_writes[(role, "1h premium $")] += (r["write_5m"] * (price_1h - price_5m)) / 1e6
        for previous, current in zip(kept, kept[1:]):
            if not in_window(current) or current["model"] not in PRICES:
                continue
            gap = current["when"] - previous["when"]
            if gap <= FIVE_MINUTES or current["compacted"]:
                continue
            written = current["write_5m"] + current["write_1h"]
            if written < REWRITE_FLOOR or written < current["prompt"] / 2:
                continue
            price_5m, price_1h, price_read = PRICES[current["model"]]
            band = "5m-1h" if gap <= ONE_HOUR else "over 1h"
            wait = wait_of(previous, current)
            expiries[(role, band, wait, "count")] += 1
            expiries[(role, band, wait, "tokens")] += written
            expiries[(role, band, wait, "$ above a read")] += written * (price_5m - price_read) / 1e6
            # Under one hour the same request would have read what it wrote,
            # but its own write would then cost the one-hour price, counted in the premium instead.
            if band == "5m-1h":
                main_writes[(role, "1h premium $")] -= written * (price_1h - price_5m) / 1e6
                if role in listed:
                    print(f"expiry {role} {os.path.basename(path)} {current['when']:%Y-%m-%d %H:%M} gap {gap} {wait} "
                          f"wrote {written} calls {previous['calls']} woke by {current['woke_by']!r}")

    misses = collections.Counter()
    subagent = collections.Counter()
    for root in ROOTS:
        for path in sorted(glob.glob(os.path.join(root, "projects", "*", "*", "subagents", "agent-*.jsonl"))):
            session = os.path.dirname(os.path.dirname(path))
            role = titles.get(session, "(untitled)")
            launched = main_first.get(session)
            launch = "launched before the fork fix" if launched is None or launched < FORK_FIX else "launched after the fork fix"
            _, is_fork, requests = read_requests(path, is_subagent=True)
            own = [r for r in requests if not r["spawn"] and r["id"] not in seen]
            seen.update(r["id"] for r in own)
            kind = "fork" if is_fork else "subagent"
            for index, r in enumerate(own):
                if not in_window(r) or r["model"] not in PRICES:
                    continue
                price_5m, price_1h, price_read = PRICES[r["model"]]
                lifetimes[(role, kind, r["ttl"], "requests")] += 1
                lifetimes[(role, kind, r["ttl"], "5m")] += r["write_5m"]
                lifetimes[(role, kind, r["ttl"], "1h")] += r["write_1h"]
                is_miss = is_fork and index == 0 and r["write_1h"] > MISS_WRITE_FLOOR and r["read"] < r["prompt"] / 5
                if is_miss:
                    misses[(role, launch, "count")] += 1
                    misses[(role, launch, "tokens")] += r["write_1h"]
                    misses[(role, launch, "$ above a read")] += r["write_1h"] * (price_1h - price_read) / 1e6
                else:
                    subagent[(role, "1h tokens")] += r["write_1h"]
                    subagent[(role, "1h premium $")] += r["write_1h"] * (price_1h - price_5m) / 1e6
                if index > 0:
                    gap = r["when"] - own[index - 1]["when"]
                    if FIVE_MINUTES < gap <= ONE_HOUR and r["ttl"] == "1h" and r["read"] > r["prompt"] / 2:
                        subagent[(role, "reads kept by 1h")] += 1
                        subagent[(role, "1h saved $")] += r["read"] * (price_5m - price_read) / 1e6

    print("## lifetimes: role, request kind, lifetime asked: requests, 5m write tokens, 1h write tokens")
    keys = sorted({k[:3] for k in lifetimes if len(k) == 4}, key=str)
    for key in keys:
        print(*key, lifetimes[key + ("requests",)], mtok(lifetimes[key + ("5m",)]), mtok(lifetimes[key + ("1h",)]), sep=" | ")
    print()
    print("## main conversations whose lifetime switches, by role:", dict(main_switch_sessions) or "none")
    print("## sessions in the window by role:", dict(sorted(sessions_by_role.items())))
    print()
    print("## first-fork misses: role, launch, count, tokens, $ above a read")
    for role, launch in sorted({k[:2] for k in misses}):
        print(role, launch, misses[(role, launch, "count")], mtok(misses[(role, launch, "tokens")]),
              money(misses[(role, launch, "$ above a read")]), sep=" | ")
    print()
    print("## subagent one-hour writes past the misses: role, tokens, premium over 5m, reads one hour kept, their saving")
    for role in sorted({k[0] for k in subagent}):
        print(role, mtok(subagent[(role, "1h tokens")]), money(subagent[(role, "1h premium $")]),
              subagent[(role, "reads kept by 1h")], money(subagent[(role, "1h saved $")]), sep=" | ")
    print()
    print("## main expiries: role, gap band, wait, count, tokens, $ above a read")
    for role, band, wait in sorted({k[:3] for k in expiries}):
        print(role, band, wait, expiries[(role, band, wait, "count")], mtok(expiries[(role, band, wait, "tokens")]),
              money(expiries[(role, band, wait, "$ above a read")]), sep=" | ")
    print()
    print("## one hour for the main conversation: role, write $, rewrites saved, premium, net saving")
    for role in sorted({k[0] for k in main_writes}):
        saved = sum(expiries[(role, "5m-1h", wait, "$ above a read")] for wait in WAITS)
        premium = main_writes[(role, "1h premium $")]
        print(role, money(main_writes[(role, "write $")]), money(saved), money(premium), money(saved - premium), sep=" | ")


main()
