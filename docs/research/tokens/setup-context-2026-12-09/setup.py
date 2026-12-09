"""Break a run session's setup context down by source, per role, from recorded transcripts.

The setup context is what a session holds when it starts its own work:
Claude Code's system prompt and tool schemas, the launch messages, the preloaded skill bodies
and the role's prompt file.
For each role the script takes the newest sessions of the window that read their prompt file,
splits each setup step's measured tokens over the sources that step added, in proportion to characters,
and prints the per-source tokens.
Over every run session of the window it also counts each role's sessions per run, main turns per session,
the tools each role called, and the sessions that loaded a skill their load request did not name.

    python3 -I setup.py [--from 2026-12-02] [--to 2026-12-09] [--per-role 2] [--hub loomyard]

The window is inclusive and in local dates of a session's first request.
"""

import argparse
import collections
import datetime
import glob
import json
import os
import re

ACCOUNT_ROOTS = [os.path.expanduser(p) for p in ('~/.claude', '~/.claude-account1', '~/.claude-account2')]
CWD_PATTERN = re.compile(r'/Code/([^/]+)-LYMHUB/([^/]+)')
MAIN_THREAD = 'repl_main_thread'
SKILL_LOAD = re.compile(r'Load these skills now, .* in this order: (.*)\. Do nothing else')
PROMPT_FILE = re.compile(r'/\.lym/shuttle/[^/]+/prompt\.md$')

# Phrases that open each part of lym's appended system prompt, in the order they appear.
APPEND_PARTS = [
    ('AskUserQuestion is unavailable', 'lym append: deny notices'),
    ('Lines starting with [creel]', 'lym append: creel trust'),
    ('Every subagent you spawn', 'lym append: subagent passage'),
]

# Sources that are no part of the setup: the session's own work done in the same turns.
WORK_PREFIX = 'work: '

# Attachments the transcript records for itself and the request does not carry.
TRANSCRIPT_ONLY_ATTACHMENTS = {'prompt_snapshot'}


def role_of(title):
    return re.sub(r'-\d+$', '', title.split(':')[-1])


def read_session(path):
    """Return the parsed records of one main transcript, or None when it is no run session."""
    records = []
    title = ''
    cwd = ''
    with open(path, encoding='utf-8') as f:
        for line in f:
            try:
                record = json.loads(line)
            except json.JSONDecodeError:
                continue
            if record.get('type') == 'custom-title':
                title = record.get('customTitle', '')
            if not cwd and record.get('cwd'):
                cwd = record['cwd']
            records.append(record)
    if title.count(':') != 2:
        return None
    m = CWD_PATTERN.search(cwd)
    if not m:
        return None
    return {'path': path, 'title': title, 'role': role_of(title), 'hub': m.group(1), 'worktree': m.group(2),
            'records': records}


def requests_with_usage(records):
    """Return (position, request, usage) for each main-thread request answered by a reply that reports usage."""
    found = []
    pending = None
    for position, record in enumerate(records):
        kind = record.get('type')
        if kind == 'api-request' and record.get('querySource') == MAIN_THREAD:
            pending = (position, record)
        elif kind == 'assistant' and pending is not None and record['message'].get('usage'):
            u = record['message']['usage']
            total = u.get('input_tokens', 0) + u.get('cache_creation_input_tokens', 0) + u.get('cache_read_input_tokens', 0)
            found.append((pending[0], pending[1], {'total': total, 'read': u.get('cache_read_input_tokens', 0),
                                                   'model': record['message'].get('model', '')}))
            pending = None
    return found


def message_blocks(message):
    content = message.get('content')
    if isinstance(content, str):
        return [{'type': 'text', 'text': content}]
    return content or []


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return '\n'.join(c.get('text', '') if isinstance(c, dict) else str(c) for c in content)
    return ''


def message_line_source(line, state):
    """Sort one line of message text, given the source of the line before it."""
    if line.startswith('Codebase and user instructions are shown below'):
        return 'instruction files: preamble'
    m = re.match(r'Contents of (\S+)', line)
    if m:
        path = m.group(1)
        if path.endswith('CLAUDE.local.md'):
            return 'instruction files: CLAUDE.local.md'
        if re.search(r'/\.claude[^/]*/CLAUDE\.md$', path):
            return "instruction files: user's global CLAUDE.md"
        return 'instruction files: ' + os.path.basename(path)
    if line.startswith("As you answer the user's questions"):
        return 'session context: preamble'
    if line == '# userEmail':
        return 'session context: email'
    if line == '# gitStatus':
        return 'session context: git status'
    if re.match(r'SessionStart:\w+ hook', line):
        return 'hook: SessionStart (scribe)'
    if line == '# Environment':
        return 'Claude Code: environment'
    if line.startswith('The following deferred tools are now available'):
        return 'Claude Code: deferred tool names'
    if line.startswith('The following MCP servers are still connecting') or line.startswith('# MCP Server Instructions'):
        return 'MCP server notices'
    if line.startswith('Available agent types'):
        return 'Claude Code: agent types'
    if line.startswith('The following skills are available'):
        return 'skill listing: header'
    if state.startswith('skill listing') and line.startswith('- '):
        name = line[2:].split(':')[0]
        return 'skill listing: scribe' if name == 'scribe' else 'skill listing: other'
    if line.startswith('While bypass permissions mode'):
        return 'Claude Code: bypass-mode note'
    if line.startswith("Today's date is"):
        return 'Claude Code: date'
    if line.startswith('Base directory for this skill: '):
        return 'skill body: ' + line.rstrip('/').split('/')[-1]
    if SKILL_LOAD.match(line):
        return 'lym: skill load request'
    if re.match(r'Read \S+/prompt\.md in full first', line):
        return 'lym: prompt pointer'
    if line.startswith('[creel]'):
        return WORK_PREFIX + 'creel mail'
    if line.startswith('<command-name>/color'):
        return 'lym: pane color'
    return state


def sort_text(text, default, rows):
    state = default
    for line in text.split('\n'):
        state = message_line_source(line, state)
        rows[state] += len(line) + 1


def sort_system(shape, rows):
    """Sort the system prompt into Claude Code's own text and the parts of lym's appended prompt."""
    for block in shape.get('system', []):
        text = block.get('text', '')
        cuts = sorted((text.find(phrase), source) for phrase, source in APPEND_PARTS if text.find(phrase) >= 0)
        if not cuts:
            rows['Claude Code: system prompt'] += len(text)
            continue
        rows['Claude Code: system prompt'] += cuts[0][0]
        for (start, source), following in zip(cuts, cuts[1:] + [(None, None)]):
            end = following[0]
            part = text[start:] if end is None else text[start:end]
            if end is None:
                # The append ends where Claude Code's closing paragraphs resume, after the subagent passage's paragraph.
                own, _, rest = part.partition('\n\n')
                rows[source] += len(own)
                rows['Claude Code: system prompt'] += len(rest)
            else:
                rows[source] += len(part)


def sort_tools(shape, rows):
    for tool in shape.get('tools', []):
        rows['tool schema: ' + tool.get('name', '?')] += len(json.dumps(tool))


def sort_message(message, tool_inputs, rows):
    role = message.get('role', '')
    for block in message_blocks(message):
        kind = block.get('type')
        if kind == 'text':
            sort_text(block.get('text', ''), WORK_PREFIX + role + ' text', rows)
        elif kind == 'tool_use':
            rows[WORK_PREFIX + 'assistant tool calls'] += len(json.dumps(block.get('input', {})))
        elif kind == 'thinking':
            rows[WORK_PREFIX + 'assistant thinking'] += len(block.get('thinking', ''))
        elif kind == 'tool_result':
            called = tool_inputs.get(block.get('tool_use_id'), {})
            text = text_of(block.get('content'))
            if PROMPT_FILE.search(called.get('file_path', '')):
                rows['prompt file'] += len(text)
            elif 'skill' in called:
                rows['lym: skill load request'] += len(text)
            else:
                sort_text(text, WORK_PREFIX + 'tool results', rows)
        else:
            rows[WORK_PREFIX + str(kind)] += len(json.dumps(block))


def launch_rows(records, first_position, first_request, shapes, tool_inputs):
    """Sort the first request: system prompt, tools and the launch messages before it."""
    rows = collections.Counter()
    shape = shapes.get(first_request.get('shapeHash'), {})
    sort_system(shape, rows)
    sort_tools(shape, rows)
    blobs = {r['hash']: r['message'] for r in records[:first_position] if r.get('type') == 'api-request-blob'}
    for h in first_request.get('tail', []):
        if h in blobs:
            sort_message(blobs[h], tool_inputs, rows)
    return rows


def step_rows(records, start, end, tool_inputs):
    """Sort what the transcript added between two requests: the replies, tool results and attachments."""
    rows = collections.Counter()
    for record in records[start:end]:
        kind = record.get('type')
        if record.get('isSidechain'):
            continue
        if kind in ('user', 'assistant'):
            sort_message(record['message'], tool_inputs, rows)
        elif kind == 'attachment':
            attachment = record.get('attachment', {})
            if attachment.get('type') in TRANSCRIPT_ONLY_ATTACHMENTS:
                continue
            sort_text(text_of(attachment.get('content', '')) or json.dumps(attachment),
                      WORK_PREFIX + 'attachment ' + str(attachment.get('type')), rows)
    return rows


def measure(session):
    """Return the setup steps and per-source tokens of one session, or None when it never read its prompt file."""
    records = session['records']
    shapes = {r['shapeHash']: r['shape'] for r in records if r.get('type') == 'api-request-shape'}
    requests = requests_with_usage(records)
    tool_inputs = {block.get('id'): block.get('input', {})
                   for r in records if r.get('type') == 'assistant'
                   for block in message_blocks(r['message']) if block.get('type') == 'tool_use'}
    prompt_result = skill_result = None
    for position, record in enumerate(records):
        if record.get('type') != 'user' or record.get('isSidechain'):
            continue
        for block in message_blocks(record['message']):
            if block.get('type') != 'tool_result':
                continue
            called = tool_inputs.get(block.get('tool_use_id'), {})
            if skill_result is None and 'skill' in called:
                skill_result = position
            if prompt_result is None and PROMPT_FILE.search(called.get('file_path', '')):
                prompt_result = position
        if prompt_result is not None:
            break
    if prompt_result is None or not requests or requests[0][1].get('shapeHash') not in shapes:
        return None
    prompt_at = next((i for i, r in enumerate(requests) if r[0] > prompt_result), None)
    if prompt_at is None:
        return None
    steps = [('launch', 0)]
    if skill_result is not None and skill_result < prompt_result:
        skills_at = next(i for i, r in enumerate(requests) if r[0] > skill_result)
        if 0 < skills_at < prompt_at:
            steps.append(('skills', skills_at))
    steps.append(('prompt', prompt_at))

    # Each step's tokens are measured; the sources it added share them in proportion to characters.
    tokens = collections.Counter()
    previous_total = 0
    previous_position = None
    for step, index in steps:
        position, request, usage = requests[index]
        if previous_position is None:
            rows = launch_rows(records, position, request, shapes, tool_inputs)
        else:
            rows = step_rows(records, previous_position, position, tool_inputs)
        chars = sum(rows.values())
        for source, count in rows.items():
            tokens[source] += (usage['total'] - previous_total) * count / chars
        previous_total = usage['total']
        previous_position = position
    first = requests[0][1]
    return {
        'session': os.path.basename(session['path'])[:8],
        'date': first.get('timestamp', '')[:10],
        'version': first.get('version', ''),
        'model': requests[0][2]['model'],
        'steps': {step: requests[index][2]['total'] for step, index in steps},
        'setup': sum(t for s, t in tokens.items() if not s.startswith(WORK_PREFIX)),
        'first_read': requests[0][2]['read'],
        'tokens': tokens,
    }


def tally(session):
    """Count one session's tool calls and the skills it loaded beyond its load request."""
    tools = collections.Counter()
    requested = None
    loaded = set()
    for record in session['records']:
        if record.get('isSidechain'):
            continue
        if record.get('type') == 'user' and requested is None:
            m = SKILL_LOAD.search(text_of(record['message'].get('content')))
            if m:
                requested = {s.strip() for s in m.group(1).split(',')}
        if record.get('type') == 'assistant':
            for block in message_blocks(record['message']):
                if block.get('type') == 'tool_use':
                    tools[block.get('name')] += 1
                    if block.get('name') == 'Skill':
                        loaded.add(block.get('input', {}).get('skill', ''))
    return tools, loaded - (requested or set())


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--from', dest='start', default='2026-12-02')
    parser.add_argument('--to', dest='end', default='2026-12-09')
    parser.add_argument('--per-role', type=int, default=2)
    parser.add_argument('--hub', default='loomyard')
    args = parser.parse_args()
    start = datetime.date.fromisoformat(args.start)
    end = datetime.date.fromisoformat(args.end)

    sessions = []
    tool_calls = collections.defaultdict(collections.Counter)
    tool_sessions = collections.defaultdict(collections.Counter)
    extra_skills = collections.defaultdict(collections.Counter)
    for root in ACCOUNT_ROOTS:
        for path in glob.glob(os.path.join(root, 'projects', '*-LYMHUB-*', '*.jsonl')):
            if datetime.date.fromtimestamp(os.path.getmtime(path)) < start:
                continue
            session = read_session(path)
            if session is None or session['hub'] != args.hub:
                continue
            requests = requests_with_usage(session['records'])
            if not requests:
                continue
            stamp = requests[0][1].get('timestamp', '')
            day = datetime.datetime.fromisoformat(stamp.replace('Z', '+00:00')).astimezone().date()
            if not start <= day <= end:
                continue
            session['first'] = stamp
            session['turns'] = len(requests)
            tools, extra = tally(session)
            tool_calls[session['role']].update(tools)
            tool_sessions[session['role']].update(tools.keys())
            extra_skills[session['role']].update(extra)
            session['measure'] = None
            sessions.append(session)

    runs = {s['worktree'] for s in sessions}
    by_role = collections.defaultdict(list)
    for s in sessions:
        by_role[s['role']].append(s)
    measured = {}
    for role, group in by_role.items():
        results = []
        for s in sorted(group, key=lambda s: s['first'], reverse=True):
            if len(results) < args.per_role:
                result = measure(s)
                if result:
                    results.append(result)
            s['records'] = None
        if results:
            measured[role] = results
    order = sorted(by_role, key=lambda role: -len(by_role[role]))

    print(f'{len(sessions)} run sessions in {len(runs)} runs of hub {args.hub}, {args.start} to {args.end}\n')
    print('| role | sessions | per run | mean turns | skills loaded beyond the request (sessions) |')
    print('|---|---:|---:|---:|---|')
    for role in order:
        group = by_role[role]
        turns = sum(s['turns'] for s in group) / len(group)
        extra = ', '.join(f'{k} ({v})' for k, v in extra_skills[role].most_common())
        print(f'| `{role}` | {len(group)} | {len(group) / len(runs):.2f} | {turns:.1f} | {extra} |')

    tool_names = sorted({t for c in tool_calls.values() for t in c})
    print('\nTool calls per role, as calls (sessions that called):\n')
    print('| role | ' + ' | '.join(f'`{t}`' for t in tool_names) + ' |')
    print('|---|' + '---:|' * len(tool_names))
    for role in order:
        cells = [f'{tool_calls[role][t]} ({tool_sessions[role][t]})' if tool_calls[role][t] else '0'
                 for t in tool_names]
        print(f'| `{role}` | ' + ' | '.join(cells) + ' |')

    print('\n| role | session | date | version | model | launch | after skills | after prompt | setup | first request read from cache |')
    print('|---|---|---|---|---|---:|---:|---:|---:|---:|')
    for role in order:
        for r in measured.get(role, []):
            steps = r['steps']
            skills = f"{steps['skills']:,}" if 'skills' in steps else '–'
            print(f"| `{role}` | `{r['session']}` | {r['date']} | {r['version']} | {r['model']} | "
                  f"{steps['launch']:,} | {skills} | {steps['prompt']:,} | {r['setup']:,.0f} | {r['first_read']:,} |")

    roles = [role for role in order if role in measured]
    sources = sorted({s for results in measured.values() for r in results for s in r['tokens']})
    print('\nMean tokens per source and role, over the sessions measured:\n')
    print('source\t' + '\t'.join(roles))
    for source in sources:
        cells = []
        for role in roles:
            mean = sum(r['tokens'].get(source, 0) for r in measured[role]) / len(measured[role])
            cells.append(f'{mean:.0f}')
        print(source + '\t' + '\t'.join(cells))


if __name__ == '__main__':
    main()
