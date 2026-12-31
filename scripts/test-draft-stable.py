"""Synthetic release data only. No signing or network."""
from pathlib import Path
import base64
import hashlib
import json
import runpy
import unittest

render = runpy.run_path(str(Path(__file__).with_name('draft-stable.py')))['render']


class Draft(unittest.TestCase):
    def setUp(self):
        self.previous = dict(version='2.9.0', macBuild=4)
        self.info = dict(version='2.10.0', stage='unsigned', tag='v2.10.0', build='5', commit='b'*40, assets={})
        for name in ['Avora-2.10.0-macos-arm64.zip', 'Avora-2.10.0-macos-x64.zip',
                     'Avora-2.10.0-windows-x64-setup.exe',
                     'Avora-2.10.0-windows-x64.zip', 'avora-cli-2.10.0-linux-amd64.tar.gz']:
            self.info['assets'][name] = dict(length=123, sha256=hashlib.sha256(name.encode()).hexdigest())
        common = dict(minFrom='2.9.0', notes={'en':'Test', 'zh':'测试'})
        win = dict(**common, platform='windows-x64', manifestSHA256='c'*64, fromManifests={'2.9.0':'d'*64})
        self.policy = dict(tag=self.info['tag'], commit=self.info['commit'], routes=[
            dict(**common, distribution='user-cli', platform='linux-amd64'),
            dict(**common, distribution='sparkle', platform='macos-arm64',
                 edSignature=base64.b64encode(bytes(range(64))).decode()),
            dict(**win, distribution='inno-user', publisherSHA256='f'*64),
            dict(**win, distribution='inno-machine', publisherSHA256='f'*64),
            dict(**win, distribution='portable')])

    def test_routes(self):
        files = render(self.info, self.policy, self.previous)
        stable = files['channels/stable.json']
        targets = json.loads(files['targets.unsigned.json'])
        self.assertEqual(targets['channels/stable.json']['hashes']['sha256'], hashlib.sha256(stable).hexdigest())
        rules = json.loads(stable)
        self.assertEqual(len(rules), 5)
        self.assertEqual(len(targets), 5)
        self.assertEqual(json.loads(files['ledger.proposed.json'])['macBuild'], 5)
        mac = rules[1]['target']
        feed = files['sparkle/'+targets[mac]['hashes']['sha256']+'/appcast.unsigned.xml']
        self.assertIn(mac.encode(), feed)
        self.assertIn(b'dev.avora.desktop', feed)
        self.assertNotIn(b'.dmg', feed)
        with self.assertRaises(ValueError):
            render(self.info, self.policy, json.loads(files['ledger.proposed.json']))

    def test_adhoc_zip_without_appcast(self):
        mac = self.policy['routes'][1]
        mac['distribution'] = 'adhoc'
        x64 = dict(mac, platform='macos-x64', edSignature=base64.b64encode(b'x'*64).decode())
        policy = dict(self.policy, routes=self.policy['routes'] + [x64])
        files = render(self.info, policy, self.previous)
        self.assertEqual(set(files), {'channels/stable.json', 'targets.unsigned.json', 'ledger.proposed.json'})
        for idx, plat, spec in [(1, 'macos-arm64', mac), (5, 'macos-x64', x64)]:
            name = f'Avora-2.10.0-{plat}.zip'
            target = 'v2.10.0/' + name
            rule = json.loads(files['channels/stable.json'])[idx]
            self.assertEqual(rule, dict(**spec, schema=2, channel='stable', product='desktop', version='2.10.0',
                                        tag='v2.10.0', minUpdater=1, migration='compatible', installMode='adhoc',
                                        build='5', target=target))
            asset = self.info['assets'][name]
            self.assertEqual(json.loads(files['targets.unsigned.json'])[target],
                             {'length': asset['length'], 'hashes': {'sha256': asset['sha256']}})
        self.assertEqual(json.loads(files['ledger.proposed.json']), {'version': '2.10.0', 'macBuild': 5})

    def test_mac_zip_exclusive(self):
        sparkle = self.policy['routes'][1]
        adhoc = dict(sparkle, distribution='adhoc', edSignature=base64.b64encode(b'a'*64).decode())
        for routes in ([sparkle, adhoc], [adhoc, sparkle], [adhoc, adhoc]):
            order = [r['distribution'] for r in routes]
            with self.subTest(order=order), self.assertRaisesRegex(ValueError, 'ambiguous route'):
                render(self.info, dict(self.policy, routes=routes), self.previous)

    def test_mac_policy_validation(self):
        for scope in ('adhoc', 'sparkle'):
            mac = dict(self.policy['routes'][1], distribution=scope)
            policy = dict(self.policy, routes=[mac])
            for build in ('4', '3', '05', str(2**32)):
                with self.subTest(scope=scope, build=build), self.assertRaises(ValueError):
                    render(dict(self.info, build=build), policy, self.previous)
            for change in [dict(platform='darwin-arm64'), dict(platform='macos-universal'), dict(minFrom='2.10.0'), dict(feedURL='extra')]:
                with self.subTest(scope=scope, change=change), self.assertRaises(ValueError):
                    render(self.info, dict(self.policy, routes=[mac | change]), self.previous)

    def test_mac_signature_validation(self):
        # Nonzero padding bits can decode to the same bytes but are not canonical Base64.
        canonical = base64.b64encode(b'\xff'*64).decode()
        invalid = [None, '', canonical[:-2], canonical + '\n', canonical[:-3] + 'x==',
                   canonical.replace('/', '_'), base64.b64encode(bytes(64)).decode(),
                   base64.b64encode(b'a'*63).decode(), base64.b64encode(b'a'*65).decode()]
        for scope in ('adhoc', 'sparkle'):
            mac = dict(self.policy['routes'][1], distribution=scope)
            for signature in invalid:
                with self.subTest(scope=scope, signature=signature), self.assertRaises(ValueError):
                    route = dict(mac, edSignature=signature)
                    render(self.info, dict(self.policy, routes=[route]), self.previous)
            del mac['edSignature']
            with self.subTest(scope=scope, missing=True), self.assertRaises(ValueError):
                render(self.info, dict(self.policy, routes=[mac]), self.previous)

    def test_refuse(self):
        for wrong in [dict(commit='c'*40), dict(tag='2.10.0'), dict(routes=[]),
                      dict(routes=self.policy['routes']*2)]:
            with self.assertRaises(ValueError):
                render(self.info, self.policy | wrong, self.previous)
        for wrong in [dict(version='2.11.1'), dict(macBuild=5)]:
            with self.assertRaises(ValueError):
                render(self.info, self.policy, self.previous | wrong)
        self.policy['routes'][2].pop('publisherSHA256')
        with self.assertRaises(KeyError):
            render(self.info, self.policy, self.previous)


if __name__ == '__main__':
    unittest.main()
