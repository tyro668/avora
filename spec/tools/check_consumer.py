"""Compile the Go quickstart and validate live gateway responses against OpenAPI."""
import json
from pathlib import Path
import re
import subprocess
import tempfile

from jsonschema import Draft202012Validator, FormatChecker
import yaml

ROOT = Path(__file__).resolve().parents[2]
SPEC = ROOT / 'spec'


def snippets(path, language):
    source = (ROOT / path).read_text(encoding='utf-8')
    return re.findall(rf'^```{language}\n(.*?)^```', source, re.M | re.S)


for path in ('docs/saas-quickstart.md', 'sdk/python/README.md', 'sdk/java/README.md'):
    samples = snippets(path, 'python')
    if not samples:
        raise ValueError(f'missing Python example: {path}')
    for sample in samples:
        compile(sample, path, 'exec')
node_samples = snippets('sdk/node/README.md', 'js')
if not node_samples:
    raise ValueError('missing Node example')
for sample in node_samples:
    subprocess.run(['node', '--input-type=module', '--check'], check=True, text=True, input=sample)
with tempfile.TemporaryDirectory() as d:
    example = Path(d) / 'integration.go'
    example.write_text(next(s for s in snippets('sdk/go/README.md', 'go') if s.startswith('package ')), encoding='utf-8')
    subprocess.run(['go', 'build', str(example)], check=True, cwd=ROOT)

# Resolve only local component references and the local shared definitions.
# No network retrieval, and validate the response actually selected by status and MIME.
api = yaml.safe_load((SPEC / 'openapi.yaml').read_text(encoding='utf-8'))
defs = json.loads((SPEC / 'schemas/defs.json').read_text(encoding='utf-8'))


def expand(node, root=api):
    if isinstance(node, list):
        return [expand(value, root) for value in node]
    if not isinstance(node, dict):
        return node
    if '$ref' in node:
        document, pointer = node['$ref'].split('#/')
        source = {'': root, 'schemas/defs.json': defs}[document]
        target = source
        for part in pointer.split('/'):
            target = target[part]
        return expand(target, source)
    return {key: expand(value, root) for key, value in node.items()}


run = subprocess.run(['go', 'test', '-v', '-count=1', '-run', '^TestConsumerErrorAndListShapes$',
                      './internal/lmbp/gateway'], stdout=subprocess.PIPE, text=True, cwd=ROOT)
if run.returncode:
    print(run.stdout)
    run.check_returncode()
checked = 0
for line in run.stdout.splitlines():
    if 'HTTP-FIXTURE ' not in line:
        continue
    method, path, status, mime, payload = line.split('HTTP-FIXTURE ', 1)[1].split(' ', 4)
    response = expand(api['paths'][path][method.lower()]['responses'][status])
    schema = response['content'][mime]['schema']
    Draft202012Validator(schema, format_checker=FormatChecker()).validate(json.loads(payload))
    checked += 1
if checked != 15:
    raise ValueError(f'expected 15 HTTP fixtures, found {checked}')
print(f'OK consumer docs and {checked} live HTTP responses')
