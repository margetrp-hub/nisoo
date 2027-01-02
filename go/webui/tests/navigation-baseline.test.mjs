import test from 'node:test';
import assert from 'node:assert/strict';
import { resolveLegacyControlRedirect } from '../src/lib/legacyRouteRedirect.ts';

test('retired /control and ?admin=1 bookmarks map cleanly to full-page Settings sections', () => {
  assert.equal(resolveLegacyControlRedirect('/chat', ''), null);
  assert.equal(resolveLegacyControlRedirect('/', '?desktop=1'), null);
  assert.equal(resolveLegacyControlRedirect('/control', ''), 'general');
  assert.equal(resolveLegacyControlRedirect('/control/models', '?section=routing'), 'pools');
  assert.equal(resolveLegacyControlRedirect('/control/models', ''), 'providers');
  assert.equal(resolveLegacyControlRedirect('/control/runtime', ''), 'channels');
  assert.equal(resolveLegacyControlRedirect('/control/tools', ''), 'connectors');
  assert.equal(resolveLegacyControlRedirect('/control/memories', ''), 'memory');
  assert.equal(resolveLegacyControlRedirect('/control/roles', '?section=voice'), 'voice');
  assert.equal(resolveLegacyControlRedirect('/control/system', '?section=credentials'), 'vault');
  assert.equal(resolveLegacyControlRedirect('/control/system', '?section=sync'), 'device');
  assert.equal(resolveLegacyControlRedirect('/control/system', ''), 'storage');
  assert.equal(resolveLegacyControlRedirect('/', '?admin=1&view=security'), 'toolbox');
});
