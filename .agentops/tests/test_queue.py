import importlib.util
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


def load(name):
    path = Path(__file__).resolve().parents[1] / 'scripts' / (name + '.py')
    spec = importlib.util.spec_from_file_location('tessora_' + name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


q, setup = load('queue'), load('setup')
A, B, C, BASE = q.C['baseline'], 'b'*40, 'c'*40, 'f'*40


def comment(i=3, text='implement', sha=A, user='julianshen', edited=False):
    return dict(id=i, user=dict(login=user), created_at='x', updated_at='y' if edited else 'x',
                body=f'/tessora {text} 19 {sha}')


class Queue(unittest.TestCase):
    def setUp(self):
        self.s = {}
        self.assertIsNone(q.plan(self.s, A, BASE, [comment(1)]))

    def claim(self, role, sha):
        return q.claim(self.s, role, sha, Path.cwd())['token']

    def test_empty_and_new_head(self):
        self.assertIsNone(q.plan(self.s, A, BASE, []))
        self.assertEqual(q.plan(self.s, B, BASE, []), 'review')

    def test_ignore_edited_foreign_and_malformed(self):
        commands = [comment(user='other'), comment(edited=True), comment(text='implement;pwd'),
                    comment(sha=B), comment(text='review'), comment(1)]
        self.assertIsNone(q.plan(self.s, A, BASE, commands))

    def test_two_agents(self):
        self.assertEqual(q.plan(self.s, B, BASE, []), 'review')
        t = self.claim('review', B)
        self.assertIsNone(q.plan(self.s, B, BASE, []))
        with self.assertRaises(ValueError):
            self.claim('review', B)
        q.finish(self.s, t, 'changes', B, 1)
        self.assertEqual(q.plan(self.s, B, BASE, []), 'implement')
        t = self.claim('implement', B)
        self.assertIsNone(q.plan(self.s, C, BASE, []))
        q.finish(self.s, t, 'ready', C, 2)
        self.assertEqual(q.plan(self.s, C, BASE, []), 'review')
        q.finish(self.s, self.claim('review', C), 'verified', C, 3)
        self.assertIsNone(q.plan(self.s, C, BASE, []))
        self.assertIsNone(q.plan(self.s, B, BASE, []))

    def test_pause_resume(self):
        self.assertIsNone(q.plan(self.s, B, BASE, [comment(text='pause')]))
        self.assertEqual(q.plan(self.s, B, BASE, [comment(4, 'resume', B)]), 'review')

    def test_stale_and_wrong_role(self):
        self.assertEqual(q.plan(self.s, B, BASE, []), 'review')
        t = self.claim('review', B)
        for token, result, head in [(t, 'ready', B), (t, 'verified', C), ('bad', 'changes', B)]:
            with self.assertRaises(ValueError):
                q.finish(self.s, token, result, head, 1)

    def test_blocked_and_limit(self):
        q.plan(self.s, A, BASE, [comment()])
        q.finish(self.s, self.claim('implement', A), 'blocked', A, 3)
        self.assertIsNone(q.plan(self.s, B, BASE, []))
        self.s.update(blocked=None, count=3, next='implement')
        self.assertIsNone(q.plan(self.s, B, BASE, []))
        self.assertIn('limit', self.s['blocked'])

    def test_wrong_workspace_and_base(self):
        q.plan(self.s, A, BASE, [comment()])
        with self.assertRaises(ValueError):
            q.claim(self.s, 'implement', A, Path('/nonexistent'))
        with self.assertRaises(ValueError):
            q.plan(self.s, A, C, [])

    def test_same_sha_cannot_request_review_after_fix(self):
        q.plan(self.s, A, BASE, [comment()])
        with self.assertRaises(ValueError):
            q.finish(self.s, self.claim('implement', A), 'ready', A, 3)

    def test_fork_denied(self):
        pr = dict(state='open', draft=True, merged=False, head=dict(repo=dict(full_name='fork/other')))
        with patch.object(q, 'api', return_value=pr), self.assertRaises(ValueError):
            q.snapshot()

    def test_schedules(self):
        names = dict(implement='one', review='two')
        commands = setup.schedules('/tmp/path with spaces/python', names, names)
        for k, c in commands.items():
            self.assertIn('--disabled', c)
            self.assertIn(' check ' + k, c[c.index('--precheck')+1])
            self.assertIn(' claim ' + k, c[c.index('--prompt')+1])
            self.assertNotIn('@QUEUE@', str(c))
            self.assertEqual(c[c.index('--workspace')+1], names[k])

class Cli(unittest.TestCase):
    def test_handoff_across_process_state(self):
        import contextlib
        import io
        import json
        import sys
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            state = home / 'state.json'
            (home / 'workspaces.json').write_text(json.dumps(dict(review=str(Path.cwd()),
                                                                  implement=str(Path.cwd()))))
            def call(*args):
                with patch.object(sys, 'argv', ['queue.py', *args]), contextlib.redirect_stdout(io.StringIO()):
                    return q.main()

            report = dict(status='ahead', user=dict(login='julianshen'),
                          issue_url='https://api.github.com/repos/tessora-dev/tessora/issues/19',
                          created_at='same', updated_at='same', body='AgentOps review changes ' + B)
            with patch.object(q, 'HOME', home), patch.object(q, 'STATE', state), \
                    patch.object(q, 'snapshot', return_value=(B, BASE, [])), \
                    patch.object(q, 'api', return_value=report):
                self.assertEqual(call('pause'), 0)
                self.assertEqual(call('claim', 'review'), 1)
                self.assertEqual(call('resume'), 0)
                self.assertEqual(call('check', 'review'), 0)
                self.assertEqual(call('claim', 'review'), 0)
                token = json.loads(state.read_text())['active']['token']
                self.assertEqual(call('claim', 'review'), 1)
                self.assertEqual(call('check', 'implement'), 1)
                with self.assertRaises(ValueError):
                    call('finish', token, 'verified', '25')
                self.assertEqual(call('finish', token, 'changes', '25'), 0)
                self.assertEqual(call('claim', 'implement'), 0)
                self.assertEqual(call('recover', B, '--confirm-idle'), 0)
                self.assertTrue(json.loads(state.read_text())['paused'])
                self.assertEqual(call('check', 'implement'), 1)

class Install(unittest.TestCase):
    def test_installer_mocked_macos(self):
        import contextlib
        import io
        import sys
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp) / 'Application Support'
            created = []
            args = ['setup.py', '--implement', 'id:one', tmp, '--review', 'id:two', str(Path(tmp).parent)]

            def run(cmd, cwd=None):
                if cmd[0] == 'gh':
                    return 'julianshen'
                if cmd[0] == 'git':
                    return q.C['head'] if cmd[1] == 'branch' else A
                if '--help' in cmd:
                    return '--provider --precheck --workspace --disabled --trigger --timezone'
                if cmd[-1] == 'inspect':
                    return '{"head":"' + A + '"}'
                if 'list' in cmd:
                    return '[]'
                if 'create' in cmd:
                    created.append(cmd)
                return '{}'

            with patch.object(setup, 'HOME', home), patch.object(setup, 'TARGET', home/'bundle'), \
                    patch.object(setup.platform, 'system', return_value='Darwin'), \
                    patch.object(setup, 'run', side_effect=run), \
                    patch.object(setup.shutil, 'which', return_value='/opt/homebrew/bin/gh'), \
                    patch.object(setup, 'validate_worktree'), patch.object(sys, 'argv', args), \
                    contextlib.redirect_stdout(io.StringIO()):
                setup.main()
                self.assertFalse(home.exists())
                args.append('--install')
                setup.main()
                self.assertEqual(len(created), 2)
                self.assertTrue((home / 'PAUSED').is_file())
                self.assertTrue((home / 'bundle/scripts/queue.py').is_file())
                with self.assertRaises(ValueError):
                    setup.main()
                self.assertEqual(len(created), 2)
