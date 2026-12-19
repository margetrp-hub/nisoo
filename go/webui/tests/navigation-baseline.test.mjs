import test from 'node:test';
import assert from 'node:assert/strict';
import { ALL_CONSOLE_ITEMS, extractControlPathView, resolveViewAndSection } from '../src/lib/consoleNav.ts';

test('M0 legacy console links still resolve to real destination tabs', () => {
  const groups = {
    'roles/cards': 'worldbook samples roles/personality roles/worldbook roles/profiles roles/bindings roles/styles',
    'roles/appearance': 'appearance visual scenes roles/visual roles/scenes roles/library',
    'roles/voice': 'media/voice',
    'assets/history': 'media/history',
    'assets/generation': 'media',
    'assets/stickers': 'stickers roles/stickers',
    'assets/presets': 'assets/photos assets/videos assets/songs',
    'operations/points': 'points',
    'runtime/notify': 'security/notify',
    'runtime/chat': 'runtime/community runtime/commands',
    'runtime/channels': 'integrations',
    'models/routing': 'models/engines routing',
    'system/config': 'system/env system/defaults system/layers',
    'tools/knowledge': 'knowledge',
    'tools/skills': 'skills',
  };
  for (const [dest, paths] of Object.entries(groups)) {
    for (const key of paths.split(' ')) {
      const [page, tab] = key.split('/');
      const { view, section } = resolveViewAndSection(extractControlPathView(`/control/${page}`), tab);
      assert.equal(`${view}/${section}`, dest, key);
      if (dest === 'operations/points') {
        assert.ok(!ALL_CONSOLE_ITEMS.find(item => item.id === view)?.tabs.some(t => t.id === 'points'), 'points tab should be retired from active console tabs');
      } else {
        assert.ok(ALL_CONSOLE_ITEMS.find(item => item.id === view)?.tabs.some(t => t.id === section), dest);
      }
    }
  }
});
