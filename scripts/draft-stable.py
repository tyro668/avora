"""Prepare an unsigned, offline stable-channel change for review, never publish.

Inputs: fresh preflight evidence, reviewed release policy, last verified ledger.
The ledger is a permanent high-water mark, including withdrawn versions. This
preparer cannot replace the protected signer's lock, recheck or trust policy.
"""
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import sys
from xml.etree import ElementTree as ET


MAC_DISTRIBUTIONS = ('sparkle', 'adhoc')
MAC_PLATFORMS = ('macos-arm64', 'macos-x64')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def version(text):
    require(re.fullmatch(r'(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4})){2}', text), 'invalid version')
    parts = tuple(map(int, text.split('.')))
    require(max(parts) < 65536, 'version out of range')
    return parts


def digest(text):
    require(re.fullmatch('[a-f0-9]{64}', text), 'invalid digest')
    return text


def zip_signature(spec):
    # The protected signer verifies this detached Ed25519 signature over the raw ZIP
    # bytes. Preflight evidence contains only the asset length and digest.
    text = spec.get('edSignature')
    language = os.getenv('AVORA_LANG', 'zh').strip().lower().replace('_', '-').split('-', 1)[0]
    error = {'zh': 'macOS ZIP 的 edSignature 无效', 'en': 'Invalid macOS ZIP edSignature'}
    message = error['zh' if language in ('zh', '') else 'en']
    require(isinstance(text, str) and len(text) == 88, message)
    try:
        signature = base64.b64decode(text, validate=True)
    except ValueError:
        raise ValueError(message) from None
    require(len(signature) == 64 and any(signature) and base64.b64encode(signature).decode() == text, message)
    return text


def appcast(rule, size):
    rss = ET.Element('rss', version='2.0', **{'xmlns:sparkle': 'http://www.andymatuschak.org/xml-namespaces/sparkle'})
    channel = ET.SubElement(rss, 'channel')
    ET.SubElement(channel, 'title').text = 'Avora'
    ET.SubElement(channel, 'sparkle:bundleIdentifier').text = 'dev.avora.desktop'
    item = ET.SubElement(channel, 'item')
    ET.SubElement(item, 'title').text = 'Avora ' + rule['version']
    ET.SubElement(item, 'sparkle:version').text = rule['build']
    ET.SubElement(item, 'sparkle:shortVersionString').text = rule['version']
    ET.SubElement(item, 'sparkle:minimumSystemVersion').text = '12.0'
    ET.SubElement(item, 'enclosure', url='https://github.com/tyro668/avora/releases/download/' + rule['target'],
                  length=str(size), type='application/zip', **{'sparkle:edSignature': rule['edSignature']})
    return ET.tostring(rss, encoding='utf-8', xml_declaration=True)


def route(info, spec, previous):
    v = info['version']
    scope, platform = spec['distribution'], spec['platform']
    rule = dict(schema=2, channel='stable', product='desktop', version=v, tag=info['tag'], platform=platform,
                distribution=scope, minFrom=spec['minFrom'], minUpdater=1, migration='compatible',
                notes=spec['notes'], installMode=scope)
    keys = {'platform', 'distribution', 'minFrom', 'notes'}
    require(version(spec['minFrom']) < version(v), 'empty upgrade interval')
    require(set(rule['notes']) == {'zh', 'en'}, 'bilingual notes required')
    for note in rule['notes'].values():
        require(0 < len(note.encode()) <= 2048 and all(c.isprintable() or c == '\n' for c in note), 'invalid note')
    if scope == 'user-cli':
        require(re.fullmatch('(linux|windows|darwin)-(amd64|arm64)', platform), 'unknown CLI')
        name = f'avora-cli-{v}-{platform}.' + ('zip' if platform.startswith('windows-') else 'tar.gz')
        rule['product'] = 'cli'
    elif scope in MAC_DISTRIBUTIONS:
        keys.add('edSignature')
        require(platform in MAC_PLATFORMS, 'unknown install')
        require(str(int(info['build'])) == info['build'] and previous['macBuild'] < int(info['build']) < 2**32,
                'non-increasing macOS build')
        name = f'Avora-{v}-{platform}.zip'
        rule.update(build=info['build'], edSignature=zip_signature(spec))
    else:
        require(scope in ('inno-user', 'inno-machine', 'portable') and platform == 'windows-x64', 'unknown install')
        keys.update({'manifestSHA256', 'fromManifests'})
        old = spec['fromManifests']
        require(spec['minFrom'] in old and all(version(spec['minFrom']) <= version(k) < version(v) and digest(h)
                                              for k, h in old.items()), 'missing or invalid source manifest')
        rule.update(manifestSHA256=digest(spec['manifestSHA256']), fromManifests=old)
        name = f'Avora-{v}-windows-x64.zip'
        if scope != 'portable':
            keys.add('publisherSHA256')
            name = f'Avora-{v}-windows-x64-setup.exe'
            rule.update(installMode='inno-managed', publisherSHA256=digest(spec['publisherSHA256']))
    require(set(spec) == keys, 'unknown policy fields')
    rule['target'] = info['tag'] + '/' + name
    return rule, info['assets'][name]


def render(info, policy, previous):
    v = info['version']
    require(info['stage'] == 'unsigned' and info['tag'] in (v, 'v'+v) and
            re.fullmatch('[a-f0-9]{40}', info['commit']), 'invalid evidence')
    require(version(v) > version(previous['version']), 'version already used or superseded')
    require(set(policy) == {'commit', 'tag', 'routes'} and policy['commit'] == info['commit'] and
            policy['tag'] == info['tag'] and policy['routes'], 'review does not match source')
    rules, targets, outputs, seen = [], {}, {}, set()
    ledger = dict(version=v, macBuild=previous['macBuild'])
    for spec in policy['routes']:
        rule, asset = route(info, spec, previous)
        key = (rule['platform'], rule['distribution'])
        require(key not in seen, 'ambiguous route')
        seen.add(key)
        if rule['distribution'] in MAC_DISTRIBUTIONS:
            # Unlike the shared Inno installer, a ZIP belongs to one trust path only.
            require(rule['target'] not in targets, 'ambiguous route')
            ledger['macBuild'] = int(rule['build'])
        length, sha = asset['length'], digest(asset['sha256'])
        require(type(length) is int and 0 < length <= 512 << 20, 'invalid size')
        targets[rule['target']] = {'length': length, 'hashes': {'sha256': sha}}
        rules.append(rule)
        if rule['distribution'] == 'sparkle':
            outputs[f'sparkle/{sha}/appcast.unsigned.xml'] = appcast(rule, length)
    stable = (json.dumps(rules, ensure_ascii=False, sort_keys=True, separators=(',', ':'))+'\n').encode()
    require(len(stable) <= 96 << 10, 'channel too large')
    targets['channels/stable.json'] = {'length': len(stable), 'hashes': {'sha256': hashlib.sha256(stable).hexdigest()}}
    outputs['channels/stable.json'] = stable
    outputs['targets.unsigned.json'] = json.dumps(targets, sort_keys=True, indent=2).encode()
    outputs['ledger.proposed.json'] = json.dumps(ledger, sort_keys=True).encode()
    return outputs


if __name__ == '__main__':
    _, evidence, policy, ledger, output = sys.argv
    files = render(*(json.loads(Path(p).read_bytes()) for p in (evidence, policy, ledger)))
    Path(output).mkdir(exist_ok=False)
    for name, data in files.items():
        path = Path(output, name)
        path.parent.mkdir(exist_ok=True, parents=True)
        path.write_bytes(data)
