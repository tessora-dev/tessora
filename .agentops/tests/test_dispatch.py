from pathlib import Path
import importlib.util
import json
import tempfile
import unittest
from unittest.mock import patch


def module(name):
    f = Path(__file__).resolve().parents[1] / 'scripts' / (name+'.py')
    spec = importlib.util.spec_from_file_location('ops_'+name, f)
    m = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(m)
    return m


q, s = module('queue'), module('setup')
A, B, D = q.C['reviewed'], 'b'*40, 'd'*40
START = 'AgentOps v0.2 ENABLED'
I = f'dispatch implement 18 19 {A} P1 -'
R = f'dispatch review 18 19 {B} P1 -'
NEW = f'dispatch implement 27 0 {D} P2 24,26'


def events(*lines):
    return [dict(id=i, user=dict(login=q.OWNER), body=line if line == START else q.PREFIX+line,
                 created_at='x', updated_at='x') for i,line in enumerate(lines,1)]


def pick(*lines, role='implement', active=None):
    return q.eligible(events(START,*lines), role, active or {})


class Dispatch(unittest.TestCase):
    def test_disabled(self):
        self.assertFalse(q.eligible(events(I), 'implement', {}))
        self.assertFalse(pick(I, 'pause'))
        self.assertTrue(pick(I, 'pause', 'resume'))

    def test_identity(self):
        c = events(START,I,I)
        c[1]['user']['login'] = 'other'
        c[2]['updated_at'] = 'later'
        self.assertFalse(q.eligible(c, 'implement', {}))

    def test_injection(self):
        for bad in [I+'; pwd', I+'\nhello', I.replace(A,'abc'), NEW.replace('27','14')]:
            self.assertFalse(pick(bad))

    def test_order(self):
        self.assertEqual([x['issue'] for x in pick(NEW,I,I)], [18,27])

    def test_exclusivity(self):
        self.assertFalse(pick(I,'ack 2',NEW))
        self.assertFalse(pick(I,active={'review':dict(issue=18,pr=19,role='review')}))
        self.assertTrue(pick(NEW,active={'review':dict(issue=18,pr=19,role='review')}))

    def test_handoff(self):
        stream = [I,'ack 2',f'done 2 ready 19 {B}',R]
        self.assertTrue(pick(*stream,role='review'))
        self.assertFalse(pick(*stream,role='implement'))
        self.assertTrue(pick(*stream,'ack 5',f'done 5 changes 19 {B}',I.replace(A,B)))
        self.assertFalse(pick(*stream,'ack 5',f'done 5 verified 19 {B}',I.replace(A,B)))

    def test_no_duplicate(self):
        self.assertFalse(pick(I,'ack 2',f'done 2 blocked 19 {A}',I))
        self.assertFalse(pick(R.replace(B,A),role='review'))

    def test_maximum(self):
        lines = [I]
        for k in 'bcd':
            sha = k*40
            n = len(lines)+1
            lines.extend([f'ack {n}',f'done {n} ready 19 {sha}',R.replace(B,sha),
                          f'ack {n+3}',f'done {n+3} changes 19 {sha}',I.replace(A,sha)])
        self.assertFalse(pick(*lines))

    def test_new_issue(self):
        j = pick(NEW)[0]
        src = dict(state='open', user=dict(login=q.OWNER), body='AgentOps: ready\nDepends-On: #24,#26')
        closed = dict(state='closed', state_reason='completed')
        with patch.object(q,'api',side_effect=[src,closed,closed,dict(sha=D),[]]):
            self.assertEqual(q.source(j),D)
        for replies in [[src,dict(state='open')],[dict(src,body='AgentOps: ready')],
                        [src,closed,closed,dict(sha=A),[]],[src,closed,closed,dict(sha=D),[1]]]:
            with patch.object(q,'api',side_effect=replies), self.assertRaises(ValueError):
                q.source(j)

    def test_fork(self):
        with patch.object(q,'api',return_value=dict(state='open', draft=True,merged=False,
                          user=dict(login=q.OWNER),base=dict(repo=dict(full_name=q.REPO)),head=dict(repo=dict(full_name='other/repo')))), self.assertRaises(ValueError):
            q.target(18,19)

    def test_completion(self):
        job = dict(pick(I)[0],base=D)
        report = dict(user=dict(login=q.OWNER),body=f'AgentOps v2 2 ready {B}\nTests passed',
                      issue_url='https://api.github.com/repos/tessora-dev/tessora/issues/19',
                      created_at='x',updated_at='x')
        with patch.object(q,'target',return_value=(B,D)), patch.object(q,'publish') as send:
            with patch.object(q,'api',side_effect=[dict(status='ahead'),report]):
                q.complete(job,'ready',19,B,456)
                send.assert_called_once_with(f'done 2 ready 19 {B}')
            for bad in [dict(report,body='fake'),dict(report,updated_at='y')]:
                with patch.object(q,'api',side_effect=[dict(status='ahead'),bad]), self.assertRaises(ValueError):
                    q.complete(job,'ready',19,B,456)

    def test_setup(self):
        selectors = dict(implement='id:1',review='id:2')
        for role, cmd in s.schedules('/path with spaces/python', selectors, selectors).items():
            self.assertIn('--disabled',cmd)
            self.assertIn('check '+role,cmd[cmd.index('--precheck')+1])
            self.assertIn('claim '+role,cmd[cmd.index('--prompt')+1])
            self.assertNotIn('@QUEUE@',str(cmd))
            self.assertIn('TessoraAgentOpsV2',str(cmd))

    def test_local_lock_and_ambiguous_ack(self):
        import sys
        import io
        import contextlib
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            (home/'workspaces.json').write_text(json.dumps({'implement':str(Path.cwd())}))
            with patch.object(q,'HOME',home), patch.object(q,'ledger',return_value=events(START,I)), \
                 patch.object(q,'source',return_value=D), patch.object(q.subprocess,'check_output',return_value=q.OWNER), \
                 patch.object(q,'publish',side_effect=ValueError('unknown result')), \
                 patch.object(sys,'argv',['queue.py','claim','implement']), contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaises(ValueError):
                    q.main()
                self.assertEqual(q.main(),1)
                self.assertEqual(json.loads((home/'active.json').read_text())['implement']['id'],2)

    def test_install_and_duplicate_refusal(self):
        import sys
        import io
        import contextlib
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)/'TessoraAgentOpsV2'
            old = home.parent/'TessoraAgentOps'
            old.mkdir()
            (old/'PAUSED').touch()
            created = []
            args = ['setup.py','--implement','id:a',tmp,'--review','id:b',str(Path(tmp).parent)]
            def run(cmd,cwd=None):
                if cmd[0] == 'gh':
                    return q.OWNER if cmd[-1] == '.login' else A
                if cmd[0] == 'git':
                    return q.C['head'] if cmd[1] == 'branch' else A
                if '--help' in cmd:
                    return '--provider --precheck --workspace --disabled --trigger --timezone'
                if 'create' in cmd:
                    created.append(cmd)
                return '{}'
            with patch.object(s,'HOME',home), patch.object(s,'TARGET',home/'bundle'), \
                 patch.object(s.platform,'system',return_value='Darwin'), patch.object(s,'run',side_effect=run), \
                 patch.object(s.shutil,'which',return_value='/opt/homebrew/bin/gh'), patch.object(s,'validate_worktree'), \
                 patch.object(sys,'argv',args), contextlib.redirect_stdout(io.StringIO()):
                s.main()
                self.assertFalse(home.exists())
                args.append('--install')
                s.main()
                self.assertTrue((home/'PAUSED').exists() and (old/'PAUSED').exists())
                with self.assertRaises(ValueError):
                    s.main()
                self.assertEqual(len(created),2)
