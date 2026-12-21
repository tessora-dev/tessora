"""One Mac, two Orca workspaces, one durable PR handoff. Standard library only."""
import argparse
import fcntl
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
C = json.loads((ROOT / 'policies/queue.json').read_text())
HOME = Path.home() / 'Library/Application Support/TessoraAgentOps'
STATE = HOME / ('queue-%s.json' % C['pr'])
REPO = C['repo']
PR = C['pr']
SHA = r'[0-9a-f]{40}'
ROLES = ('implement', 'review')


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def api(path, pages=False):
    cmd = ['gh', 'api', '--hostname', 'github.com', 'repos/' + REPO + '/' + path]
    if pages:
        cmd.extend(['--paginate', '--slurp'])
    r = subprocess.run(cmd, capture_output=True, text=True, timeout=18, check=True)
    data = json.loads(r.stdout)
    return [item for page in data for item in page] if pages else data


def snapshot():
    p = api('pulls/%s' % PR)
    require(p['state'] == 'open' and p['draft'] and not p['merged'], 'PR must be open and draft')
    for key in ('head', 'base'):
        require(p[key]['repo']['full_name'] == REPO and p[key]['ref'] == C[key],
                'Unexpected repository or branch')
        require(re.fullmatch(SHA, p[key]['sha']), 'Bad commit ID')
    require(p['user']['login'] == C['owner'], 'Unexpected PR owner')
    issue = api('issues/%s' % C['issue'])
    require(issue['state'] == 'open' and 'pull_request' not in issue, 'Control issue closed or invalid')
    comments = api('issues/%s/comments?per_page=100' % C['issue'], True)
    return p['head']['sha'], p['base']['sha'], comments


def control(comments, after):
    pat = r'/tessora (pause|resume|review|implement) ' + str(PR) + ' (' + SHA + ')'
    accepted = []
    for c in comments:
        if c['id'] <= after or c['user']['login'] != C['owner']:
            continue
        if c['created_at'] != c['updated_at']:
            continue
        match = re.fullmatch(pat, c['body'].strip())
        if match:
            accepted.append((c['id'], *match.groups()))
    return sorted(accepted)


def plan(s, head, base, comments):
    if not s:
        s.update(cursor=max([c['id'] for c in comments] or [0]), seen=C['baseline'],
                 base=base, count=0, next=None, active=None, paused=False, reviewed=[C['baseline']])
    if s['base'] != base:
        raise ValueError('PR base changed. Reconcile before restarting.')
    if head != s['seen'] and not s['active']:
        s.update(seen=head, next=None if head in s['reviewed'] else 'review', evidence=None)
    for cid, action, sha in control(comments, s['cursor']):
        if action == 'pause':
            s['paused'] = True
        elif sha == head and action == 'resume':
            s['paused'] = False
        elif sha == head and not s['active'] and not s['paused']:
            if action == 'implement' and head in s['reviewed']:
                s.update(next='implement', evidence=cid)
            elif action == 'review' and head not in s['reviewed']:
                s.update(next='review', evidence=cid)
        s['cursor'] = cid
    if s['active'] or s['paused'] or s.get('blocked'):
        return None
    if s['next'] == 'implement' and s['count'] >= C['max_fixes']:
        s['blocked'] = 'Fix limit reached. Owner decision required.'
        return None
    return s['next']


def claim(s, role, head, directory):
    require(directory == Path.cwd().resolve(), 'Wrong Orca workspace')
    require(s['next'] == role and not s['active'] and not s['paused'] and not s.get('blocked'),
            'No eligible task')
    if role == 'implement':
        require(s['count'] < C['max_fixes'], 'Fix limit reached')
        s['count'] += 1
    s['active'] = dict(role=role, head=head, token=secrets.token_hex(12),
                       started=int(time.time()), evidence=s.get('evidence'), previous=s['reviewed'][-1])
    s['next'] = None
    return s['active']


def finish(s, token, result, head, evidence):
    job = s['active']
    require(job and job['token'] == token, 'Wrong claim token')
    before = job['head']
    if result == 'blocked':
        s['blocked'] = 'See the last PR report before unlocking'
    elif job['role'] == 'review':
        require(result in ('changes', 'verified'), 'Unexpected review result')
        require(head == before, 'Head moved. Report blocked and reconcile.')
        s['reviewed'].append(before)
        s['next'] = 'implement' if result == 'changes' else None
    else:
        require(result == 'ready' and head != before and head not in s['reviewed'],
                'Expected a new published candidate')
        s['next'] = 'review'
    s.update(active=None, seen=head, evidence=evidence, last=result)


def save(s):
    with tempfile.NamedTemporaryFile('w', dir=HOME, delete=False) as f:
        json.dump(s, f, indent=2)
        f.flush()
        os.fsync(f.fileno())
    os.replace(f.name, STATE)


def main():
    p = argparse.ArgumentParser()
    sub = p.add_subparsers(dest='op', required=True)
    for op in ('status', 'pause', 'resume', 'inspect'):
        sub.add_parser(op)
    for op in ('check', 'claim'):
        sub.add_parser(op).add_argument('role', choices=ROLES)
    f = sub.add_parser('finish')
    f.add_argument('token')
    f.add_argument('result', choices=['ready', 'verified', 'changes', 'blocked'])
    f.add_argument('comment', type=int, help='ID of your new PR conversation comment')
    unlock = sub.add_parser('recover')
    unlock.add_argument('sha')
    unlock.add_argument('--confirm-idle', action='store_true', required=True)
    a = p.parse_args()
    os.umask(0o077)
    HOME.mkdir(mode=0o700, parents=True, exist_ok=True)
    with (HOME / 'queue.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        s = json.loads(STATE.read_text()) if STATE.is_file() else {}
        if a.op == 'status':
            visible = dict(s, local_pause=(HOME / 'PAUSED').exists())
            if s.get('active'):
                visible['active'] = {k:v for k,v in s['active'].items() if k != 'token'}
            print(json.dumps(visible, indent=2))
            return 0
        if a.op == 'pause':
            (HOME / 'PAUSED').touch()
            return 0
        if a.op == 'resume':
            (HOME / 'PAUSED').unlink(missing_ok=True)
            return 0
        if (HOME / 'PAUSED').exists() and a.op in ('check', 'claim'):
            return 1
        head, base, comments = snapshot()
        if head != s.get('seen', C['baseline']) and a.op != 'recover':
            cmp = api('compare/%s...%s?per_page=1' % (s.get('seen', C['baseline']), head))
            require(cmp['status'] == 'ahead', 'Unexpected branch rewrite. Reconcile with owner.')
        if a.op == 'recover':
            require(a.sha == head and s and (s['active'] or s.get('blocked')), 'Check SHA and state')
            require(s['base'] == base, 'Reconcile changed base manually')
            s.update(active=None, blocked=None, next=None, seen=head, paused=True,
                     cursor=max([c['id'] for c in comments] or [0]))
            save(s)
            return 0
        role = plan(s, head, base, comments)
        if a.op == 'inspect':
            print(json.dumps(dict(head=head, base=base, eligible=role, paused=s['paused'],
                                  local_pause=(HOME/'PAUSED').exists(), blocked=s.get('blocked'))))
            return 0
        if a.op == 'finish':
            c = api('issues/comments/%s' % a.comment)
            job = s['active']
            require(job and job['token'] == a.token, 'Wrong claim token')
            require(c['user']['login'] == C['owner'] and
                    c['issue_url'] == 'https://api.github.com/repos/%s/issues/%s' % (REPO, PR),
                    'Expected an owner report on this PR')
            prefix = 'AgentOps %s %s %s' % (job['role'], a.result, head)
            require(c['body'].splitlines()[0] == prefix and c['created_at'] == c['updated_at'],
                    'Report header must be ' + prefix)
            require(a.comment not in s.get('reports', []), 'Report already consumed')
            finish(s, a.token, a.result, head, a.comment)
            s.setdefault('reports', []).append(a.comment)
            save(s)
            print('Recorded', a.result)
            return 0
        save(s)
        if role != a.role:
            return 1
        if a.op == 'claim':
            paths = json.loads((HOME / 'workspaces.json').read_text())
            job = claim(s, role, head, Path(paths[role]).resolve())
            save(s)
            print(json.dumps(dict(job=job, base=base, pr=PR, repo=REPO)))
        return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, OSError, subprocess.SubprocessError, KeyError, TypeError, IndexError) as error:
        print('AgentOps stopped:', error, file=sys.stderr)
        sys.exit(2)
