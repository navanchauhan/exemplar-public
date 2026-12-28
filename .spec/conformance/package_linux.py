"""External package acceptance. Neither runs the binary nor contacts the deployment."""
import hashlib
import json
import os
import re
import shlex
import stat
import struct
import subprocess
import tempfile
from pathlib import Path

contract = json.loads((Path(__file__).resolve().parents[1] / 'contracts/package.json').read_text())
cmd = shlex.split(os.environ.get('PACKAGE_CMD', contract['command']))
sentinel = 'synthetic-do-not-package-this-secret'
env = dict(os.environ, EXEMPLAR_OIDC_CLIENT_SECRET=sentinel, EXEMPLAR_OWNER_TOKEN=sentinel)

def run(outcome, *args):
    r = subprocess.run([*cmd, *args], capture_output=True, env=env, timeout=180)
    want = contract['exits'][outcome]
    assert sentinel.encode() not in r.stdout + r.stderr
    assert r.returncode == want['code'], (outcome, r.returncode, r.stderr[:240])
    for name in ('stdout','stderr'):
        value = getattr(r, name).decode().strip()
        if want[name] == 'usage':
            assert value == contract['usage']
        elif want[name] == 'manifest':
            assert isinstance(json.loads(value), dict)
        elif want[name]:
            assert re.fullmatch(r'error: [^\n]+',value)
        else:
            assert not value
    return r.stdout

def check():
    run('help','--help')
    run('invalid')
    run('invalid','output','another')
    with tempfile.TemporaryDirectory() as folder:
        out = Path(folder) / 'linux build'
        held = Path(folder) / 'occupied'
        held.mkdir()
        (held / 'untouched').write_text('keep me')
        run('failed',held)
        assert (held / 'untouched').read_text() == 'keep me'
        run('failed',out/'no-parent')
        assert not out.exists()
        raw = run('built',out)
        assert set(p.name for p in out.iterdir()) == {'exemplar','manifest.json'}
        assert not out.is_symlink() and all(stat.S_ISREG(p.lstat().st_mode) for p in out.iterdir())
        manifest = json.loads((out / 'manifest.json').read_text())
        assert manifest == json.loads(raw)
        schema = contract['manifest']
        assert set(manifest) == set(schema)
        for key in ('schema','target'):
            assert manifest[key] == schema[key]
        for key in ('sha256','revision'):
            assert re.fullmatch(schema[key], manifest[key])
        assert manifest['revision'] == subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()
        exe = out / 'exemplar'
        data = exe.read_bytes()
        assert os.access(exe, os.X_OK) and hashlib.sha256(data).hexdigest() == manifest['sha256']
        assert sentinel.encode() not in data and manifest['revision'].encode() in data
        assert data[:6] == b'\x7fELF\x02\x01' and struct.unpack_from('<H',data,18)[0] == 62
        offset = struct.unpack_from('<Q',data,32)[0]
        size, count = struct.unpack_from('<HH',data,54)
        assert size >= 56 and count > 0 and offset+size*count <= len(data)
        assert 3 not in {struct.unpack_from('<I',data,offset+i*size)[0] for i in range(count)},'needs a dynamic loader'
        run('failed',out)
        assert exe.read_bytes() == data
        print('PASS package, revision, digest, static Linux amd64 executable, private configuration and overwrite refusal')

if __name__ == '__main__':
    check()
