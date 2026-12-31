"""Exercise preflight without network or credentials."""
from importlib.util import module_from_spec, spec_from_file_location
from pathlib import Path
import unittest
from unittest.mock import patch

spec = spec_from_file_location('candidate', Path(__file__).with_name('update-candidate.py'))
c = module_from_spec(spec)
spec.loader.exec_module(c)


class Preflight(unittest.TestCase):
    def test_tags(self):
        for tag in ('v2.10.0', '2.10.0'):
            self.assertEqual(c.version(tag), '2.10.0')
        for tag in ('v2.10', 'branch/release', '65536.0.0', 'v2.10.0-rc', 'v01.2.3'):
            self.assertIsNone(c.version(tag))

    def test_evidence(self):
        names = c.files('2.9.0')
        self.assertEqual(len(names), 12)
        data = ''.join('a' * 64 + '  ' + name + '\n' for name in names).encode()
        self.assertEqual(set(c.digest_table(data, '2.9.0')), names)
        for altered in (data+data, data.replace(b'2.9.0', b'2.9.1'), data[:-80], b''):
            with self.assertRaises(ValueError):
                c.digest_table(altered, '2.9.0')

    def test_event(self):
        repo = {'full_name': c.REPO}
        run = dict(path=c.SOURCE, repository=repo, head_repository=repo, event='push',
                   status='completed', conclusion='success', head_branch='main')
        with patch.object(c, 'get', return_value=run) as api:
            self.assertIsNone(c.inspect('100'))
            for key, value in [('conclusion','failure'), ('event','pull_request'),
                               ('event','workflow_dispatch'), ('head_repository',{'full_name':'a/fork'})]:
                api.return_value = {**run, key: value}
                with self.assertRaises(ValueError):
                    c.inspect('100')
            self.assertEqual(api.call_count, 5)


if __name__ == '__main__':
    unittest.main()
