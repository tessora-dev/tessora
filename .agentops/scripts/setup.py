"""Install a private copy and register two disabled Orca schedules."""
import argparse
import json
from pathlib import Path
import os
import platform
import shlex
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
HOME = Path.home() / 'Library/Application Support/TessoraAgentOpsV2'
TARGET = HOME / 'bundle'
REPO = 'tessora-dev/tessora'
NAMES = {'implement': 'Tessora v2 Implement', 'review': 'Tessora v2 Review'}


def run(args, cwd=None):
    return subprocess.run(args, cwd=cwd, text=True, stdout=subprocess.PIPE,
                          check=True, timeout=60).stdout.strip()


def schedules(python, selectors, paths):
    out = {}
    for role, provider, cron in [('implement', 'codex', '*/5 * * * *'),
                                 ('review', 'claude', '2-59/5 * * * *')]:
        command = shlex.join([python, str(TARGET / 'scripts/queue.py')])
        prompt = (ROOT / 'agents' / (role + '.md')).read_text().replace('@QUEUE@', command)
        check = 'export PATH=' + shlex.quote(str(Path(shutil.which('gh') or '/usr/bin/gh').parent)) + ':$PATH && '
        check += command + ' check ' + role
        out[role] = ['orca', 'automations', 'create', '--name', NAMES[role],
                     '--provider', provider, '--workspace', selectors[role],
                     '--trigger', cron, '--timezone', 'Asia/Taipei',
                     '--precheck', check, '--precheck-timeout', '55',
                     '--prompt', 'Work only in ' + str(paths[role]) + '.\n' + prompt,
                     '--disabled', '--json']
    return out


def validate_worktree(path):
    if Path(run(['git', 'rev-parse', '--show-toplevel'], path)).resolve() != path:
        raise ValueError('Use the worktree root')
    url = run(['git', 'remote', 'get-url', 'origin'], path)
    if url.removesuffix('.git') not in ('https://github.com/' + REPO, 'git@github.com:' + REPO,
                                         'ssh://git@github.com/' + REPO):
        raise ValueError('Unexpected origin for ' + str(path))
    if run(['git', 'status', '--porcelain'], path):
        raise ValueError('Worktree has local changes. Preserve them and retry when idle.')


def main():
    if platform.system() != 'Darwin' or sys.version_info < (3, 9):
        raise ValueError('Use macOS with Python 3.9+')
    parser = argparse.ArgumentParser()
    for name in NAMES:
        parser.add_argument('--' + name, required=True, nargs=2, metavar=('ORCA_SELECTOR', 'PATH'))
    parser.add_argument('--install', action='store_true')
    args = parser.parse_args()
    selectors = {k: getattr(args, k)[0] for k in NAMES}
    paths = {k: Path(getattr(args, k)[1]).expanduser().resolve(strict=True) for k in NAMES}
    if len(set(paths.values())) != 2 or len(set(selectors.values())) != 2:
        raise ValueError('Use distinct Orca workspaces and worktrees')
    for key, path in paths.items():
        if not selectors[key].startswith('id:') or len(selectors[key]) <= 3:
            raise ValueError('Use stable, explicit selectors')
        validate_worktree(path)
    config = json.loads((ROOT / 'policies/queue.json').read_text())
    if run(['git', 'branch', '--show-current'], paths['implement']) != config['head']:
        raise ValueError('Implementation workspace must be on ' + config['head'])
    for tool in ('git', 'gh', 'orca', 'codex', 'claude'):
        if not shutil.which(tool):
            raise ValueError('Missing ' + tool)
    if run(['gh', 'api', '--hostname', 'github.com', 'user', '--jq', '.login']) != 'julianshen':
        raise ValueError('Check GitHub identity')
    help_text = run(['orca', 'automations', 'create', '--help'])
    for flag in ['--workspace', '--precheck', '--disabled', '--timezone', '--trigger', '--provider']:
        if flag not in help_text:
            raise ValueError('Verify installed Orca support for ' + flag)
    existing = run(['orca', 'automations', 'list', '--json'])
    json.loads(existing)
    if any(name in existing for name in NAMES.values()):
        raise ValueError('Existing schedule detected. Inspect it before changing anything.')
    python = sys.executable
    run([python, '-B', '-m', 'unittest', 'discover', '-s', 'tests'], ROOT)
    snapshot = json.loads(run([python, str(ROOT / 'scripts/queue.py'), 'inspect']))
    print(json.dumps(snapshot))
    head = run(['gh','api','--hostname','github.com','repos/'+REPO+'/pulls/19','--jq','.head.sha'])
    if run(['git', 'rev-parse', 'HEAD'], paths['implement']) != head:
        raise ValueError('Reconcile the local #19 head first')
    old = HOME.parent / 'TessoraAgentOps'
    if not (old / 'PAUSED').is_file():
        raise ValueError('Original local pause must be preserved')
    commands = schedules(python, selectors, paths)
    for role, cmd in commands.items():
        print(role, selectors[role], paths[role], cmd[cmd.index('--trigger')+1], 'disabled')
    if not args.install:
        print('Dry run complete. Confirm selectors against Orca before --install.')
        return
    os.umask(0o077)
    HOME.mkdir(parents=True, exist_ok=True)
    if TARGET.exists() or (HOME / 'workspaces.json').exists():
        raise ValueError('Existing setup detected. Inspect it first.')
    (HOME / 'PAUSED').touch()
    with tempfile.TemporaryDirectory(dir=HOME) as tmp:
        stage = Path(tmp) / 'bundle'
        for folder in ['agents', 'scripts', 'policies', 'orca', 'tests']:
            shutil.copytree(ROOT / folder, stage / folder, ignore=shutil.ignore_patterns('__pycache__'))
        shutil.copyfile(ROOT / 'README.md', stage / 'README.md')
        stage.rename(TARGET)
    (HOME / 'workspaces.json').write_text(json.dumps({k: str(v) for k, v in paths.items()}))
    for role, cmd in commands.items():
        result = run(cmd)
        (HOME / (role + '.json')).write_text(result)
        print('Created disabled', NAMES[role])
    print('Local pause is on. Verify both entries and follow orca/setup.md.')


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError) as err:
        sys.exit(str(err))
