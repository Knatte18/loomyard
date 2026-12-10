"""Measure each Code-Review fixer session's context, findings and check forks, and estimate two ways to split it.

Reads every `code-burler-fix` main transcript whose first request falls in the window, with its fork transcripts,
and prices each request with the 2026-12-02 spend study's table, imported from that study's folder.
A turn is one API request, counted once per message id; its context is its input, cache-write and cache-read tokens.

    python3 -I fixer.py [--from 2026-12-03] [--to 2026-12-10] [--tsv fixer-sessions.tsv]

Prints the markdown tables of the report beside this script,
and with --tsv writes one line per session with the context of every main turn.
"""

import argparse
import collections
import datetime
import glob
import json
import math
import os
import re
import subprocess
import sys

ROOT = subprocess.run(['git', 'rev-parse', '--show-toplevel'], capture_output=True, text=True, check=True).stdout.strip()
sys.path.insert(0, os.path.join(ROOT, 'docs', 'research', 'tokens', 'spend-2026-12-02'))
# Keep the import from writing a bytecode cache into the earlier study's folder.
sys.dont_write_bytecode = True
import spend  # noqa: E402

FIXER_ROLE = 'code-burler-fix'
WORK_PATH = re.compile(r'/(_lym|\.lym|\.scratch)/')
REVIEW_FILE = re.compile(r'/_lym/reviews/code/round-\d+-review\.md$')
FIXER_REPORT = re.compile(r'/_lym/reviews/code/round-\d+-fixer-report\.md$')
FINDING_LINE = re.compile(r'^\s*\d+\t\s*- id: ', re.M)
DISPOSITION = re.compile(r'disposition:\s*([a-z-]+)')
EDIT_TOOLS = {'Edit', 'Write', 'MultiEdit', 'NotebookEdit'}
# The fix summary a fix fork would hand back to the session that spawned it, in tokens.
FIX_SUMMARY_TOKENS = 2_000
# Findings a cold fixer of split (a) takes at most.
FINDINGS_PER_COLD_FIXER = 2
# A fork start that writes over 50k tokens and reads under a fifth of its prompt missed the cache, as in the 2026-12-02 study.
MISS_WRITE = 50_000
MISS_READ_SHARE = 0.2
# The smallest setup a cold checker session could start from: the bouncer seed's measured setup after the setup cut.
COLD_CHECKER_FLOOR = 15_600
# The landing of the change that gave forks their role's cache lifetime.
FORK_TTL_FIX = datetime.datetime.fromisoformat('2026-12-09T10:09:51+01:00')


def read_thread(path, skip_ids=()):
    """Return one transcript's requests in time order, and the text of its tool results by tool-use id."""
    requests = {}
    results = {}
    title = ''
    cwd = ''
    with open(path, errors='replace') as fh:
        for line in fh:
            try:
                e = json.loads(line)
            except json.JSONDecodeError:
                continue
            if e.get('type') == 'custom-title':
                title = e.get('customTitle') or title
                continue
            cwd = cwd or e.get('cwd') or ''
            msg = e.get('message') or {}
            if e.get('type') == 'user' and isinstance(msg.get('content'), list):
                for c in msg['content']:
                    if isinstance(c, dict) and c.get('type') == 'tool_result':
                        content = c.get('content')
                        if isinstance(content, list):
                            content = ''.join(x.get('text', '') for x in content if isinstance(x, dict))
                        results[c.get('tool_use_id')] = content or ''
                continue
            if e.get('type') != 'assistant' or e.get('isSidechain') and not skip_ids:
                continue
            usage = msg.get('usage')
            mid = msg.get('id')
            model = msg.get('model')
            if not usage or not mid or not model or model == '<synthetic>' or mid in skip_ids:
                continue
            cc = usage.get('cache_creation') or {}
            u = {'in': usage.get('input_tokens') or 0, 'cw': usage.get('cache_creation_input_tokens') or 0,
                 'cw1h': cc.get('ephemeral_1h_input_tokens') or 0, 'cr': usage.get('cache_read_input_tokens') or 0,
                 'out': usage.get('output_tokens') or 0}
            when = datetime.datetime.fromisoformat(e['timestamp'].replace('Z', '+00:00')).astimezone()
            tools = [c for c in msg.get('content') or [] if isinstance(c, dict) and c.get('type') == 'tool_use']
            r = requests.get(mid)
            if r is None:
                requests[mid] = {'id': mid, 'model': model, 'u': u, 'when': when, 'tools': tools}
            else:
                if sum(u[k] for k in ('in', 'cw', 'cr', 'out')) > sum(r['u'][k] for k in ('in', 'cw', 'cr', 'out')):
                    r['u'] = u
                r['tools'] += tools
    out = sorted(requests.values(), key=lambda r: r['when'])
    for r in out:
        r['context'] = r['u']['in'] + r['u']['cw'] + r['u']['cr']
        r['cost'] = spend.price(r['model'], r['u']) or 0.0
    return out, results, title, cwd


def first_index(turns, test):
    return next((i for i, t in enumerate(turns) if any(test(c) for c in t['tools'])), None)


def measure_session(path):
    """Return the measured figures of one fixer session and its forks, or None when it never read its prompt file."""
    turns, results, title, cwd = read_thread(path)
    if not turns:
        return None
    prompt_read = first_index(turns, lambda c: c.get('name') == 'Read'
                              and (c.get('input') or {}).get('file_path', '').endswith('/prompt.md'))
    if prompt_read is None or prompt_read + 1 >= len(turns):
        return None
    setup_end = prompt_read + 1
    first_edit = first_index(turns, lambda c: c.get('name') in EDIT_TOOLS
                             and not WORK_PATH.search((c.get('input') or {}).get('file_path', '')))
    first_spawn = first_index(turns, lambda c: c.get('name') in ('Agent', 'Task'))

    findings = 0
    for t in turns:
        for c in t['tools']:
            fp = (c.get('input') or {}).get('file_path', '')
            if c.get('name') == 'Read' and REVIEW_FILE.search(fp):
                findings = max(findings, len(FINDING_LINE.findall(results.get(c.get('id'), ''))))
    dispositions = collections.Counter()
    for t in turns:
        for c in t['tools']:
            inp = c.get('input') or {}
            if c.get('name') == 'Write' and FIXER_REPORT.search(inp.get('file_path', '')):
                dispositions = collections.Counter(DISPOSITION.findall(inp.get('content', '')))

    main_ids = {t['id'] for t in turns}
    sid = os.path.basename(path)[:-len('.jsonl')]
    forks = []
    for fp in glob.glob(os.path.join(os.path.dirname(path), sid, 'subagents', '*.jsonl')):
        fturns, _, _, _ = read_thread(fp, skip_ids=main_ids)
        if not fturns:
            continue
        parts = collections.Counter()
        for t in fturns:
            parts.update(spend.price_parts(t['model'], t['u']))
        forks.append({'start': fturns[0]['when'], 'inherited': fturns[0]['context'], 'turns': len(fturns),
                      'cost': sum(t['cost'] for t in fturns), 'reads': fturns[0]['u']['cr'],
                      'writes': fturns[0]['u']['cw'], 'model': fturns[0]['model'], 'parts': parts,
                      'miss': fturns[0]['u']['cw'] > MISS_WRITE
                      and fturns[0]['u']['cr'] < MISS_READ_SHARE * fturns[0]['context'],
                      'turn_contexts': [t['context'] for t in fturns]})
    forks.sort(key=lambda f: f['start'])
    return {'path': path, 'title': title, 'cwd': cwd, 'turns': turns, 'setup_end': setup_end, 'first_edit': first_edit,
            'first_spawn': first_spawn, 'findings': findings, 'dispositions': dispositions, 'forks': forks}


def after_turn_kind(turn):
    """Name what a main turn after the fan spawn does, from its tool calls."""
    calls = turn['tools']
    paths = [(c.get('input') or {}).get('file_path', '') for c in calls]
    commands = [(c.get('input') or {}).get('command', '') for c in calls]
    if any('.lens-' in p for p in paths):
        return 'writes a lens report'
    if any(FIXER_REPORT.search(p) for p in paths):
        return 'writes the fixer report'
    if any('await' in c for c in commands):
        return 'waits for the forks'
    if any(c.get('name') in EDIT_TOOLS for c in calls):
        return 'edits code again'
    if any(c.get('name') == 'Bash' for c in calls):
        return 'runs a command'
    if any(c.get('name') == 'Read' for c in calls):
        return 'reads'
    if calls:
        return 'other tool'
    return 'no tool: text or final reply'


def read_price(model):
    return spend.PRICES[model][3] / 1e6


def write_price(model):
    return spend.PRICES[model][1] / 1e6


def split_b(s):
    """Estimate split (b): the session forks the fixing work, so its later turns and check forks never carry it.

    The fix fork inherits the context just before the first code edit and does today's fixing turns unchanged.
    The main session takes back a summary, so every turn after the spawn and every check-fork turn
    reads the fix history less that summary.
    The extra cost is the fix fork's start and one more main turn, each reading the pre-fix context and writing a summary.
    """
    t = s['turns']
    if s['first_edit'] is None or s['first_spawn'] is None or s['first_spawn'] <= s['first_edit']:
        return None
    before_fix = t[s['first_edit']]['context']
    history = max(0, t[s['first_spawn']]['context'] - before_fix - FIX_SUMMARY_TOKENS)
    model = t[0]['model']
    later_main_turns = len(t) - s['first_spawn']
    fork_turns = sum(f['turns'] for f in s['forks'] if f['start'] >= t[s['first_spawn']]['when'])
    saving = history * read_price(model) * (later_main_turns + fork_turns)
    extra = 2 * (before_fix * read_price(model) + FIX_SUMMARY_TOKENS * write_price(model))
    return {'history': history, 'saving': saving, 'extra': extra, 'net': saving - extra,
            'later_main_turns': later_main_turns, 'fork_turns': fork_turns}


def split_a(s):
    """Estimate split (a): cold fixers, each taking up to two findings in turn.

    The fixing turns, from the first code edit to the fan spawn, are cut into one equal run of turns per cold fixer.
    A later cold fixer reads none of the earlier fixers' history, but pays today's setup turns again
    and writes the orientation, the context the session built between its setup and its first edit.
    Each cold fixer runs its own check fan, of today's size, whose forks inherit only that fixer's context.
    """
    t = s['turns']
    n = s['findings']
    if n < 2 or s['first_edit'] is None or s['first_spawn'] is None or s['first_spawn'] <= s['first_edit']:
        return None
    k = math.ceil(n / FINDINGS_PER_COLD_FIXER)
    model = t[0]['model']
    work = list(range(s['first_edit'], s['first_spawn']))
    size = max(1, math.ceil(len(work) / k))
    groups = [work[i:i + size] for i in range(0, len(work), size)]
    k = len(groups)
    if k < 2:
        return None
    setup_cost = sum(x['cost'] for x in t[:s['setup_end'] + 1])
    orientation = max(0, t[s['first_edit']]['context'] - t[s['setup_end']]['context'])
    saving = 0.0
    for g in groups[1:]:
        dropped = max(0, t[g[0]]['context'] - t[s['first_edit']]['context'])
        saving += dropped * read_price(model) * len(g)
    extra = (k - 1) * (setup_cost + orientation * write_price(model))
    fan = [f for f in s['forks'] if f['start'] >= t[s['first_spawn']]['when']]
    fan_cost = sum(f['cost'] for f in fan)
    # Each later fixer's fan inherits about a fixer's own context, today's fan context less the fixing done before it.
    fan_extra = 0.0
    for g in groups[1:]:
        dropped = max(0, t[g[0]]['context'] - t[s['first_edit']]['context'])
        fan_extra += fan_cost - dropped * read_price(model) * sum(f['turns'] for f in fan)
    return {'fixers': k, 'saving': saving, 'extra': extra + fan_extra, 'net': saving - extra - fan_extra}


def quantiles(values):
    v = sorted(values)
    if not v:
        return ('-', '-', '-', '-')
    q = lambda f: format(v[min(len(v) - 1, int(f * len(v)))], ',')
    return (format(sum(v) // len(v), ','), q(0.5), q(0.9), format(v[-1], ','))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--from', dest='lo', default='2026-12-03')
    ap.add_argument('--to', dest='hi', default='2026-12-10')
    ap.add_argument('--tsv', default='')
    args = ap.parse_args()
    lo = datetime.date.fromisoformat(args.lo)
    hi = datetime.date.fromisoformat(args.hi)
    cutoff = datetime.datetime.combine(lo - datetime.timedelta(days=1), datetime.time()).timestamp()

    sessions = []
    for root in spend.ACCOUNT_ROOTS:
        for path in glob.glob(root + '/projects/*/*.jsonl'):
            if os.path.getmtime(path) < cutoff:
                continue
            with open(path, errors='replace') as fh:
                head = fh.read()
            if '"customTitle"' not in head or ':' + FIXER_ROLE not in head:
                continue
            s = measure_session(path)
            if s is None or spend.role_of(s['title']) != FIXER_ROLE:
                continue
            if not lo <= s['turns'][0]['when'].date() <= hi:
                continue
            sessions.append(s)
    # A session copied into two config directories counts once.
    unique = {}
    for s in sessions:
        unique.setdefault((s['title'], s['turns'][0]['id']), s)
    sessions = sorted(unique.values(), key=lambda s: s['turns'][0]['when'])

    main_cost = sum(t['cost'] for s in sessions for t in s['turns'])
    fork_cost = sum(f['cost'] for s in sessions for f in s['forks'])
    print('# Fixer sessions\n')
    print(f'sessions {len(sessions)}, runs {len({s["cwd"] for s in sessions})}, main cost {spend.money(main_cost)}, '
          f'fork cost {spend.money(fork_cost)}, forks {sum(len(s["forks"]) for s in sessions)}')
    models = collections.Counter(t['model'] for s in sessions for t in s['turns'])
    print('main models:', dict(models))

    print('\n# Context per session\n')
    rows = []
    for label, values in (
            ('turns', [len(s['turns']) for s in sessions]),
            ('setup context', [s['turns'][s['setup_end']]['context'] for s in sessions]),
            ('context at the first code edit', [s['turns'][s['first_edit']]['context'] for s in sessions
                                                if s['first_edit'] is not None]),
            ('context at the fan spawn', [s['turns'][s['first_spawn']]['context'] for s in sessions
                                          if s['first_spawn'] is not None]),
            ('largest context', [max(t['context'] for t in s['turns']) for s in sessions]),
            ('mean context over the turns', [sum(t['context'] for t in s['turns']) // len(s['turns']) for s in sessions]),
            ('findings in the review', [s['findings'] for s in sessions]),
            ('findings fixed', [s['dispositions'].get('fixed', 0) for s in sessions]),
            ('forks', [len(s['forks']) for s in sessions]),
            ('context a fork inherits', [f['inherited'] for s in sessions for f in s['forks']]),
            ('fork turns', [f['turns'] for s in sessions for f in s['forks']])):
        rows.append((label, len(values)) + quantiles(values))
    print(spend.table(['figure', 'n', 'mean', 'median', '90th percentile', 'largest'], rows))
    disp = collections.Counter()
    for s in sessions:
        disp.update(s['dispositions'])
    print('\ndispositions:', dict(disp))
    no_edit = sum(1 for s in sessions if s['first_edit'] is None)
    no_fan = sum(1 for s in sessions if s['first_spawn'] is None)
    print('sessions with no code edit:', no_edit, ' with no fork:', no_fan)

    print('\n# Where a fixer session spends, by phase\n')
    phase = collections.Counter()
    for s in sessions:
        t = s['turns']
        e = s['first_edit'] if s['first_edit'] is not None else len(t)
        f = s['first_spawn'] if s['first_spawn'] is not None else len(t)
        for i, x in enumerate(t):
            if i <= s['setup_end']:
                phase['setup'] += x['cost']
            elif i < min(e, f):
                phase['orientation, to the first code edit'] += x['cost']
            elif i < f:
                phase['fixing, to the fan spawn'] += x['cost']
            else:
                phase['after the spawn: wait, reports'] += x['cost']
        for fk in s['forks']:
            phase['check forks'] += fk['cost']
    whole = sum(phase.values())
    print(spend.table(['phase', 'cost', 'share'], [(k, spend.money(v), spend.pct(v, whole)) for k, v in phase.items()]))

    print('\n# Check forks: cost by part, and starts that missed the cache\n')
    fparts = collections.Counter()
    misses = collections.Counter()
    for s in sessions:
        for f in s['forks']:
            fparts.update(f['parts'])
            key = ('after ' if f['start'] >= FORK_TTL_FIX else 'before ') + ('missed' if f['miss'] else 'hit')
            misses[key + ' n'] += 1
            misses[key + ' $'] += f['cost']
    print(spend.table(['part', 'cost'], [(k, spend.money(v)) for k, v in fparts.items()]))
    print('\nfork starts:', {k: (spend.money(v) if k.endswith('$') else v) for k, v in misses.items()})

    print('\n# After the fan spawn: the main session\n')
    after = collections.Counter()
    by_kind = collections.Counter()
    for s in sessions:
        t = s['turns']
        if s['first_spawn'] is None:
            continue
        for prev, x in zip(t[s['first_spawn']:], t[s['first_spawn'] + 1:]):
            p = spend.price_parts(x['model'], x['u'])
            after.update(p)
            after['turns'] += 1
            if x['when'] - prev['when'] > spend.CACHE_LIFETIME and x['u']['cw'] > 20_000:
                after['rewrites'] += 1
                after['rewrite $'] += p['cw']
        after['spawn turn $'] += t[s['first_spawn']]['cost']
        for x in t[s['first_spawn'] + 1:]:
            kind = after_turn_kind(x)
            by_kind[kind + ' turns'] += 1
            by_kind[kind + ' $'] += x['cost']
            by_kind[kind + ' output $'] += spend.price_parts(x['model'], x['u'])['out']
    print({k: (spend.money(v) if k in ('in', 'cw', 'cr', 'out', 'rewrite $', 'spawn turn $') else v) for k, v in after.items()})
    print(spend.table(['turn after the spawn', 'turns', 'cost', 'of it output'],
                      [(k, by_kind[k + ' turns'], spend.money(by_kind[k + ' $']), spend.money(by_kind[k + ' output $']))
                       for k in sorted({k.rsplit(' ', 1)[0] for k in by_kind if k.endswith(' turns')})]))

    print('\n# A cold checker in place of each fork that hit the cache\n')
    # Same own growth either way; a fork pays its inherited context as reads, a cold checker its start context as a write.
    breakeven = []
    for s in sessions:
        for f in s['forks']:
            if f['miss']:
                continue
            r = read_price(f['model'])
            w = write_price(f['model'])
            inherited_cost = f['inherited'] * r * f['turns'] + f['writes'] * w
            breakeven.append(int(inherited_cost / (w + r * (f['turns'] - 1))))
    print(spend.table(['figure', 'n', 'mean', 'median', '90th percentile', 'largest'],
                      [('cold start context at which a cold checker costs the same', len(breakeven))
                       + quantiles(breakeven)]))
    print('forks where a cold checker on the floor setup would cost less:',
          sum(1 for b in breakeven if b > COLD_CHECKER_FLOOR), 'of', len(breakeven))

    print('\n# By findings in the review\n')
    buckets = collections.defaultdict(list)
    for s in sessions:
        n = s['findings']
        buckets['0' if n == 0 else '1' if n == 1 else '2-3' if n <= 3 else '4-6' if n <= 6 else '7+'].append(s)
    rows = []
    for b in ('0', '1', '2-3', '4-6', '7+'):
        ss = buckets.get(b, [])
        if not ss:
            continue
        cost = sum(t['cost'] for s in ss for t in s['turns']) + sum(f['cost'] for s in ss for f in s['forks'])
        rows.append((b, len(ss), spend.money(cost / len(ss)),
                     format(sum(len(s['turns']) for s in ss) / len(ss), '.0f'),
                     format(sum(sum(t['context'] for t in s['turns']) // len(s['turns']) for s in ss) // len(ss), ','),
                     format(sum(max(t['context'] for t in s['turns']) for s in ss) // len(ss), ','),
                     format(sum(f['inherited'] for s in ss for f in s['forks']) // max(1, sum(len(s['forks']) for s in ss)), ',')))
    print(spend.table(['findings', 'sessions', 'mean cost with forks', 'mean turns', 'mean context', 'mean largest context',
                       'mean context a fork inherits'], rows))

    print('\n# Split estimates\n')
    for name, fn in (('(b) fork the fixing work', split_b), ('(a) cold fixers, two findings each', split_a)):
        est = [x for x in (fn(s) for s in sessions) if x]
        saving = sum(x['saving'] for x in est)
        extra = sum(x['extra'] for x in est)
        print(f'{name}: sessions it applies to {len(est)}, read saving {spend.money(saving)}, '
              f'extra cost {spend.money(extra)}, net {spend.money(saving - extra)}, '
              f'share of fixer spend {spend.pct(saving - extra, main_cost + fork_cost)}')
        if fn is split_b:
            print('   mean fix history dropped', format(sum(x['history'] for x in est) // max(1, len(est)), ','),
                  'tokens, mean later main turns', format(sum(x['later_main_turns'] for x in est) / max(1, len(est)), '.1f'),
                  ', mean check-fork turns', format(sum(x['fork_turns'] for x in est) / max(1, len(est)), '.1f'))
        else:
            print('   mean cold fixers', format(sum(x['fixers'] for x in est) / max(1, len(est)), '.1f'))

    if args.tsv:
        with open(args.tsv, 'w') as fh:
            fh.write('\t'.join(['session', 'start', 'model', 'turns', 'findings', 'fixed', 'setup_end_turn', 'first_edit_turn',
                                'fan_spawn_turn', 'main_cost', 'forks', 'fork_cost', 'fork_inherited', 'fork_turns',
                                'turn_contexts']) + '\n')
            for s in sessions:
                t = s['turns']
                fh.write('\t'.join(str(x) for x in [
                    s['title'], t[0]['when'].strftime('%Y-%m-%d %H:%M'), t[0]['model'].replace('claude-', ''), len(t),
                    s['findings'], s['dispositions'].get('fixed', 0), s['setup_end'],
                    '' if s['first_edit'] is None else s['first_edit'], '' if s['first_spawn'] is None else s['first_spawn'],
                    format(sum(x['cost'] for x in t), '.4f'), len(s['forks']), format(sum(f['cost'] for f in s['forks']), '.4f'),
                    ','.join(str(f['inherited']) for f in s['forks']), ','.join(str(f['turns']) for f in s['forks']),
                    ','.join(str(x['context']) for x in t)]) + '\n')


if __name__ == '__main__':
    main()
