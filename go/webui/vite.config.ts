import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import postcss from 'postcss';

// Preserve the browser host for the server's same-origin write checks in local development.
const apiProxy = { target: 'http://127.0.0.1:6282', xfwd: true };

// Explicit safety prefixes for dynamic @ai-design-system variant/state classes (Verifier V4).
const SAFE_UI_PREFIXES = [
  'ui-panel-', 'ui-button-', 'ui-badge-', 'ui-status-', 'ui-tag-', 'ui-tab-',
  'ui-toast-', 'ui-dialog-', 'ui-dropdown-', 'ui-tooltip-', 'ui-auth-',
  'ui-appearance-', 'ui-command-', 'ui-ai-', 'ui-voice-', 'ui-approval-',
  'ui-slash-', 'ui-tool-', 'ui-backdrop', 'ui-glow-', 'ui-scroll', 'ui-theme',
  'ui-stat-', 'ui-progress-', 'ui-heartbeat-', 'ui-popconfirm-', 'ui-empty-',
  'ui-metadata-', 'ui-radio-', 'ui-skeleton-', 'ui-shortcut-', 'ui-menu-',
  'ui-desktop-', 'ui-sidepanel-', 'ui-direction-', 'ui-family-', 'ui-choice-',
  'ui-btn', 'ui-swatch', 'ui-color', 'ui-kbd',
];

function splitSelectors(sel: string): string[] {
  const parts: string[] = [];
  let cur = '';
  let depth = 0;
  for (const ch of sel) {
    if (ch === '(' || ch === '[') depth += 1;
    else if (ch === ')' || ch === ']') depth = Math.max(0, depth - 1);
    if (ch === ',' && depth === 0) {
      if (cur.trim()) parts.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  if (cur.trim()) parts.push(cur.trim());
  return parts;
}

function pruneUnusedVendorUiCss(): Plugin {
  return {
    name: 'nisoo-prune-unused-vendor-ui-css',
    apply: 'build',
    generateBundle(_options, bundle) {
      const usedUiClasses = new Set<string>();
      const usedUiFamilies = new Set<string>();

      const recordClass = (cls: string) => {
        usedUiClasses.add(cls);
        const parts = cls.split('-');
        if (parts.length >= 2) {
          usedUiFamilies.add(`${parts[0]}-${parts[1]}`);
        }
      };

      for (const item of Object.values(bundle)) {
        if (item.type !== 'chunk') continue;
        for (const match of item.code.matchAll(/\bui-[a-z0-9-]+/g)) {
          recordClass(match[0]);
        }
      }

      const isUiClassKept = (cls: string): boolean => {
        if (usedUiClasses.has(cls)) return true;
        if (SAFE_UI_PREFIXES.some((prefix) => cls === prefix.replace(/-$/, '') || cls.startsWith(prefix))) {
          return true;
        }
        const parts = cls.split('-');
        if (parts.length >= 2 && usedUiFamilies.has(`${parts[0]}-${parts[1]}`)) {
          return true;
        }
        return false;
      };

      const isSelectorKept = (sel: string): boolean => {
        const uiClasses = [...sel.matchAll(/\.(ui-[a-z0-9-]+)/g)].map((m) => m[1]);
        if (!uiClasses.length) return true;
        // `.ui-theme` is a theme scope wrapper in languages.css (e.g. `.ui-theme[data-ui-lang=...] .ui-dead-widget`).
        const targetClasses = uiClasses.filter((c) => c !== 'ui-theme');
        if (!targetClasses.length) return true;
        return targetClasses.some(isUiClassKept);
      };

      for (const item of Object.values(bundle)) {
        if (item.type !== 'asset' || !item.fileName.endsWith('.css')) continue;
        const source = typeof item.source === 'string'
          ? item.source
          : Buffer.from(item.source).toString('utf8');
        if (!source.includes('.ui-')) continue;

        const ast = postcss.parse(source);
        let modified = false;

        ast.walkRules((rule) => {
          if (rule.parent?.type === 'atrule' && /keyframes/i.test(rule.parent.name)) return;
          if (!rule.selector.includes('.ui-')) return;
          const sels = splitSelectors(rule.selector);
          const kept = sels.filter(isSelectorKept);
          if (kept.length === 0) {
            rule.remove();
            modified = true;
          } else if (kept.length < sels.length) {
            rule.selector = kept.join(',');
            modified = true;
          }
        });

        let cleaned = true;
        while (cleaned) {
          cleaned = false;
          ast.walkAtRules((at) => {
            if (at.name === 'media' || at.name === 'supports' || at.name === 'container' || at.name === 'layer') {
              const hasRules = Boolean(at.nodes?.some((n) => n.type === 'rule' || n.type === 'atrule'));
              if (!hasRules) {
                at.remove();
                cleaned = true;
                modified = true;
              }
            }
          });
        }

        if (modified) {
          item.source = ast.toString();
        }
      }
    },
  };
}

export default defineConfig({
  plugins: [react(), pruneUnusedVendorUiCss()],
  base: '/',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    // `three-core` (~660 kB) is isolated and lazy-loaded only when experimental3DStage or Homestead 3D is opened.
    chunkSizeWarningLimit: 700,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: 'three-core',
              test: /node_modules[\\/]three[\\/]/,
            },
          ],
        },
      },
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    proxy: {
      '/api': apiProxy,
      '/auth': apiProxy,
      '/healthz': apiProxy,
      '/icons': apiProxy,
    },
  },
});
