"""Offline smoke checks. Requires PyYAML; never loads credentials or signs."""
import os
import re
from pathlib import Path
import subprocess
import tempfile
import yaml

text = Path('.github/workflows/desktop-release.yml').read_text()
workflow = yaml.safe_load(text)
jobs = workflow['jobs']
push = workflow[True]['push']  # PyYAML loads the YAML 1.1 key 'on' as True
assert push['tags'] == ['**']
assert '!github.event.deleted' in jobs['version']['if']
assert workflow['permissions'] == {'contents': 'read'}
assert 'secrets.' not in text and 'desktop-signing' not in text
assert set(jobs['checksums']['needs']) == {'version', 'checks', 'macos', 'windows', 'cli'}
for target in ('windows', 'macos', 'cli'):
    assert jobs[target]['needs'] == 'version'
    assert 'environment' not in jobs[target]
for name, job in jobs.items():
    if name != 'release':
        assert 'permissions' not in job
    for step in job['steps']:
        assert '${{' not in step.get('run', ''), (name, step.get('name'))
        if 'uses' in step:
            assert re.fullmatch(r'[A-Za-z0-9._/-]+@[0-9a-f]{40}', step['uses']), step['uses']
            if step['uses'].startswith('actions/checkout@'):
                assert step['with']['persist-credentials'] is False
release = jobs['release']
assert release['if'] == "github.event_name == 'push' && github.ref_type == 'tag' && !github.event.deleted"
assert set(release['needs']) == {'version', 'checksums'}
assert release['permissions'] == {'contents': 'write'}
assert all('checkout@' not in step.get('uses', '') for step in release['steps'])
options = release['steps'][-1]['with']
assert options['tag_name'] == '${{ github.ref_name }}' and options['draft'] is False
assert options['fail_on_unmatched_files'] is True
assert 'scripts/verify-all.sh' in str(jobs['checks'])

fallback = next(line.split()[1].split('+')[0] for line in
                Path('desktop/pubspec.yaml').read_text().splitlines() if line.startswith('version:'))
assert f"defaultValue: '{fallback}'" in Path('desktop/lib/app_version.dart').read_text()
version = next(step['run'] for step in jobs['version']['steps'] if step.get('id') == 'v')


def check(event, ref_type, ref, manual, expected, tests='true'):
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp, 'output')
        env = dict(PATH=os.defpath, GITHUB_OUTPUT=str(path), INPUT_VERSION=manual,
                   GITHUB_REF_NAME=ref, GITHUB_RUN_NUMBER='1', INPUT_TESTS='false',
                   GITHUB_EVENT_NAME=event, GITHUB_REF_TYPE=ref_type)
        result = subprocess.run(['bash', '-eu', '-c', version], env=env, capture_output=True)
        assert (result.returncode == 0) == (expected is not None), (ref, manual, result.stderr)
        if expected is None:
            assert not path.exists()
        else:
            assert path.read_text() == f'name={expected}\nnumber=1\nrun_tests={tests}\n'


for valid, names in [(True, ['1.0.0', '0.8.9-test.2', '2.1.21', '2.0.1-rc1', '65535.0.0']),
                     (False, ['01.0.0', '1.1.1-', '1.2.3\n', '1.2.3\r', '1.2.3 test',
                              '1.2.3-..x', '1.2.3-05', '1.2.3+local', "1.2.3'", '2.x.3',
                              '65536.1.2', '9' * 80 + '.0.0', 'nightly', 'build/测试'])]:
    for name in names:
        check('push', 'tag', 'v' + name, '', name if valid else fallback)
        check('push', 'tag', name, '', name if valid else fallback)
        check('workflow_dispatch', 'branch', 'main', name, name if valid else None, 'false')
check('push', 'branch', 'main', '', fallback)
check('workflow_dispatch', 'tag', 'v1.2.3', 'v2.0.0', '2.0.0', 'false')
print('Build policy OK: tag version or fallback, strict manual input, tag-only publish after checksums')

preflight = yaml.safe_load(Path('.github/workflows/promote-update.yml').read_text())
assert preflight['permissions'] == {'contents': 'read', 'actions': 'read'}
assert preflight[True]['workflow_run']['workflows'] == ['desktop-release']
assert 'secrets.' not in str(preflight) and 'AVORA_UPDATE_SEED' not in text
assert 'verify-cli-packages.py' in str(jobs['cli'])
assert 'avora-updater' in str(jobs['macos'])
for stage in preflight['jobs'].values():
    assert 'permissions' not in stage and 'environment' not in stage
    for step in stage['steps']:
        if 'uses' in step:
            assert re.fullmatch(r'[A-Za-z0-9._/-]+@[0-9a-f]{40}', step['uses'])
            if step['uses'].startswith('actions/checkout@'):
                assert step['with']['ref'] == '${{ github.sha }}'
                assert not step['with']['persist-credentials']
print('Updates: isolated read-only preflight, no tag checkout or signing permission')
