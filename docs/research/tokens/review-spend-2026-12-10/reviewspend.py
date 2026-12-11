"""Price the Code-Review rows of the runs that started in a time window, per run, role and session.

Reads the same transcripts as the 2026-12-02 spend study and prices them with its table and rules,
importing `spend.py` from that study's folder, so the figures compare with it.
A run is a worktree that holds a run session; its start is its earliest priced message.
Every run whose start falls in the window counts, with all of its messages up to the time the script runs.

    python3 -I reviewspend.py [--after 2026-12-10T15:51:09+01:00] [--before 2026-12-10T16:55:00+01:00]

Prints the markdown tables of the report beside this script:
per-run and per-session tables when the window holds few runs,
and in any window the summaries and the Code-Review cost per run by role, over every hub and per hub.
"""

import argparse
import collections
import datetime
import glob
import json
import os
import subprocess
import sys

ROOT = subprocess.run(['git', 'rev-parse', '--show-toplevel'], capture_output=True, text=True, check=True).stdout.strip()
sys.path.insert(0, os.path.join(ROOT, 'docs', 'research', 'tokens', 'spend-2026-12-02'))
# Keep the import from writing a bytecode cache into the earlier study's folder.
sys.dont_write_bytecode = True
import spend  # noqa: E402

CODE_REVIEW_ROLES = ('code-burler-review', 'code-burler-fix', 'code-bouncer-seed', 'code-bouncer-judge',
                     'code-bouncer-verify', 'arbiter')
BOUNCER_ROLES = ('code-bouncer-seed', 'code-bouncer-judge', 'code-bouncer-verify')
FORK_MISS_WRITE = 50_000
FORK_MISS_READ_SHARE = 0.2
# A window with at most this many runs prints its per-run and per-session tables.
DETAIL_RUNS = 20
# The rows of the report's per-run comparison: label, role and whether the row counts the role's forks.
PER_RUN_ROWS = (
    ('reviewers, main session', 'code-burler-review', False),
    ("reviewers' lens forks", 'code-burler-review', True),
    ('fixers, main session', 'code-burler-fix', False),
    ("fixers' check forks", 'code-burler-fix', True),
    ('bouncer seed', 'code-bouncer-seed', False),
    ('bouncer judge', 'code-bouncer-judge', False),
    ('bouncer verify', 'code-bouncer-verify', False),
    ('arbiter', 'arbiter', False),
)


def load(lo, hi):
    """Read every transcript touched since the day before lo, and return the sessions and priced messages."""
    cutoff = datetime.datetime.combine(lo - datetime.timedelta(days=1), datetime.time()).timestamp()
    sessions = {}
    messages = {}
    seen_compactions = set()
    forkfiles = []
    for root in spend.ACCOUNT_ROOTS:
        account = os.path.basename(root)
        for path in glob.glob(root + '/projects/*/*.jsonl'):
            sid = os.path.basename(path)[:-len('.jsonl')]
            fork_dir = os.path.join(os.path.dirname(path), sid, 'subagents')
            newest = os.path.getmtime(path)
            if os.path.isdir(fork_dir):
                newest = max(newest, os.path.getmtime(fork_dir))
            if newest < cutoff:
                continue
            s = spend.Session(account, sid, path)
            sessions[(account, sid)] = s
            spend.read_file(path, s, None, messages, seen_compactions, lo, hi)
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
        spend.read_file(fp, s, fork, messages, seen_compactions, lo, hi)
    priced = []
    for m in messages.values():
        m['cost'] = spend.price(m['model'], m['u'])
        if m['cost'] is not None:
            priced.append(m)
    return sessions, priced


def threads_of(msgs):
    """Group messages into threads, a main session or one fork, each sorted by time."""
    threads = collections.defaultdict(list)
    for m in msgs:
        threads[(id(m['session']), m['fork']['file'] if m['fork'] else '')].append(m)
    for ms in threads.values():
        ms.sort(key=lambda m: m['when'])
    return threads


def setup_of(ms):
    """Return the setup turns' cost, the setup prompt and the cost of re-reading it later, for one main thread.

    The setup ends with the first message after the session reads its prompt file, as in the 2026-12-02 study.
    """
    idx = next((i for i, m in enumerate(ms) if any(n == 'Read' and p.endswith('/prompt.md') for n, p in m['tools'])),
               None)
    if idx is None or idx + 1 >= len(ms):
        return None
    k = ms[idx + 1]
    prompt = k['u']['in'] + k['u']['cw'] + k['u']['cr']
    setup_cost = sum(m['cost'] for m in ms[:idx + 2])
    reread = sum(prompt * spend.PRICES[m['model']][3] / 1e6 for m in ms[idx + 2:])
    return setup_cost, prompt, reread, idx + 2


def is_miss(first):
    u = first['u']
    return u['cw'] > FORK_MISS_WRITE and u['cr'] < FORK_MISS_READ_SHARE * (u['cr'] + u['cw'])


def miss_excess(first):
    return spend.price_parts(first['model'], first['u'])['cw'] - first['u']['cw'] * spend.PRICES[first['model']][3] / 1e6


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--after', default='2026-12-10T15:51:09+01:00')
    ap.add_argument('--before', default='2026-12-10T16:55:00+01:00')
    args = ap.parse_args()
    after = datetime.datetime.fromisoformat(args.after).astimezone()
    before = datetime.datetime.fromisoformat(args.before).astimezone()
    _, priced = load(after.date(), datetime.date.today())

    run_msgs = collections.defaultdict(list)
    for m in priced:
        s = m['session']
        if s.kind == 'runs':
            run_msgs[(s.hub, s.worktree)].append(m)
    runs = {k: ms for k, ms in run_msgs.items() if after <= min(m['when'] for m in ms) <= before}
    cr_runs = {k: ms for k, ms in runs.items()
               if any(m['session'].role in CODE_REVIEW_ROLES for m in ms)}

    detail = len(runs) <= DETAIL_RUNS
    print(f'runs in the window {len(runs)}, with a Code-Review {len(cr_runs)}, '
          f'reviewer sessions per such run {reviewer_sessions(cr_runs) / max(1, len(cr_runs)):.2f}')
    if detail:
        print_runs(runs, cr_runs)
    print_per_run(cr_runs)
    print_rows(cr_runs)
    print_fork_starts(cr_runs, detail)
    print_setup(cr_runs, detail)
    print_bouncer(cr_runs, detail)


def reviewer_sessions(cr_runs):
    """Count the reviewer main sessions over the runs."""
    return sum(len({m['session'].sid for m in ms if m['session'].role == 'code-burler-review'})
               for ms in cr_runs.values())


def print_per_run(cr_runs):
    """Print the Code-Review cost per run by role and thread kind, over every hub and over each hub alone."""
    print('\n# Code-Review per run, by role, over every hub and per hub\n')
    groups = {'every hub': cr_runs}
    for hub in sorted({hub for hub, _ in cr_runs}):
        groups[hub] = {k: ms for k, ms in cr_runs.items() if k[0] == hub}
    cost = {name: collections.Counter() for name in groups}
    for name, group in groups.items():
        for ms in group.values():
            for m in ms:
                if m['session'].role in CODE_REVIEW_ROLES:
                    cost[name][(m['session'].role, bool(m['fork']))] += m['cost']
    rows = [(label, *(spend.money(cost[n][(role, fork)] / max(1, len(groups[n]))) for n in groups))
            for label, role, fork in PER_RUN_ROWS]
    rows.append(('**all**', *(spend.money(sum(cost[n].values()) / max(1, len(groups[n]))) for n in groups)))
    rows.append(('runs with a Code-Review', *(len(groups[n]) for n in groups)))
    rows.append(('reviewer sessions per run',
                 *(format(reviewer_sessions(groups[n]) / max(1, len(groups[n])), '.2f') for n in groups)))
    print(spend.table(['role', *groups], rows))


def print_runs(runs, cr_runs):
    print('\n# Runs in the window\n')
    rows = []
    for (hub, wt), ms in sorted(runs.items(), key=lambda x: min(m['when'] for m in x[1])):
        cr = sum(m['cost'] for m in ms if m['session'].role in CODE_REVIEW_ROLES)
        names = collections.Counter(m['session'].title for m in ms if not m['fork'])
        reviews = len({m['session'].sid for m in ms if m['session'].role == 'code-burler-review'})
        rows.append((hub, wt, min(m['when'] for m in ms).strftime('%H:%M'), max(m['when'] for m in ms).strftime('%H:%M'),
                     len(names), reviews, spend.money(sum(m['cost'] for m in ms)), spend.money(cr)))
    print(spend.table(['hub', 'run', 'first message', 'last message', 'sessions', 'review sessions', 'run cost',
                       'Code-Review cost'], rows))

    print('\n# Code-Review per run, role and thread kind\n')
    rows = []
    for (hub, wt), ms in sorted(cr_runs.items()):
        threads = threads_of([m for m in ms if m['session'].role in CODE_REVIEW_ROLES])
        agg = collections.defaultdict(lambda: collections.Counter())
        for (sid, fork), tms in threads.items():
            role = tms[0]['session'].role
            c = agg[(role, 'fork' if fork else 'main')]
            c['threads'] += 1
            c['turns'] += len(tms)
            c['$'] += sum(m['cost'] for m in tms)
            c['out'] += sum(m['u']['out'] for m in tms)
            c['cw'] += sum(m['u']['cw'] for m in tms)
            c['cr'] += sum(m['u']['cr'] for m in tms)
        for (role, kind), c in sorted(agg.items()):
            rows.append((wt, role, kind, c['threads'], c['turns'], spend.mtok(c['cr']), spend.mtok(c['cw']),
                         format(c['out'], ','), spend.money(c['$'])))
    print(spend.table(['run', 'role', 'thread', 'threads', 'turns', 'cache read', 'cache write', 'output', 'cost'], rows))


def print_rows(cr_runs):
    print('\n# Code-Review rows over the sample, with the price split\n')
    agg = collections.defaultdict(lambda: collections.Counter())
    for ms in cr_runs.values():
        for m in ms:
            role = m['session'].role
            if role not in CODE_REVIEW_ROLES:
                continue
            c = agg[spend.row_of(role)]
            for k, v in spend.price_parts(m['model'], m['u']).items():
                c['$' + k] += v
            c['$'] += m['cost']
            c['fork$'] += m['cost'] if m['fork'] else 0
    rows = [(k, spend.money(c['$']), spend.money(c['$'] / len(cr_runs)), spend.money(c['fork$']),
             spend.money(c['$cr']), spend.money(c['$cw']), spend.money(c['$out']))
            for k, c in sorted(agg.items(), key=lambda x: -x[1]['$'])]
    total = sum(c['$'] for c in agg.values())
    rows.append(('**all**', spend.money(total), spend.money(total / max(1, len(cr_runs))), '', '', '', ''))
    print(spend.table(['row', 'cost', 'per run', 'of it forks', '$ read', '$ write', '$ output'], rows))
    models = collections.Counter()
    sessions = collections.defaultdict(set)
    forks = collections.Counter()
    for ms in cr_runs.values():
        for m in ms:
            if m['session'].role in CODE_REVIEW_ROLES:
                models[(m['session'].role, m['model'], 'fork' if m['fork'] else 'main')] += m['cost']
                sessions[m['session'].role].add(m['session'].sid)
    for ms in cr_runs.values():
        for (sid, fork), tms in threads_of(ms).items():
            if fork and tms[0]['session'].role in CODE_REVIEW_ROLES:
                forks[tms[0]['session'].role] += 1
    print('\nmodels:', {' / '.join(k): spend.money(v) for k, v in sorted(models.items())})
    print('main sessions per role:', {k: len(v) for k, v in sorted(sessions.items())})
    print('forks per role:', dict(sorted(forks.items())))


def print_fork_starts(cr_runs, detail):
    print('\n# Fork starts\n')
    rows = []
    misses = collections.Counter()
    for (hub, wt), ms in sorted(cr_runs.items()):
        for (sid, fork), tms in threads_of(ms).items():
            if not fork or tms[0]['session'].role not in CODE_REVIEW_ROLES:
                continue
            f = tms[0]
            role = f['session'].role
            misses[(role, 'forks')] += 1
            if is_miss(f):
                misses[(role, 'misses')] += 1
                misses[(role, '$ above a read')] += miss_excess(f)
            rows.append((wt, role, f['when'].strftime('%H:%M:%S'), format(f['u']['cr'], ','),
                         format(f['u']['cw'], ','), 'miss' if is_miss(f) else '',
                         spend.money(miss_excess(f)) if is_miss(f) else '', spend.money(sum(m['cost'] for m in tms))))
    if detail:
        print(spend.table(['run', 'role', 'start', 'read at start', 'written at start', 'miss', 'cost above a read',
                           'fork cost'], sorted(rows)))
    print({' / '.join(k): (spend.money(v) if k[1].startswith('$') else v) for k, v in sorted(misses.items())})


def print_setup(cr_runs, detail):
    print('\n# Setup per Code-Review session\n')
    rows = []
    per_role = collections.defaultdict(lambda: collections.Counter())
    for (hub, wt), ms in sorted(cr_runs.items()):
        for (sid, fork), tms in threads_of(ms).items():
            s = tms[0]['session']
            if fork or s.role not in CODE_REVIEW_ROLES:
                continue
            st = setup_of(tms)
            main_cost = sum(m['cost'] for m in tms)
            if st is None:
                rows.append((wt, s.title.split(':')[-1], tms[0]['when'].strftime('%H:%M'), len(tms), '-', '-', '-',
                             spend.money(main_cost), '-'))
                continue
            setup_cost, prompt, reread, _ = st
            c = per_role[s.role]
            c['n'] += 1
            c['prompt'] += prompt
            c['turns'] += len(tms)
            c['$setup'] += setup_cost
            c['$reread'] += reread
            c['$main'] += main_cost
            rows.append((wt, s.title.split(':')[-1], tms[0]['when'].strftime('%H:%M'), len(tms), format(prompt, ','),
                         spend.money(setup_cost), spend.money(reread), spend.money(main_cost),
                         spend.pct(setup_cost + reread, main_cost)))
    if detail:
        print(spend.table(['run', 'session', 'start', 'turns', 'setup prompt', '$ setup turns', '$ re-reading it later',
                           '$ main session', 'setup share'], rows))
        print()
    print(spend.table(['role', 'sessions', 'mean setup prompt', 'mean turns', '$ setup turns', '$ re-reading it',
                       '$ main sessions', 'setup share'],
                      [(r, c['n'], format(c['prompt'] // c['n'], ','), format(c['turns'] / c['n'], '.1f'),
                        spend.money(c['$setup']), spend.money(c['$reread']), spend.money(c['$main']),
                        spend.pct(c['$setup'] + c['$reread'], c['$main']))
                       for r, c in sorted(per_role.items())]))


def print_bouncer(cr_runs, detail):
    """Estimate what one bouncer session a run would save against one session a pass.

    One session would pay the setup turns once a run and carry each pass's context into the next.
    A pass that starts more than five minutes after the last one ended would write that context to the cache again.
    """
    print('\n# Bouncer: one session a run instead of one a pass\n')
    rows = []
    totals = collections.Counter()
    gap_hist = collections.Counter()
    for (hub, wt), ms in sorted(cr_runs.items()):
        passes = []
        for (sid, fork), tms in threads_of(ms).items():
            s = tms[0]['session']
            if fork or s.role not in BOUNCER_ROLES:
                continue
            passes.append((tms[0]['when'], tms[-1]['when'], s.role, setup_of(tms), sum(m['cost'] for m in tms), tms))
        if not passes:
            continue
        passes.sort(key=lambda p: p[0])
        later_setup = sum(p[3][0] for p in passes[1:] if p[3])
        carried = 0.0
        rewrite = 0.0
        context = 0
        for prev, cur in zip(passes, passes[1:]):
            last = prev[5][-1]
            context = max(context, last['u']['in'] + last['u']['cw'] + last['u']['cr'])
            model = cur[5][0]['model']
            gap = cur[0] - prev[1]
            minutes = gap.total_seconds() / 60
            gap_hist['under 5 minutes' if minutes <= 5 else '5 to 60 minutes' if minutes <= 60 else 'over an hour'] += 1
            if gap > spend.CACHE_LIFETIME:
                rewrite += context * (spend.PRICES[model][1] - spend.PRICES[model][3]) / 1e6
            carried += context * spend.PRICES[model][3] / 1e6 * len(cur[5])
        gaps = ', '.join(format((b[0] - a[1]).total_seconds() / 60, '.0f') for a, b in zip(passes, passes[1:]))
        cost = sum(p[4] for p in passes)
        setup_all = sum(p[3][0] for p in passes if p[3])
        totals.update({'runs': 1, 'sessions': len(passes), '$': cost, '$setup': setup_all, '$later': later_setup,
                       '$rewrite': rewrite, '$carried': carried})
        rows.append((wt, len(passes), ' > '.join(p[2].split('-')[-1] for p in passes), gaps, spend.money(cost),
                     spend.money(setup_all), spend.money(later_setup), spend.money(rewrite), spend.money(carried),
                     spend.money(later_setup - rewrite - carried)))
    if detail:
        print(spend.table(['run', 'sessions', 'passes', 'gaps between passes, minutes', '$ bouncer', '$ setup turns',
                           '$ setup turns after the first session', '$ cache re-write after a gap',
                           '$ reading the carried context', '$ net saving'], rows))
    print('\ntotals:', {k: (spend.money(v) if k.startswith('$') else v) for k, v in totals.items()},
          ' net saving:', spend.money(totals['$later'] - totals['$rewrite'] - totals['$carried']))
    print('gaps between passes:', dict(gap_hist))


if __name__ == '__main__':
    main()
