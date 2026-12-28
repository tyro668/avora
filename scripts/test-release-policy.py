"""Offline smoke checks. Requires PyYAML; never loads credentials or signs."""
import os
import re
from pathlib import Path
import subprocess
import tempfile
import yaml

TAG_GATE = "github.event_name == 'push' && github.ref_type == 'tag' && startsWith(github.ref, 'refs/tags/v')"

jobs = yaml.safe_load(Path('.github/workflows/desktop-release.yml').read_text())['jobs']
for job in jobs.values():
    for step in job['steps']:
        if 'uses' in step:
            assert re.fullmatch(r'[A-Za-z0-9._/-]+@[0-9a-f]{40}', step['uses'])
        assert '${{' not in step.get('run', ''), step.get('name')
        for key, value in step.get('with', {}).items():
            assert 'secrets.' not in str(value), f'secret in with.{key}'
for target in ['macos', 'windows']:
    assert 'checks' in jobs[target]['needs']
    env_expr = str(jobs[target]['environment'])
    assert TAG_GATE in env_expr and 'desktop-signing' in env_expr and 'desktop-unsigned' in env_expr
    assert 'github.ref_protected' not in env_expr
    for step in jobs[target]['steps']:
        for key, value in step.get('env', {}).items():
            if 'secrets.' in str(value):
                assert (TAG_GATE in str(step.get('if', '')) or
                        TAG_GATE in str(value) or 'steps.cert.outputs.keychain' in str(value)), key
assert 'environment' not in jobs['checks'] and 'secrets.' not in str(jobs['checks'])
assert TAG_GATE in str(jobs['release']['if']) and 'github.ref_protected' not in str(jobs['release']['if'])
assert jobs['release'].get('environment') == 'desktop-signing'
version = next(step['run'] for step in jobs['version']['steps'] if step.get('id') == 'v')
for valid, names in [(True, ['1.0.0', '0.8.9-test.2', '2.1.21', '2.0.1-rc1']),
                     (False, ['01.0.0', '1.1.1-', '1.2.3\n', '1.2.3\r', '1.2.3 test',
                              '1.2.3-..x', '1.2.3-05', '1.2.3+local', "1.2.3'", '2.x.3'])]:
    for name in names:
        for tag in (True, False):
            with tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp, 'output')
                env = dict(PATH=os.defpath, GITHUB_OUTPUT=str(path), INPUT_VERSION=name,
                           GITHUB_REF_NAME='v' + name, GITHUB_RUN_NUMBER='1', INPUT_TESTS='true',
                           GITHUB_EVENT_NAME='push' if tag else 'workflow_dispatch',
                           GITHUB_REF_TYPE='tag' if tag else 'branch')
                result = subprocess.run(['bash', '-eu', '-c', version], env=env, capture_output=True)
                assert (result.returncode == 0) == valid, repr(name)
                if valid:
                    assert path.read_text() == f'name={name}\nnumber=1\nrun_tests=true\n'
                else:
                    assert not path.exists()
print('release version: 28/28; no inline template in run; signing only on protected tag pushes')
