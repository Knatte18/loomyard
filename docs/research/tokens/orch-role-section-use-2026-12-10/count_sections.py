"""Count how often orch sessions acted on each section of the orch role.

Reads Claude Code transcripts (JSONL) given on the command line, keeps entries on or after a cut-off timestamp,
and counts per section:
- actions: assistant tool calls or reply texts matching the section's signatures;
- triggers: creel mails that reach the orch and that the section tells it how to handle, deduplicated by mail id.
Prints a table per session and in total.
"""

import json
import re
import sys
from collections import Counter, defaultdict

CUTOFF = sys.argv[1]
FILES = sys.argv[2:]

# Action signatures: matched against an assistant Bash command, Agent prompt, Write path, or reply text.
ACTIONS = {
    "intro: lym help": [r"lym help index", r"lym [a-z ]+--help"],
    "side files: read role-*.md": [r"role-[a-z-]+\.md"],
    "run loop: release": [r'set-status .*"status":\s*null'],
    "run loop: queue": [r"lym board queue"],
    "run loop: batten run": [r"lym batten run "],
    "run loop: loom resume": [r"lym loom resume"],
    "run loop: pause/goto": [r"lym batten pause", r"lym batten goto"],
    "run loop: cancel": [r"lym batten cancel"],
    "investigating: status read": [r"lym batten status", r"lym loom status"],
    "investigating: fork": [r"^AGENT:"],
    "investigating: pane/log": [r"capture-pane", r"journalctl"],
    "pull request: pr-continue": [r"pr-continue"],
    "knock-offs: relay": [r"\[operator\] knock-off"],
    "holding: hold": [r"tender pause \S+ --hold", r"\[operator\] held"],
    "holding: lift": [r"lym tender resume"],
    "raddle approval: split ready": [r"\[operator\] split ready"],
    "slack: post": [r"creel post [^\n]*:SLACK"],
    "after landing: promote": [r"lym board promote"],
    "after landing: land_notice": [r"land_notice"],
    "after landing: adopt": [r"lym adopt"],
    "board: decision add": [r"lym loom decision add"],
    "board: decision rule": [r"lym loom decision rule"],
    "board: decision replace": [r"lym loom decision replace"],
    "board: upsert": [r"lym board upsert"],
    "board: parked": [r'"parked"'],
    "board: lane": [r'"lane"'],
    "board: decision note title": [r"Decision for [a-z0-9-]+:"],
    "working: fabric add": [r"lym fabric add"],
    "working: ide": [r"lym ide", r"open_ide"],
    "working: beam start/status": [r"lym beam start", r"lym beam status"],
    "working: codex": [r"(?i)codex"],
    "working: attach command": [r"lym reed attach"],
    "messaging: creel post": [r"lym creel post"],
    "messaging: reply": [r"creel post --reply"],
    "messaging: creel read/inbox": [r"lym creel read", r"lym creel inbox"],
    "messaging: remote control": [r"rc-on", r"remote-control"],
    "messaging: other hub": [r"lym creel hubs", r"creel post (?:--expect-reply )?lyt:"],
    "notes: orch note": [r"^WRITE:.*note"],
    "notes: handoff": [r"handoff\.md"],
    "why: --why or why key": [r"--why", r'"why"'],
}

# Trigger signatures: matched against the text after a creel mail's sender.
TRIGGERS = {
    "autonomy mail": r"^\[autonomy\]",
    "notice: batten": r"^\[batten notice\]",
    "notice: dobby": r"^\[dobby notice\]",
    "notice: run watch": r"^\[run watch\]",
    "notice: dobby chase": r"^\[dobby chase\]",
    "notice: dobby nudge": r"^\[dobby nudge\]",
    "notice: dobby triage": r"^\[dobby triage\]",
    "notice: knock-off line": r"^\[operator\] knock-off",
    "raddle approval line": r"^raddle: the proposal",
    "landing line": r"(?i)landed|landing",
    "loom request mail": r"^\[(?:discussion-review|code-review|drift-judge) request\]|\[row reached\]",
    "hold notice": r"(?i)hold notice|is held",
    "settle: operator": r"settle: operator",
}

MAIL = re.compile(r'\[creel\] #(\d+) from "([^"]+)": (.*)')


def texts_of_assistant(message):
    for part in message.get("content", []):
        if not isinstance(part, dict):
            continue
        if part.get("type") == "text":
            yield part.get("text", "")
        elif part.get("type") == "tool_use":
            inp = part.get("input", {})
            name = part.get("name")
            if name == "Bash":
                yield inp.get("command", "")
            elif name == "Agent":
                yield "AGENT:" + inp.get("description", "")
            elif name == "Write":
                yield "WRITE:" + inp.get("file_path", "")
            elif name == "Read":
                yield inp.get("file_path", "")


def walk_strings(value):
    if isinstance(value, str):
        yield value
    elif isinstance(value, list):
        for item in value:
            yield from walk_strings(item)
    elif isinstance(value, dict):
        for item in value.values():
            yield from walk_strings(item)


def count_file(path):
    actions = Counter()
    triggers = Counter()
    seen_mail = set()
    for line in open(path, encoding="utf-8", errors="replace"):
        try:
            entry = json.loads(line)
        except json.JSONDecodeError:
            continue
        if entry.get("timestamp", "") < CUTOFF:
            continue
        if entry.get("isSidechain"):
            continue
        if entry.get("type") == "assistant":
            for text in texts_of_assistant(entry.get("message", {})):
                for key, patterns in ACTIONS.items():
                    if any(re.search(p, text, re.M) for p in patterns):
                        actions[key] += 1
            continue
        for text in walk_strings(entry):
            for match in MAIL.finditer(text):
                mail_id, _sender, body = match.groups()
                if mail_id in seen_mail:
                    continue
                seen_mail.add(mail_id)
                for key, pattern in TRIGGERS.items():
                    if re.search(pattern, body):
                        triggers[key] += 1
    return actions, triggers


def main():
    total_actions = Counter()
    total_triggers = Counter()
    sessions_with = defaultdict(int)
    for path in FILES:
        actions, triggers = count_file(path)
        total_actions.update(actions)
        total_triggers.update(triggers)
        for key in actions:
            sessions_with[key] += 1
        for key in triggers:
            sessions_with[key] += 1
    print(f"sessions: {len(FILES)}")
    print("ACTIONS")
    for key in ACTIONS:
        print(f"{total_actions[key]:6d} {sessions_with[key]:3d}  {key}")
    print("TRIGGERS")
    for key in TRIGGERS:
        print(f"{total_triggers[key]:6d} {sessions_with[key]:3d}  {key}")


main()
