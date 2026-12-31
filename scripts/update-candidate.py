"""Read-only preflight. A candidate is NOT a signed recommendation.

Run only on the protected default branch. Never execute tag code, archives,
release assets, or user-supplied URLs. No channel write or signing access.
"""
import base64
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import zipfile

REPO = 'tyro668/avora'
SOURCE = '.github/workflows/desktop-release.yml'


def require(condition, message):
    if not condition:
        raise ValueError(message)


def get(path, *, binary=False):
    raw = subprocess.check_output(['gh', 'api', 'repos/' + REPO + '/' + path], timeout=60)
    return raw if binary else json.loads(raw)


def version(tag):
    if not re.fullmatch(r'v?(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4})){2}', tag):
        return None
    value = tag.removeprefix('v')
    return value if all(int(n) <= 65535 for n in value.split('.')) else None


def files(v):
    return {f'Avora-{v}-macos-{arch}.{ext}' for arch in ('arm64', 'x64') for ext in ('dmg', 'zip')} | {
        f'Avora-{v}-windows-x64{ext}' for ext in ('-setup.exe', '.zip')} | {
        f'avora-cli-{v}-{system}-{cpu}.' + ('zip' if system == 'windows' else 'tar.gz')
        for cpu in ('amd64', 'arm64') for system in ('linux', 'darwin', 'windows')}


def digest_table(data, v):
    table = {}
    for line in data.decode('ascii').splitlines():
        digest, name = line.split('  ')
        require(re.fullmatch('[0-9a-f]{64}', digest) and name not in table, 'bad checksums')
        table[name] = digest
    require(set(table) == files(v), 'incomplete or mixed package set')
    return table


def tag_commit(tag):
    obj = get('git/ref/tags/' + tag)['object']
    if obj['type'] == 'tag':
        obj = get('git/tags/' + obj['sha'])['object']
    require(obj['type'] == 'commit', 'unexpected tag type')
    return obj['sha']


def evidence(run, v):
    listing = get(f'actions/runs/{run}/artifacts?per_page=100')
    require(listing['total_count'] == len(listing['artifacts']), 'artifact list truncated')
    item, = [a for a in listing['artifacts'] if a['name'] == f'Avora-{v}-checksums']
    require(not item['expired'] and item['size_in_bytes'] < 32768, 'bad evidence')
    data = get(f"actions/artifacts/{int(item['id'])}/zip", binary=True)
    require(item['digest'] == 'sha256:' + hashlib.sha256(data).hexdigest(), 'artifact identity changed')
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        info, = archive.infolist()
        require(info.filename == 'SHA256SUMS.txt' and info.file_size < 8192, 'bad archive')
        return archive.read(info)


def inspect(run_id):
    run = get('actions/runs/' + run_id)
    require(run['path'] == SOURCE and run['repository']['full_name'] == REPO and
            run['head_repository']['full_name'] == REPO and run['event'] == 'push' and
            run['conclusion'] == 'success' and run['status'] == 'completed', 'untrusted run')
    tag = run['head_branch'] or ''
    v = version(tag)
    if v is None:
        return None
    sha = run['head_sha']
    require(re.fullmatch('[0-9a-f]{40}', sha) and tag_commit(tag) == sha, 'tag moved')
    require(get('branches/main')['protected'], 'main is not protected')
    require(get('compare/' + sha + '...main')['status'] in ('identical', 'ahead'), 'not on main')
    expected = Path(SOURCE).read_bytes()
    require(base64.b64decode(get('contents/' + SOURCE + '?ref=' + sha)['content']) == expected,
            'unapproved upstream workflow')
    # Only a tag push can run release; a same-named branch is insufficient.
    jobs = get(f'actions/runs/{run_id}/attempts/{int(run["run_attempt"])}/jobs?per_page=100')
    required = {'version', 'checks', 'macos', 'windows', 'cli', 'checksums', 'release'}
    require(required <= {j['name'] for j in jobs['jobs'] if j['conclusion'] == 'success'}, 'jobs missing')
    release = get('releases/tags/' + tag)
    require(not release['draft'] and not release['prerelease'] and release['tag_name'] == tag,
            'not a public stable release')
    verified = evidence(run_id, v)
    table = digest_table(verified, v)
    table['SHA256SUMS.txt'] = hashlib.sha256(verified).hexdigest()
    assets = {}
    for a in release['assets']:
        name = a['name']
        require(a['state'] == 'uploaded' and name not in assets and 0 < a['size'] <= 512 << 20,
                'asset not ready')
        require(name in table and a['digest'] == 'sha256:' + table[name], 'asset digest mismatch')
        # Stream the actual public bytes. No credential in the subprocess environment.
        url = 'https://github.com/' + REPO + '/releases/download/' + tag + '/' + name
        with subprocess.Popen(['curl', '--proto', '=https', '--proto-redir', '=https', '-fsSL',
                               '--max-redirs', '4', '--max-time', '180', '--max-filesize',
                               str(a['size']), url], stdout=subprocess.PIPE, env={'PATH':os.defpath}) as p:
            h = hashlib.sha256()
            length = 0
            while chunk := p.stdout.read(1024 * 1024):
                h.update(chunk)
                length += len(chunk)
            require(p.wait() == 0 and length == a['size'] and h.hexdigest() == table[name],
                    'asset changed during preflight')
        assets[name] = {'sha256': table[name], 'length': length}
    require(set(assets) == set(table) and tag_commit(tag) == sha, 'incomplete or moved release')
    return {'stage': 'unsigned', 'run': run_id, 'tag': tag, 'version': v, 'commit': sha,
            'build': str(run['run_number']), 'assets': assets}


if __name__ == '__main__':
    require(re.fullmatch('[1-9][0-9]{0,19}', sys.argv[1]), 'invalid run id')
    candidate = inspect(sys.argv[1])
    if candidate:
        Path('candidate.json').write_text(json.dumps(candidate, sort_keys=True, indent=2) + '\n')
        with open(os.environ['GITHUB_OUTPUT'], 'a') as output:
            print('ready=true', file=output)
