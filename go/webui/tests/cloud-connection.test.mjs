import assert from 'node:assert/strict';
import test from 'node:test';
import { connectCloud, getCloudConnectionConfig, getSession, logout, saveCloudConnectionConfig, verifyCloudConnection } from '../src/lib/api.ts';

const previous = { serverUrl: 'https://prior.example', token: 'prior', mediaToken: 'prior-media' };
const candidate = { serverUrl: 'https://next.example/base/', token: 'new' };
function nativeClient(t) {
  const store = new Map();
  globalThis.window = {
    location: new URL('https://localhost/'), Capacitor: { isNativePlatform: () => true },
    localStorage: { getItem: key => store.get(key), removeItem: key => store.delete(key), setItem: (key, value) => store.set(key, value) },
  };
  t.after(() => { delete globalThis.window; });
  return store;
}

test('native first launch and invalid legacy bindings stay offline', async t => {
  const store = nativeClient(t);
  const request = t.mock.method(globalThis, 'fetch', async () => Response.json({ data: { authenticated: true } }));
  assert.equal(await getSession(), false);
  for (const serverUrl of ['http://legacy.example', 'https://localhost/', 'https://u:p@host.example', 'https://a.example/?key=x', 'https://a.example/#frag', 'https:bad', 'invalid']) {
    store.set('erdai:cloud-connection:v1', JSON.stringify({ ...previous, serverUrl }));
    assert.equal(await getSession(), false);
    assert.equal(getCloudConnectionConfig().token, '');
    await assert.rejects(connectCloud({ ...candidate, serverUrl }), /HTTPS/);
  }
  assert.equal(request.mock.callCount(), 0);
});

test('probe is isolated and commits a new binding only after positive Core authentication', async t => {
  nativeClient(t);
  saveCloudConnectionConfig(previous);
  const request = t.mock.method(globalThis, 'fetch', async () => Response.json({ data: { authenticated: true, mediaToken: 'new-media' } }));
  const probe = await verifyCloudConnection(candidate);
  assert.deepEqual(getCloudConnectionConfig(), previous);
  const [url, init] = request.mock.calls[0].arguments;
  assert.equal(url, 'https://next.example/base/auth/session');
  assert.equal(init.headers['X-Erdai-Admin-Token'], 'new');
  assert.equal(init.credentials, 'omit');
  assert.equal(init.redirect, 'error');
  await connectCloud(candidate);
  assert.deepEqual(getCloudConnectionConfig(), { ...probe, mediaToken: 'new-media' });
  assert.equal(await getSession(), true);
  await logout();
  assert.equal(await getSession(), false);
  assert.equal(getCloudConnectionConfig().token, '');
  assert.equal(getCloudConnectionConfig().mediaToken, undefined);
  assert.equal(request.mock.callCount(), 3);
});

test('refusal, malformed pages and interrupted connections never replace a working server', async t => {
  const store = nativeClient(t);
  saveCloudConnectionConfig(previous);
  const before = [...store];
  const request = t.mock.method(globalThis, 'fetch');
  for (const response of [new Response('offline', { status: 503 }), new Response('<html>'), Response.json({ authenticated: true }), Response.json({ data: { authenticated: false } }), new Response('', { status: 401 }), null]) {
    request.mock.mockImplementation(async () => {
      assert.deepEqual([...store], before);
      if (!response) throw new TypeError('failed');
      return response;
    });
    await assert.rejects(connectCloud(candidate), { name: 'ApiError' });
    assert.deepEqual([...store], before);
  }
});

test('late session results cannot transfer a media grant across bindings', async t => {
  nativeClient(t);
  saveCloudConnectionConfig(previous);
  t.mock.method(globalThis, 'fetch', async () => {
    saveCloudConnectionConfig(candidate);
    return Response.json({ data: { authenticated: true, mediaToken: 'late' } });
  });
  await getSession();
  assert.equal(getCloudConnectionConfig().mediaToken, undefined);
});
