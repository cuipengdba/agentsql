"""Read only signed/checksummed native archives; never trust a prior extraction."""
import argparse
import hashlib
import json
import re
import shutil
import tarfile
from pathlib import Path, PurePosixPath

p = argparse.ArgumentParser()
p.add_argument('--assets', type=Path, required=True)
p.add_argument('--context', type=Path, required=True)
p.add_argument('--version', required=True)
p.add_argument('--unsigned-local-source')
a = p.parse_args()
assert re.fullmatch(r'v\d+\.\d+\.\d+', a.version)

def digest(path):
    h = hashlib.sha256()
    with path.open('rb') as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b''):
            h.update(chunk)
    return h.hexdigest()

manifest = {}
if a.unsigned_local_source:
    assert re.fullmatch('[a-f0-9]{40}',a.unsigned_local_source)
    provenance=json.loads((a.assets/'provenance.json').read_text('utf-8-sig'))
    assert provenance['source']['commit']==a.unsigned_local_source and provenance['source']['dirtyAtBuild'] is False
    assert provenance['version']==a.version and provenance['builder']['go']=='1.26.11'
    for subject in provenance['subjects']:
        assert subject['name'] not in manifest
        manifest[subject['name']]=subject['digest']['sha256']
else:
    for line in (a.assets / 'SHA256SUMS').read_text('utf-8').splitlines():
        m = re.fullmatch(r'([a-f0-9]{64}) [ *]([^/\\]+)', line)
        assert m and m[2] not in manifest, 'Invalid signed manifest'
        manifest[m[2]] = m[1]

results = []
for arch in ('amd64', 'arm64'):
    root = f'agentsql-{a.version}-linux-{arch}'
    archive = a.assets / (root + '.tar.gz')
    assert digest(archive) == manifest[archive.name], 'Archive changed since signature verification'
    dst = a.context / 'inputs' / arch
    dst.mkdir(parents=True, exist_ok=True)
    (dst / 'lib').mkdir(exist_ok=True)
    with tarfile.open(archive, 'r:gz') as t:
        members = {}
        for member in t.getmembers():
            parts = PurePosixPath(member.name).parts
            assert parts and parts[0] == root and '..' not in parts and not member.name.startswith('/')
            assert member.name not in members, 'Duplicate archive entry'
            assert member.isdir() or member.isfile(), 'Unexpected archive link/device'
            members[member.name] = member
        inner = t.extractfile(root + '/SHA256SUMS').read().decode('utf-8')
        expected = {}
        for line in inner.splitlines():
            m = re.fullmatch(r'([a-f0-9]{64})  (.+)', line)
            assert m and m[2] not in expected, 'Invalid native manifest'
            path = PurePosixPath(m[2])
            assert not path.is_absolute() and '..' not in path.parts
            expected[m[2]] = m[1]
        chosen = ['agentsql', 'agentsqlctl'] + sorted(x for x in expected if x.startswith('lib/yashandb/'))
        assert 'lib/yashandb/libyascli.so' in chosen and 'lib/yashandb/libyas_infra.so' in chosen
        files = {}
        for relative in chosen:
            source = t.extractfile(root + '/' + relative)
            target = dst / (relative if '/' not in relative else 'lib/' + relative.removeprefix('lib/yashandb/'))
            assert target.resolve().is_relative_to(dst.resolve())
            target.parent.mkdir(parents=True, exist_ok=True)
            if not target.exists():
                with target.open('xb') as out:
                    shutil.copyfileobj(source, out, 1024 * 1024)
            assert digest(target) == expected[relative], 'Native payload hash mismatch: ' + relative
            files[target.relative_to(dst).as_posix()] = expected[relative]
        assert sorted(x.relative_to(dst).as_posix() for x in dst.rglob('*') if x.is_file()) == sorted(files), 'Unexpected stale image payload'
    assert digest(archive) == manifest[archive.name], 'Archive changed while reading'
    results.append(dict(arch=arch, archiveSHA256=manifest[archive.name], binarySHA256=files['agentsql'], ctlSHA256=files['agentsqlctl'], files=files))
(a.context / 'VERIFIED-INPUTS.json').write_text(json.dumps(results, indent=2) + '\n', encoding='utf-8')
print('VERIFIED_NATIVE_IMAGE_INPUTS=PASS architectures=2 inner_payload_hashes=true mode='+('UNSIGNED_LOCAL_ONLY' if a.unsigned_local_source else 'SIGNED_RELEASE'))
