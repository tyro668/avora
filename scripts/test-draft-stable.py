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
        for name in ['Avora-2.10.0-macos-universal.zip', 'Avora-2.10.0-windows-x64-setup.exe',
                     'Avora-2.10.0-windows-x64.zip', 'avora-cli-2.10.0-linux-amd64.tar.gz']:
            self.info['assets'][name] = dict(length=123, sha256=hashlib.sha256(name.encode()).hexdigest())
        common = dict(minFrom='2.9.0', notes={'en':'Test', 'zh':'测试'})
        win = dict(**common, platform='windows-x64', manifestSHA256='c'*64, fromManifests={'2.9.0':'d'*64})
        self.policy = dict(tag=self.info['tag'], commit=self.info['commit'], routes=[
            dict(**common, distribution='user-cli', platform='linux-amd64'),
            dict(**common, distribution='sparkle', platform='macos-universal',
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
        mac = rules[1]['target']
        feed = files['sparkle/'+targets[mac]['hashes']['sha256']+'/appcast.unsigned.xml']
        self.assertIn(mac.encode(), feed)
        self.assertIn(b'dev.avora.desktop', feed)
        self.assertNotIn(b'.dmg', feed)
        with self.assertRaises(ValueError):
            render(self.info, self.policy, json.loads(files['ledger.proposed.json']))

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
