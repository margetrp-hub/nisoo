"""Run the workspace browser test with a disposable Lite Core and a loopback model."""
import argparse
from email.parser import BytesParser
import http.client
import io
import wave
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Responses(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(200 if self.path == '/waiting' and self.server.calls == 3 else 404)
        self.end_headers()

    def dsh(self, data):
        messages = [{'role': 'user', 'content': 'DSH_HANDOFF\n\n【成果】\nLOCAL_OK'}]
        if self.server.dsh_calls:
            messages.extend([{'role': 'assistant', 'content': 'DSH_OK'}, {'role': 'user', 'content': 'DSH_CONTINUE'}])
        self.server.dsh_calls += 1
        if (data != {'model': 'deepseek-v4-flash', 'messages': messages, 'stream': True, 'max_tokens': 4096}
                or self.headers.get('Authorization') or self.headers.get('X-Api-Key')):
            self.server.rejected = True
            self.send_error(400)
            return
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        for event in [
            dict(type='message_start', message=dict(id='msg', type='message', role='assistant', content=[],
                 model='deepseek-v4-flash', usage=dict(input_tokens=1, output_tokens=0))),
            dict(type='content_block_start', index=0, content_block=dict(type='text', text='')),
            dict(type='content_block_delta', index=0, delta=dict(type='text_delta', text='DSH_OK')),
            dict(type='content_block_stop', index=0),
            dict(type='message_delta', delta=dict(stop_reason='end_turn', stop_sequence=None), usage=dict(output_tokens=2)),
            dict(type='message_stop'),
        ]:
            self.wfile.write(('event: '+event['type']+'\ndata: '+json.dumps(event)+'\n\n').encode())

    def do_POST(self):
        size = int(self.headers.get('Content-Length', '0'))
        if self.path == '/v1/audio/speech' and 0 < size < 2**16:
            body = json.loads(self.rfile.read(size))
            self.server.tts_calls += 1
            if (self.headers.get('Authorization') != 'Bearer qa-stt-b' or body.get('model') != 'fixture-tts'
                    or body.get('voice') != 'fixture-role' or not body.get('input')):
                self.server.rejected = True
                self.send_error(400)
                return
            data = io.BytesIO()
            with wave.open(data, 'wb') as audio:
                audio.setparams((1, 2, 8000, 0, 'NONE', 'NONE'))
                audio.writeframes(bytes(3200))
            self.send_response(200)
            self.send_header('Content-Type', 'audio/wav')
            self.end_headers()
            self.wfile.write(data.getvalue())
            return
        if self.path == '/v1/audio/transcriptions'  and 0 < size < 2**21:
            mime = BytesParser().parsebytes(b'Content-Type: ' + self.headers['Content-Type'].encode() + b'\r\n\r\n' + self.rfile.read(size))
            fields = {p.get_param('name', header='Content-Disposition'): p.get_payload(decode=True) for p in mime.get_payload()}
            route = self.headers.get('Authorization', '').removeprefix('Bearer qa-stt-')
            self.server.audio.append(route)
            if (route not in ('a', 'b') or not fields.get('file') or fields.get('model') != ('transcribe-'+route).encode()
                    or fields.get('language') != (b'zh' if route=='a' else b'en')):
                self.server.rejected = True
                self.send_error(400)
                return
            self.send_response(200)
            self.send_header('Content-Type','application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'text': 'SPEECH_'+route}).encode())
            return
        if self.path == '/v1/messages'  and 0 < size < 2**21:
            self.dsh(json.loads(self.rfile.read(size)))
            return
        if self.path != '/v1/responses' or self.headers.get('Authorization') or not 0 < size < 2**21:
            self.send_error(400)
            return
        data = json.loads(self.rfile.read(size))
        index = self.server.calls
        self.server.calls += 1
        messages = [{'role': 'user', 'content': 'NISOO_LOCAL_CHECK'}]
        if index == 1:
            messages.extend([{'role': 'assistant', 'content': 'LOCAL_OK'},
                             {'role': 'user', 'content': 'NISOO_LOCAL_CHECK second\n\n【下一步】\n检查文件版本'}])
        if index == 2:
            messages = [{'role': 'user', 'content': 'NISOO_LOCAL_CHECK stop'}]
        if data != {'model': 'fixture', 'input': messages, 'stream': True, 'store': False}:
            self.server.rejected = True
            self.send_error(400)
            return
        if index == 2:
            # Withhold the final SSE frame so a normal completion cannot win the race.
            time.sleep(30)
            return
        msg = {'type': 'message', 'id': f'msg{index}', 'role': 'assistant', 'content': []}
        done = {**msg, 'content': [{'type': 'output_text', 'text': 'LOCAL_OK'}]}
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        for frame in [
            {'type': 'response.created', 'response': {'id': 'resp'}},
            {'type': 'response.output_item.added', 'item': msg},
            {'type': 'response.output_text.delta', 'delta': 'LOCAL_OK'},
            {'type': 'response.output_item.done', 'item': done},
            {'type': 'response.completed', 'response': {'id': 'resp', 'usage': {
                'input_tokens': 4, 'output_tokens': 2, 'total_tokens': 6}}},
        ]:
            self.wfile.write(('data: ' + json.dumps(frame) + '\n\n').encode())


def run(runtime, folder, server):
    dual = os.environ.get('NISOO_TEST_DSH_SESSION') == '1'
    keep = {'PATH', 'SYSTEMROOT', 'TEMP', 'TMP', 'USERPROFILE', 'LOCALAPPDATA', 'APPDATA',
            'PROGRAMFILES', 'PROGRAMFILES(X86)', 'COMSPEC', 'PLAYWRIGHT_BROWSERS_PATH', 'PATHEXT', 'HOME'}
    env = {k: v for k, v in os.environ.items() if k.upper() in keep}
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    key = secrets.token_hex(24)
    (Path(folder) / 'AGENTS.md').write_text('PRIVATE_PARENT_RULE', encoding='utf-8')
    proc = subprocess.Popen(
        [runtime, '--lite', '--port', str(port), '--data-dir', folder], cwd=folder,
        env={**env, 'ERDAI_ADMIN_TOKEN': key, 'ERDAI_TEST_STT_A': 'qa-stt-a', 'ERDAI_TEST_STT_B': 'qa-stt-b'}, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0))
    log_chunks: list[bytes] = []

    def _drain_stdout() -> None:
        assert proc.stdout is not None
        while True:
            chunk = proc.stdout.read(8192)
            if not chunk:
                break
            log_chunks.append(chunk)

    drain_thread = threading.Thread(target=_drain_stdout, daemon=True)
    drain_thread.start()
    try:
        for _ in range(60):
            if proc.poll() is not None:
                raise RuntimeError('Lite exited before health check')
            conn = http.client.HTTPConnection('127.0.0.1', port, timeout=1)
            try:
                conn.request('GET', '/healthz')
                if conn.getresponse().status == 200:
                    break
            except OSError:
                pass
            finally:
                conn.close()
            time.sleep(.25)
        else:
            raise RuntimeError('Lite health timeout')
        for route in ('a', 'b'):
            conn = http.client.HTTPConnection('127.0.0.1', port, timeout=5)
            try:
                conn.request('PUT', '/api/v1/provider-connections/qa-stt-'+route, json.dumps({
                    'provider': 'qa-stt-'+route, 'protocol': 'openai_compatible', 'enabled': True,
                    'apiBase': f'http://127.0.0.1:{server.server_port}/v1', 'credentialRef': 'ERDAI_TEST_STT_'+route.upper()}),
                    {'X-Erdai-Admin-Token':key, 'Content-Type':'application/json'})
                response = conn.getresponse()
                if response.status != 200:
                    raise RuntimeError(f'fixture setup failed: {response.status} {response.read()[:200]}')
            finally:
                conn.close()
        script = Path(__file__).resolve().with_name('e2e-webui-smoke.mjs')
        result = subprocess.run(
            ['node', script, '--url', f'http://127.0.0.1:{port}'], cwd=folder, timeout=180,
            env={**env, 'NISOO_QA_DIR': os.environ.get('NISOO_QA_DIR', ''), 'ERDAI_E2E_TOKEN': key, 'NISOO_TEST_STT': '1', 'NISOO_TEST_WORK': '1', 'NISOO_TEST_CODEX_STOP': '1',
                 'NISOO_TEST_DSH_SESSION': '1' if dual else '0', 'NISOO_TEST_CODEX_SESSION': '1', 'NISOO_TEST_LOCAL_PORT': str(server.server_port)},
            capture_output=True)
        print((result.stdout + result.stderr).decode(errors='replace').replace(key, '[redacted]'))
        result.check_returncode()
        if server.tts_calls != 1:
            raise RuntimeError('unexpected synthesis destination or duplicate')
        if server.audio != ['b', 'a', 'a']:
            raise RuntimeError('unexpected audio destination or duplicate upload')
        if server.calls != 3 or server.dsh_calls != (2 if dual else 0) or server.rejected:
            raise RuntimeError('unexpected request count or unselected context')
        print(f'PASS {server.calls} Codex, {server.dsh_calls} DSH requests, selected context only')
    finally:
        if proc.poll() is None:
            proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
        drain_thread.join(timeout=5)
        out = b"".join(log_chunks)
        if key.encode() in out:
            raise RuntimeError('admin token in Core log')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('runtime', type=Path, help='path to the built Lite Core executable')
    binary = parser.parse_args().runtime.resolve(strict=True)
    with tempfile.TemporaryDirectory() as tmp, ThreadingHTTPServer(('127.0.0.1', 0), Responses) as fixture:
        fixture.calls = fixture.dsh_calls = 0
        fixture.rejected = False
        fixture.audio = []
        fixture.tts_calls = 0
        threading.Thread(target=fixture.serve_forever, daemon=True).start()
        try:
            run(binary, tmp, fixture)
        finally:
            fixture.shutdown()
