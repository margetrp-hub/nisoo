# /// script
# dependencies = ["jsonschema>=4,<5"]
# ///
"""uv run scripts/check-codex-m0.py [--handshake]. No turns, credentials or tools."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
from threading import Timer

from jsonschema import Draft7Validator


manifest = json.loads(Path(__file__).with_name('codex-m0.json').read_text(encoding='utf-8'))
requests = {
    'initialize': ('v1/Initialize', 'handshake', 'block'),
    'item/commandExecution/requestApproval': ('CommandExecutionRequestApproval', 'ask', 'deny'),
    'item/fileChange/requestApproval': ('FileChangeRequestApproval', 'ask', 'deny'),
    'turn/interrupt': ('v2/TurnInterrupt', 'pending', 'block'),
}


def replay(frame, schemas, pending):
    def valid(name, payload):
        return Draft7Validator(schemas[name + '.json']).is_valid(payload)

    method = frame.get('method')
    params = frame.get('params')
    rid = frame.get('id')
    if method in requests:
        prefix, action, on_error = requests[method]
        if rid is None or not valid(prefix + 'Params', params):
            return on_error
        pending[rid] = prefix
        return action
    if method is None:
        prefix = pending.get(rid)
        if not prefix or 'error' in frame or not valid(prefix + 'Response', frame.get('result')):
            return 'block'
        if prefix == 'v1/Initialize':
            return 'ready'
        if prefix == 'v2/TurnInterrupt':
            return 'pending'
        return frame['result']['decision']
    if rid is not None:
        return 'deny'
    if method == 'initialized':
        return 'ack'
    if method == 'item/completed':
        if not valid('v2/ItemCompletedNotification', params):
            return 'reconcile'
        return params['item']['type']
    if method == 'turn/completed':
        if valid('v2/TurnCompletedNotification', params):
            status = params['turn']['status']
            if status in ('completed', 'failed', 'interrupted'):
                return status
        return 'reconcile'
    return 'ignore'


def verify(root, handshake):
    cli = shutil.which('codex')
    if not cli:
        raise SystemExit('No Codex candidate installed')
    env = {k: v for k, v in os.environ.items() if k.upper() in ('PATH', 'SYSTEMROOT', 'TEMP', 'TMP', 'USERPROFILE', 'HOME')}
    env['CODEX_HOME'] = str(root)

    def run(*args):
        return subprocess.run([cli, *args], stdin=subprocess.DEVNULL, encoding='utf-8', capture_output=True,
                              cwd=root, env=env, check=True, timeout=30).stdout

    version = run('--version').strip()
    if version != manifest['candidate'] or manifest['executionEnabled']:
        raise SystemExit('Unverified candidate or unsafe M0 manifest. Execution blocked.')
    folder = root / 'schema'
    run('app-server', 'generate-json-schema', '--out', str(folder))
    schemas = {p.relative_to(folder).as_posix(): json.loads(p.read_text(encoding='utf-8'))
               for p in folder.rglob('*.json')}
    digest = hashlib.sha256(json.dumps(schemas, sort_keys=True, separators=(',', ':')).encode()).hexdigest()
    if len(schemas) != manifest['schemaCount'] or digest != manifest['schemaSha256']:
        raise SystemExit(f'Unverified schema {digest}. Execution blocked.')
    pending = {}
    fixtures = manifest['fixtures']
    for i, (expected, frame) in enumerate(fixtures):
        actual = replay(frame, schemas, pending)
        if actual != expected:
            raise SystemExit(f'Fixture {i}: {actual} != {expected}')
    print(version, digest, len(fixtures), 'fixtures passed')
    if handshake:
        # Only the two initialization messages can leave this offline fixture runner.
        request = {'method': 'initialize', 'id': 1, 'params': {'clientInfo': {'name': 'nisoo_m0', 'version': '0.0.0'}}}
        ack = {'method': 'initialized', 'params': {}}
        with subprocess.Popen([cli, 'app-server', '--listen', 'stdio://'], cwd=root, env=env,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                              encoding='utf-8') as proc:
            timer = Timer(20, proc.kill)
            timer.start()
            try:
                print(json.dumps(request), file=proc.stdin, flush=True)
                for line in proc.stdout:
                    reply = json.loads(line)
                    if 'id' not in reply:
                        continue
                    if replay(reply, schemas, {1: 'v1/Initialize'}) != 'ready':
                        raise SystemExit('Handshake failed. Execution blocked.')
                    print(json.dumps(ack), file=proc.stdin, flush=True)
                    proc.communicate()
                    if proc.returncode != 0:
                        raise SystemExit('Handshake interrupted. Execution blocked.')
                    break
                else:
                    raise SystemExit('No initialize response. Execution blocked.')
            finally:
                timer.cancel()
                if proc.poll() is None:
                    proc.kill()
        print('Isolated initialize response validated. No turn started.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--handshake', action='store_true')
    options = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        verify(Path(directory).resolve(), options.handshake)
