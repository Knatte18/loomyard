"""Price every Claude Code message of one week on this machine and break the spend down.

Reads the session transcripts under each account's `projects` directory,
prices each assistant message at the API list price,
and prints the markdown tables of the report beside this script.

    python3 -I spend.py [--from 2026-12-02] [--to 2026-12-08]

The window is inclusive and in local dates.
A message is counted once per message id; of the entries repeating an id the one with the most tokens stands,
attributed to the transcript that first carried it, main transcripts before forks.
"""

import argparse
import collections
import datetime
import glob
import json
import os
import re

ACCOUNT_ROOTS = [os.path.expanduser(p) for p in ('~/.claude', '~/.claude-account1', '~/.claude-account2')]

# USD per million tokens: input, 5-minute cache write, 1-hour cache write, cache read, output.
# The rows of the repository's Claude price table; Fable 5.2 has no row there and is priced as Fable 5.1.
PRICES = {
    'claude-fable-5-2': (10, 12.5, 20, 0.25, 50),
    'claude-fable-5-1': (10, 12.5, 20, 0.25, 50),
    'claude-fable-5': (10, 12.5, 20, 1, 50),
    'claude-opus-5-5': (4, 5, 8, 0.20, 20),
    'claude-opus-5': (5, 6.25, 10, 0.50, 25),
    'claude-opus-4-8': (5, 6.25, 10, 0.50, 25),
    'claude-sonnet-5-5': (2, 2.5, 4, 0.20, 10),
    'claude-sonnet-5': (2, 2.5, 4, 0.20, 10),
    'claude-haiku-5-5': (0.10, 0.125, 0.20, 0.01, 0.50),
    'claude-haiku-4-5-20251001': (1, 1.25, 2, 0.10, 5),
}
HAIKU_LONG = (0.50, 0.625, 1, 0.05, 2.50)
HAIKU_LONG_ABOVE = 100_000

# One model step down, for the saving estimate.
STEP_DOWN = {
    'claude-fable-5-2': 'claude-opus-5-5',
    'claude-fable-5-1': 'claude-opus-5-5',
    'claude-opus-5-5': 'claude-sonnet-5-5',
    'claude-sonnet-5-5': 'claude-haiku-5-5',
}

CACHE_LIFETIME = datetime.timedelta(minutes=5)
EDIT_TOOLS = {'Edit', 'Write', 'NotebookEdit', 'MultiEdit'}
WRITER_ROLES = {'darn', 'weaver', 'webster'}
HUB_AGENT_ROLES = {'board-tidy', 'triage', 'intake', 'answerer', 'tackler', 'piecer', 'arbiter', 'temp'}
CWD_PATTERN = re.compile(r'/Code/([^/]+)-LYMHUB(?:/([^/]+))?')


def price(model, u):
    """Return the list price of one message's usage, or None for a model the table lacks."""
    if model not in PRICES:
        return None
    p = PRICES[model]
    if model == 'claude-haiku-5-5' and u['in'] + u['cw'] + u['cr'] > HAIKU_LONG_ABOVE:
        p = HAIKU_LONG
    cw1h = u['cw1h']
    cw5m = u['cw'] - cw1h
    return (u['in'] * p[0] + cw5m * p[1] + cw1h * p[2] + u['cr'] * p[3] + u['out'] * p[4]) / 1e6


def price_parts(model, u):
    """Return the price of fresh input, cache writes, cache reads and output separately."""
    p = PRICES[model]
    if model == 'claude-haiku-5-5' and u['in'] + u['cw'] + u['cr'] > HAIKU_LONG_ABOVE:
        p = HAIKU_LONG
    cw1h = u['cw1h']
    return {
        'in': u['in'] * p[0] / 1e6,
        'cw': ((u['cw'] - cw1h) * p[1] + cw1h * p[2]) / 1e6,
        'cr': u['cr'] * p[3] / 1e6,
        'out': u['out'] * p[4] / 1e6,
    }


def role_of(title):
    if not title:
        return ''
    return re.sub(r'-\d+$', '', title.split(':')[-1])


def row_of(role):
    """Map a run session's role to the row it serves."""
    if role.startswith('discussion'):
        return 'Discussion'
    if role.startswith('plan'):
        return 'Plan'
    if role in ('darn', 'weaver', 'webster'):
        return 'Writer (darn, weaver)'
    if role == 'code-burler-review':
        return 'Code-Review reviewers'
    if role == 'code-burler-fix':
        return 'Code-Review fixers'
    if role.startswith('code-bouncer'):
        return 'Code-Review bouncer'
    if role == 'arbiter':
        return 'Code-Review arbiter'
    if role.startswith('describe'):
        return 'Describe'
    if role in ('gate-fixer', 'verify-fixer'):
        return 'Gate fixers'
    if role in ('fixer', 'fix-reviewer', 'conflict', 'pr-reviewer'):
        return 'Finalize and merge fixers'
    if role == 'friction':
        return 'Friction'
    if role == 'raddle':
        return 'Raddle'
    return 'Other (' + role + ')'


class Session:
    def __init__(self, account, sid, path):
        self.account = account
        self.sid = sid
        self.path = path
        self.title = ''
        self.cwd = ''
        self.reads = collections.Counter()
        self.tool_result_chars = 0
        self.max_tool_result = 0
        self.tool_calls = collections.Counter()
        self.compactions = 0
        self.forks = 0
        self.first_edit = None
        self.first_seen = None

    @property
    def role(self):
        return role_of(self.title)

    @property
    def hub(self):
        m = CWD_PATTERN.search(self.cwd)
        if m:
            return m.group(1)
        if self.cwd.startswith('/tmp'):
            return '(test fixtures in /tmp)'
        return '(outside any hub)'

    @property
    def worktree(self):
        m = CWD_PATTERN.search(self.cwd)
        return m.group(2) if m and m.group(2) else ''

    @property
    def kind(self):
        t = self.title
        parts = t.split(':') if t else []
        if not t:
            return 'untitled sessions'
        if len(parts) == 2 and parts[1] == 'orch':
            return 'hub orch'
        if len(parts) == 2 and self.role in HUB_AGENT_ROLES:
            return 'hub agent ' + self.role
        if len(parts) == 3 and self.role == 'orch':
            return 'beam orch'
        if len(parts) == 3:
            return 'runs'
        return 'other titled (' + t + ')'


def text_length(content):
    if isinstance(content, str):
        return len(content)
    if isinstance(content, list):
        return sum(text_length(c.get('text', '') if isinstance(c, dict) else c) for c in content)
    return 0


def read_file(path, session, fork, messages, seen_compactions, lo, hi):
    with open(path, errors='replace') as fh:
        for line in fh:
            if '"custom-title"' in line and not fork:
                try:
                    v = json.loads(line).get('customTitle')
                except json.JSONDecodeError:
                    continue
                if v:
                    session.title = v
                continue
            if '"type":"assistant"' not in line and '"type":"user"' not in line:
                continue
            try:
                e = json.loads(line)
            except json.JSONDecodeError:
                continue
            if not session.cwd and e.get('cwd'):
                session.cwd = e['cwd']
            ts = e.get('timestamp')
            if not ts:
                continue
            when = datetime.datetime.fromisoformat(ts.replace('Z', '+00:00')).astimezone()
            msg = e.get('message') or {}
            if e.get('type') == 'user':
                if e.get('isCompactSummary') and not fork and lo <= when.date() <= hi:
                    # A session copied into two config directories carries each compaction twice.
                    uid = e.get('uuid')
                    if uid not in seen_compactions:
                        seen_compactions.add(uid)
                        session.compactions += 1
                content = msg.get('content')
                if isinstance(content, list) and lo <= when.date() <= hi:
                    for c in content:
                        if isinstance(c, dict) and c.get('type') == 'tool_result':
                            n = text_length(c.get('content'))
                            session.tool_result_chars += n
                            session.max_tool_result = max(session.max_tool_result, n)
                continue
            if fork is None and e.get('isSidechain'):
                continue
            usage = msg.get('usage')
            mid = msg.get('id')
            model = msg.get('model')
            if not usage or not mid or not model or model == '<synthetic>':
                continue
            if session.first_seen is None or when < session.first_seen:
                session.first_seen = when
            if not lo <= when.date() <= hi:
                continue
            cc = usage.get('cache_creation') or {}
            u = {
                'in': usage.get('input_tokens') or 0,
                'cw': usage.get('cache_creation_input_tokens') or 0,
                'cw1h': cc.get('ephemeral_1h_input_tokens') or 0,
                'cr': usage.get('cache_read_input_tokens') or 0,
                'out': usage.get('output_tokens') or 0,
            }
            total = sum(u[k] for k in ('in', 'cw', 'cr', 'out'))
            tools = []
            for c in msg.get('content') or []:
                if not isinstance(c, dict) or c.get('type') != 'tool_use':
                    continue
                name = c.get('name')
                session.tool_calls[name] += 1
                inp = c.get('input') or {}
                tools.append((name, inp.get('file_path') or ''))
                if name == 'Read' and inp.get('file_path'):
                    session.reads[(inp['file_path'], inp.get('offset'), inp.get('limit'))] += 1
                if name in ('Agent', 'Task') and fork is None:
                    session.forks += 1
                if name in EDIT_TOOLS:
                    fp = inp.get('file_path') or inp.get('notebook_path') or ''
                    if not re.search(r'/(_lym|\.lym|\.scratch)/', fp):
                        if session.first_edit is None or when < session.first_edit:
                            session.first_edit = when
            old = messages.get(mid)
            if old is not None:
                if total > old['total']:
                    old['u'] = u
                    old['total'] = total
                old['tools'] += tools
                continue
            messages[mid] = {
                'session': session, 'fork': fork, 'model': model, 'effort': e.get('effort') or '',
                'when': when, 'u': u, 'total': total, 'tools': tools,
            }


def money(x):
    return '$' + format(x, ',.2f')


def pct(x, whole):
    return format(100 * x / whole, '.1f') + '%' if whole else '-'


def mtok(n):
    return format(n / 1e6, ',.1f') + 'M'


def table(header, rows):
    out = ['| ' + ' | '.join(header) + ' |', '|' + '---|' * len(header)]
    out += ['| ' + ' | '.join(str(c) for c in r) + ' |' for r in rows]
    return '\n'.join(out)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--from', dest='lo', default='2026-12-02')
    ap.add_argument('--to', dest='hi', default='2026-12-08')
    args = ap.parse_args()
    lo = datetime.date.fromisoformat(args.lo)
    hi = datetime.date.fromisoformat(args.hi)
    cutoff = datetime.datetime.combine(lo - datetime.timedelta(days=1), datetime.time()).timestamp()

    sessions = {}
    messages = {}
    seen_compactions = set()
    forkfiles = []
    for root in ACCOUNT_ROOTS:
        account = os.path.basename(root)
        for path in glob.glob(root + '/projects/*/*.jsonl'):
            sid = os.path.basename(path)[:-len('.jsonl')]
            fork_dir = os.path.join(os.path.dirname(path), sid, 'subagents')
            newest = os.path.getmtime(path)
            if os.path.isdir(fork_dir):
                newest = max(newest, os.path.getmtime(fork_dir))
            if newest < cutoff:
                continue
            s = Session(account, sid, path)
            sessions[(account, sid)] = s
            read_file(path, s, None, messages, seen_compactions, lo, hi)
            for fp in glob.glob(fork_dir + '/*.jsonl'):
                meta = {}
                try:
                    with open(fp[:-len('.jsonl')] + '.meta.json') as fh:
                        meta = json.load(fh)
                except (OSError, json.JSONDecodeError):
                    pass
                forkfiles.append((fp, s, meta))
    for fp, s, meta in forkfiles:
        fork = {'type': meta.get('agentType') or 'unknown', 'file': fp}
        read_file(fp, s, fork, messages, seen_compactions, lo, hi)

    for m in messages.values():
        m['cost'] = price(m['model'], m['u'])
    msgs = [m for m in messages.values()]
    unpriced = [m for m in msgs if m['cost'] is None]
    priced = [m for m in msgs if m['cost'] is not None]
    total = sum(m['cost'] for m in priced)
    alltok = sum(m['total'] for m in msgs)

    print('# Totals\n')
    print(f'messages {len(msgs)}, priced {len(priced)}, unpriced {len(unpriced)} '
          f'({collections.Counter(m["model"] for m in unpriced)}), tokens {mtok(alltok)}, cost {money(total)}')
    cache_written = sum(m['u']['cw'] for m in priced)
    one_hour_written = sum(m['u']['cw1h'] for m in priced)
    one_hour_in_main = sum(m['u']['cw1h'] for m in priced if not m['fork'])
    print(f'cache-write tokens {mtok(cache_written)}, of them one-hour {mtok(one_hour_written)}, '
          f'one-hour in main sessions {mtok(one_hour_in_main)}')
    by_day = collections.defaultdict(float)
    by_acct = collections.defaultdict(float)
    for m in priced:
        by_day[m['when'].date().isoformat()] += m['cost']
        by_acct[m['session'].account] += m['cost']
    print(table(['day', 'cost'], [(d, money(c)) for d, c in sorted(by_day.items())]))
    print()
    print(table(['account', 'cost', 'share'], [(a, money(c), pct(c, total)) for a, c in sorted(by_acct.items())]))

    def group(keyfn, title, extra=None, limit=None):
        agg = collections.defaultdict(lambda: [0.0, 0, 0])
        for m in priced:
            k = keyfn(m)
            if k is None:
                continue
            agg[k][0] += m['cost']
            agg[k][1] += m['total']
            agg[k][2] += 1
        rows = sorted(agg.items(), key=lambda x: -x[1][0])
        if limit:
            rows = rows[:limit]
        sub = sum(v[0] for _, v in rows)
        print(f'\n# {title}\n')
        print(table(['key', 'cost', 'share of all', 'tokens', 'messages'],
                    [(k if isinstance(k, str) else ' / '.join(k), money(v[0]), pct(v[0], total), mtok(v[1]), v[2])
                     for k, v in rows] + [('**sum**', money(sub), pct(sub, total), '', '')]))

    group(lambda m: m['session'].hub, 'By hub')
    group(lambda m: (m['session'].hub, m['session'].kind), 'By hub and session kind')
    group(lambda m: 'forks' if m['fork'] else 'main sessions', 'Forks against main sessions')
    group(lambda m: (m['session'].kind, m['fork']['type']) if m['fork'] else None, 'Forks by session kind and agent type')
    group(lambda m: row_of(m['session'].role) if m['session'].kind == 'runs' else None, 'Runs by row')
    group(lambda m: (row_of(m['session'].role), m['session'].role, 'fork' if m['fork'] else 'main')
          if m['session'].kind == 'runs' else None, 'Runs by row, role and fork')
    group(lambda m: (m['model'], m['effort'] or 'unset'), 'By model and effort')
    group(lambda m: (m['session'].kind if m['session'].kind != 'runs' else m['session'].role, m['model'])
          if m['effort'] == 'high' else None, 'High effort by role and model')
    group(lambda m: (m['session'].kind if m['session'].kind != 'runs' else row_of(m['session'].role), m['model']),
          'By kind or row, and model')

    # Model step down.
    print('\n# One model step down per role\n')
    agg = collections.defaultdict(lambda: [0.0, 0.0])
    for m in priced:
        role = m['session'].role or m['session'].kind
        key = (m['session'].kind if m['session'].kind != 'runs' else role, m['model'])
        down = STEP_DOWN.get(m['model'])
        agg[key][0] += m['cost']
        if down:
            agg[key][1] += m['cost'] - price(down, m['u'])
    rows = sorted(agg.items(), key=lambda x: -x[1][1])
    print(table(['role', 'model', 'cost', 'saving one step down', 'share of all'],
                [(k[0], k[1], money(v[0]), money(v[1]), pct(v[1], total)) for k, v in rows if v[1] > 1]))

    # Cache behaviour per role.
    print('\n# Cache behaviour by kind or row\n')
    agg = collections.defaultdict(lambda: collections.Counter())
    for m in priced:
        s = m['session']
        key = s.kind if s.kind != 'runs' else row_of(s.role)
        c = agg[key]
        for k in ('in', 'cw', 'cr', 'out'):
            c[k] += m['u'][k]
        for k, v in price_parts(m['model'], m['u']).items():
            c['$' + k] += v
    rows = sorted(agg.items(), key=lambda x: -(x[1]['$in'] + x[1]['$cw'] + x[1]['$cr'] + x[1]['$out']))
    tot = collections.Counter()
    for _, c in rows:
        tot.update(c)
    rows.append(('**all**', tot))
    out = []
    for k, c in rows:
        prompt = c['in'] + c['cw'] + c['cr']
        cost = c['$in'] + c['$cw'] + c['$cr'] + c['$out']
        out.append((k, mtok(prompt), pct(c['cr'], prompt), pct(c['cw'], prompt), pct(c['in'], prompt),
                    money(c['$cr']), money(c['$cw']), money(c['$in']), money(c['$out']), money(cost)))
    print(table(['kind or row', 'prompt tokens', 'read share', 'write share', 'fresh share',
                 '$ read', '$ write', '$ fresh', '$ output', '$ all'], out))

    # Re-warms: messages that wrote back a context the thread had already cached.
    print('\n# Cache re-writes within a thread\n')
    threads = collections.defaultdict(list)
    for m in priced:
        threads[(id(m['session']), m['fork']['file'] if m['fork'] else '')].append(m)
    cause = collections.defaultdict(lambda: [0, 0, 0.0])
    gap_hist = collections.Counter()
    first_cost = collections.defaultdict(lambda: [0, 0.0, 0])
    for key, ms in threads.items():
        ms.sort(key=lambda m: m['when'])
        s = ms[0]['session']
        k = s.kind if s.kind != 'runs' else row_of(s.role)
        f = ms[0]
        first_cost[(k, 'fork' if key[1] else 'main')][0] += 1
        first_cost[(k, 'fork' if key[1] else 'main')][1] += f['cost']
        first_cost[(k, 'fork' if key[1] else 'main')][2] += f['u']['in'] + f['u']['cw'] + f['u']['cr']
        for prev, m in zip(ms, ms[1:]):
            prev_prompt = prev['u']['in'] + prev['u']['cw'] + prev['u']['cr']
            rewrite = min(m['u']['cw'], prev_prompt)
            if rewrite < 20_000 or m['u']['cr'] > 0.5 * prev_prompt:
                continue
            extra = (rewrite / m['u']['cw'] * price_parts(m['model'], m['u'])['cw']
                     - rewrite * PRICES[m['model']][3] / 1e6)
            gap = m['when'] - prev['when']
            if gap > CACHE_LIFETIME:
                c = 'idle gap over 5 minutes'
                gap_hist['>60m' if gap > datetime.timedelta(hours=1) else '5-60m'] += 1
            elif m['model'] != prev['model']:
                c = 'model switch'
            else:
                c = 'within 5 minutes (compaction, context edit or cache miss)'
            cause[(k, c)][0] += 1
            cause[(k, c)][1] += rewrite
            cause[(k, c)][2] += extra
    rows = sorted(cause.items(), key=lambda x: -x[1][2])
    allx = sum(v[2] for _, v in rows)
    print(table(['kind or row', 'cause', 're-writes', 'tokens re-written', 'cost above a cache read', 'share of all'],
                [(k[0], k[1], v[0], mtok(v[1]), money(v[2]), pct(v[2], total)) for k, v in rows if v[2] > 0.5]
                + [('**all**', '', '', '', money(allx), pct(allx, total))]))
    print('\nidle-gap re-writes by gap length:', dict(gap_hist))
    # A restart is a second session under the same name in the same worktree; its first turns rebuild the context.
    named = collections.defaultdict(list)
    for key, ms in threads.items():
        if key[1]:
            continue
        s = ms[0]['session']
        if s.title:
            named[(s.cwd, s.title)].append(ms)
    restarts = collections.defaultdict(lambda: [0, 0.0])
    for (_, title), runs_of_name in named.items():
        if len(runs_of_name) < 2:
            continue
        runs_of_name.sort(key=lambda ms: ms[0]['when'])
        s = runs_of_name[0][0]['session']
        k = s.kind if s.kind != 'runs' else row_of(s.role)
        for ms in runs_of_name[1:]:
            restarts[k][0] += 1
            restarts[k][1] += sum(m['cost'] for m in ms[:3])
    print('restarts by kind or row (count, cost of their first three turns):',
          {k: (v[0], money(v[1])) for k, v in sorted(restarts.items(), key=lambda x: -x[1][1])})
    comp = collections.Counter()
    for s in sessions.values():
        comp[s.kind if s.kind != 'runs' else row_of(s.role)] += s.compactions
    print('compactions by kind or row:', {k: v for k, v in comp.items() if v})

    print('\n# First message of each thread: the start context\n')
    rows = sorted(first_cost.items(), key=lambda x: -x[1][1])
    allf = sum(v[1] for _, v in rows)
    print(table(['kind or row', 'thread', 'threads', 'first-message cost', 'mean start prompt', 'share of all'],
                [(k[0], k[1], v[0], money(v[1]), format(v[2] // max(v[0], 1), ','), pct(v[1], total))
                 for k, v in rows if v[1] > 0.5] + [('**all**', '', '', money(allf), '', pct(allf, total))]))

    # A fork inherits its parent's context: how much of that its first message reads from cache and how much it writes.
    print('\n# Fork first messages: inherited context read against written\n')
    split = collections.defaultdict(lambda: collections.Counter())
    for key, ms in threads.items():
        if not key[1]:
            continue
        f = ms[0]
        s = f['session']
        k = s.kind if s.kind != 'runs' else row_of(s.role)
        c = split[(k, f['model'])]
        c['n'] += 1
        c['cr'] += f['u']['cr']
        c['cw'] += f['u']['cw']
        parts = price_parts(f['model'], f['u'])
        c['$cw'] += parts['cw']
        c['$cr'] += parts['cr']
        c['$'] += f['cost']
        later = ms[1:]
        c['later$cw'] += sum(price_parts(m['model'], m['u'])['cw'] for m in later)
        c['all$'] += sum(m['cost'] for m in ms)
    rows = sorted(split.items(), key=lambda x: -x[1]['all$'])
    print(table(['kind or row', 'model', 'forks', 'mean read at start', 'mean written at start', '$ start writes',
                 '$ start reads', '$ later writes', '$ all fork'],
                [(k[0], k[1].replace('claude-', ''), c['n'], format(c['cr'] // c['n'], ','), format(c['cw'] // c['n'], ','),
                  money(c['$cw']), money(c['$cr']), money(c['later$cw']), money(c['all$']))
                 for k, c in rows if c['all$'] > 1]))

    # A fork whose first message reads little of an inherited context it then writes in full has missed the cache.
    print('\n# Fork starts that miss the inherited cache\n')
    miss = collections.defaultdict(lambda: collections.Counter())
    for key, ms in threads.items():
        if not key[1]:
            continue
        f = ms[0]
        s = f['session']
        k = s.kind if s.kind != 'runs' else row_of(s.role)
        c = miss[k]
        c['forks'] += 1
        if f['u']['cw'] > 50_000 and f['u']['cr'] < 0.2 * (f['u']['cr'] + f['u']['cw']):
            c['misses'] += 1
            c['tokens'] += f['u']['cw']
            c['$excess'] += price_parts(f['model'], f['u'])['cw'] - f['u']['cw'] * PRICES[f['model']][3] / 1e6
    rows = sorted(miss.items(), key=lambda x: -x[1]['$excess'])
    allm = sum(c['$excess'] for _, c in rows)
    print(table(['kind or row', 'forks', 'starts that miss', 'mean tokens written on a miss', 'cost above a cache read',
                 'share of all'],
                [(k, c['forks'], c['misses'], format(c['tokens'] // max(c['misses'], 1), ','), money(c['$excess']),
                  pct(c['$excess'], total)) for k, c in rows if c['misses']]
                + [('**all**', '', '', '', money(allm), pct(allm, total))]))

    # Setup: the context a run session holds once it has read its prompt file, and what re-reading it costs.
    print('\n# Run sessions: setup context and its re-reads\n')
    setup = collections.defaultdict(lambda: collections.Counter())
    for key, ms in threads.items():
        if key[1]:
            continue
        s = ms[0]['session']
        if s.kind != 'runs':
            continue
        idx = next((i for i, m in enumerate(ms)
                    if any(n == 'Read' and p.endswith('/prompt.md') for n, p in m['tools'])), None)
        if idx is None or idx + 1 >= len(ms):
            continue
        k = ms[idx + 1]
        prompt = k['u']['in'] + k['u']['cw'] + k['u']['cr']
        c = setup[row_of(s.role)]
        c['n'] += 1
        c['prompt'] += prompt
        c['p0'] += ms[0]['u']['in'] + ms[0]['u']['cw'] + ms[0]['u']['cr']
        c['p1'] += ms[1]['u']['in'] + ms[1]['u']['cw'] + ms[1]['u']['cr']
        c['readidx'] += idx
        c['$setup'] += sum(m['cost'] for m in ms[:idx + 2])
        c['$reread'] += sum(prompt * PRICES[m['model']][3] / 1e6 for m in ms[idx + 2:])
        c['$all'] += sum(m['cost'] for m in ms)
        c['turns'] += len(ms)
    rows = sorted(setup.items(), key=lambda x: -x[1]['$all'])
    tot = collections.Counter()
    for _, c in rows:
        tot.update(c)
    rows.append(('**all**', tot))
    print(table(['row', 'sessions', 'mean first prompt', 'mean second prompt', 'mean turn of prompt read',
                 'mean setup prompt', 'mean turns', '$ setup turns', '$ re-reading setup later', '$ main sessions',
                 'setup share'],
                [(k, c['n'], format(c['p0'] // c['n'], ','), format(c['p1'] // c['n'], ','),
                  format(c['readidx'] / c['n'], '.1f'), format(c['prompt'] // c['n'], ','),
                  format(c['turns'] / c['n'], '.0f'), money(c['$setup']),
                  money(c['$reread']), money(c['$all']), pct(c['$setup'] + c['$reread'], c['$all']))
                 for k, c in rows]))

    # Spend per run inside the window.
    print('\n# Spend per run\n')
    per_run = collections.defaultdict(lambda: [0.0, None])
    for m in priced:
        s = m['session']
        if s.kind == 'runs':
            r = per_run[(s.hub, s.worktree)]
            r[0] += m['cost']
            r[1] = m['when'] if r[1] is None else min(r[1], m['when'])
    by_hub = collections.defaultdict(list)
    for (hub, _), (cost, _) in per_run.items():
        by_hub[hub].append(cost)
    rows = []
    for hub, costs in sorted(by_hub.items(), key=lambda x: -sum(x[1])):
        costs.sort()
        q = lambda f: money(costs[min(len(costs) - 1, int(f * len(costs)))])
        rows.append((hub, len(costs), money(sum(costs)), money(sum(costs) / len(costs)), q(0.5), q(0.9), money(costs[-1])))
    print(table(['hub', 'worktrees with run sessions', 'spend', 'mean', 'median', '90th percentile', 'largest'], rows))

    # Sessions with their forks.
    print('\n# Ten most expensive sessions\n')
    per = collections.defaultdict(lambda: {'cost': 0.0, 'main': 0, 'forkmsgs': 0, 'prompts': [], 'models': collections.Counter(),
                                           'out': 0, 'cw': 0, 'cr': 0, 'first': None, 'last': None})
    for m in priced:
        p = per[id(m['session'])]
        p['s'] = m['session']
        p['cost'] += m['cost']
        p['models'][m['model']] += m['cost']
        p['out'] += m['u']['out']
        p['cw'] += m['u']['cw']
        p['cr'] += m['u']['cr']
        if m['fork']:
            p['forkmsgs'] += 1
        else:
            p['main'] += 1
            p['prompts'].append(m['u']['in'] + m['u']['cw'] + m['u']['cr'])
        p['first'] = m['when'] if p['first'] is None else min(p['first'], m['when'])
        p['last'] = m['when'] if p['last'] is None else max(p['last'], m['when'])
    rows = []
    for p in sorted(per.values(), key=lambda p: -p['cost'])[:10]:
        s = p['s']
        rereads = sum(v - 1 for v in s.reads.values() if v > 1)
        prompts = p['prompts'] or [0]
        rows.append((s.title or '(untitled) ' + s.cwd, s.hub, s.account, money(p['cost']),
                     ', '.join(f'{k.replace("claude-", "")} {money(v)}' for k, v in p['models'].most_common(2)),
                     p['main'], p['forkmsgs'], s.forks, format(max(prompts), ','), format(sum(prompts) // len(prompts), ','),
                     mtok(p['cr']), mtok(p['cw']), mtok(p['out']), sum(s.reads.values()), rereads,
                     format(s.tool_result_chars // 4, ','), format(s.max_tool_result // 4, ','), s.compactions,
                     p['first'].strftime('%m-%d %H:%M') + ' to ' + p['last'].strftime('%m-%d %H:%M')))
    print(table(['session', 'hub', 'account', 'cost', 'top models', 'main msgs', 'fork msgs', 'forks', 'max prompt',
                 'mean prompt', 'cache read', 'cache write', 'output', 'Reads', 're-Reads', 'tool output ~tokens',
                 'largest tool output ~tokens', 'compactions', 'span'], rows))
    print('\nsessions with cost: ', len(per), ' top ten share: ',
          pct(sum(p['cost'] for p in sorted(per.values(), key=lambda p: -p['cost'])[:10]), total))
    big = sorted(per.values(), key=lambda p: -p['cost'])
    for n in (50, 100):
        print(f'top {n} share: ', pct(sum(p['cost'] for p in big[:n]), total))

    # Runs: spend before the first code edit.
    print('\n# Runs: spend before the first code edit\n')
    runs = collections.defaultdict(list)
    for s in sessions.values():
        if s.kind == 'runs':
            runs[(s.hub, s.worktree)].append(s)
    run_msgs = collections.defaultdict(list)
    for m in priced:
        s = m['session']
        if s.kind == 'runs':
            run_msgs[(s.hub, s.worktree)].append(m)
    before = []
    for key, ss in runs.items():
        writer = [s for s in ss if s.role in WRITER_ROLES]
        ms = run_msgs.get(key)
        if not writer or not ms:
            continue
        edits = [s.first_edit for s in writer if s.first_edit]
        start = min(s.first_seen for s in ss if s.first_seen)
        if not edits or start.date() < lo:
            continue
        first = min(edits)
        pre = [m for m in ms if m['when'] < first]
        pre_cost = sum(m['cost'] for m in pre)
        run_cost = sum(m['cost'] for m in ms)
        wpre = sum(m['cost'] for m in pre if m['session'].role in WRITER_ROLES)
        before.append((key, pre_cost, run_cost, wpre, len({id(m['session']) for m in ms})))
    if before:
        n = len(before)
        print(f'runs with a writer edit that started in the window: {n}')
        print('mean spend before the first edit', money(sum(b[1] for b in before) / n),
              ', of which the writer', money(sum(b[3] for b in before) / n),
              ', mean run spend', money(sum(b[2] for b in before) / n),
              ', share', pct(sum(b[1] for b in before), sum(b[2] for b in before)),
              ', mean sessions per run', format(sum(b[4] for b in before) / n, '.1f'))
        disc = [b for b in before if any(s.role.startswith('discussion') for s in runs[b[0]])]
        print('of them with a Discussion:', len(disc))
    starts = collections.defaultdict(list)
    for key, ms in threads.items():
        if key[1]:
            continue
        ms_sorted = sorted(ms, key=lambda m: m['when'])
        s = ms_sorted[0]['session']
        if s.kind != 'runs':
            continue
        f = ms_sorted[0]
        starts[s.role].append((f['u']['in'] + f['u']['cw'] + f['u']['cr'], f['cost'], f['model']))
    print('\nstart prompt per run role (first main message):')
    print(table(['role', 'sessions', 'mean start prompt tokens', 'mean first-message cost', 'models'],
                [(r, len(v), format(sum(x[0] for x in v) // len(v), ','), money(sum(x[1] for x in v) / len(v)),
                  dict(collections.Counter(x[2].replace('claude-', '') for x in v)))
                 for r, v in sorted(starts.items(), key=lambda x: -len(x[1]))]))


if __name__ == '__main__':
    main()
