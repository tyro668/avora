"""Check both executables and the extraction allowlist without running artifacts."""
import re
import struct
import sys
import tarfile
import zipfile
from pathlib import Path


def check_header(header, os_name, arch):
    arm = arch == 'arm64'
    if os_name == 'windows':
        offset, = struct.unpack_from('<I', header, 60)
        signature, machine = struct.unpack_from('<4sH', header, offset)
        return signature == b'PE\0\0' and machine == (0xaa64 if arm else 0x8664)
    if os_name == 'linux':
        return header[:6] == b'\x7fELF\x02\x01' and struct.unpack_from('<H', header, 18)[0] == (183 if arm else 62)
    return struct.unpack_from('<II', header) == (0xfeedfacf, 0x100000c if arm else 0x1000007)


def verify(version, os_name, arch):
    prefix = f'avora-cli-{version}-{os_name}-{arch}'
    win = os_name == 'windows'
    suffix = '.exe' if win else ''
    expected = {'avora'+suffix, 'avora-updater'+suffix, 'headless.md'}
    path = Path('dist', prefix + ('.zip' if win else '.tar.gz'))
    with zipfile.ZipFile(path) if win else tarfile.open(path) as archive:
        names = archive.namelist() if win else archive.getnames()
        for name in names:
            if name in (prefix, prefix+'/'):
                continue
            fn = name.removeprefix(prefix + '/')
            if name == fn or fn not in expected:
                raise ValueError('Unknown or duplicate package member')
            expected.remove(fn)
            if not win and not archive.getmember(name).isreg():
                raise ValueError('Not a regular file')
            with archive.open(name) if win else archive.extractfile(name) as file:
                header = file.read(4096)
                if not header or (fn != 'headless.md' and not check_header(header, os_name, arch)):
                    raise ValueError('Wrong or empty package member')
        if expected:
            raise ValueError('Incomplete package')
    print(path, 'OK')


if __name__ == '__main__':
    if not re.fullmatch(r'[A-Za-z0-9.-]+', sys.argv[1]):
        raise ValueError('Invalid version')
    for platform in ('linux', 'darwin', 'windows'):
        for cpu in ('amd64', 'arm64'):
            verify(sys.argv[1], platform, cpu)
