import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import postcss from 'postcss'

const srcDir = fileURLToPath(new URL('../src/', import.meta.url))

const CORE_STYLE_SHEETS = [
  'styles/app-layers.css',
  'styles/workspace-layers.css',
  'styles.css',
  'admin-console-bootstrap.css',
  'styles/nisoo-unified-v2.css',
  'styles/workbench-shell.css',
  'styles/nisoo-settings.css',
]

function stripCssCommentsAndStrings(css) {
  return css
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/g, '')
}

function checkBalancedBraces(css) {
  const cleaned = stripCssCommentsAndStrings(css)
  let depth = 0
  for (let i = 0; i < cleaned.length; i++) {
    const ch = cleaned[i]
    if (ch === '{') depth++
    else if (ch === '}') {
      depth--
      if (depth < 0) return { balanced: false, depth }
    }
  }
  return { balanced: depth === 0, depth }
}

test('retired legacy /control CSS manifest and styles/console layers stay deleted', () => {
  assert.ok(!fs.existsSync(path.join(srcDir, 'admin-console.css')), 'admin-console.css should stay retired')
  assert.ok(!fs.existsSync(path.join(srcDir, 'styles/console')), 'styles/console/ should stay retired')
})

test('every active core CSS layer exists, is non-empty, parses cleanly, and has balanced braces', () => {
  for (const relPath of CORE_STYLE_SHEETS) {
    const absPath = path.resolve(srcDir, relPath)
    assert.ok(fs.existsSync(absPath), `Missing core stylesheet: ${relPath}`)
    const css = fs.readFileSync(absPath, 'utf8')
    assert.ok(css.trim().length > 0, `Core stylesheet must be non-empty: ${relPath}`)
    const { balanced, depth } = checkBalancedBraces(css)
    assert.ok(balanced, `Unbalanced braces in ${relPath} (final depth: ${depth})`)
    assert.doesNotThrow(
      () => postcss.parse(css, { from: absPath }),
      `PostCSS failed to parse ${relPath}`,
    )
  }
})

test('W4 CSS @layer cascade order is declared canonically and retired .nisoo-icon-rail stays deleted', () => {
  const appLayers = fs.readFileSync(path.resolve(srcDir, 'styles/app-layers.css'), 'utf8')
  const wsLayers = fs.readFileSync(path.resolve(srcDir, 'styles/workspace-layers.css'), 'utf8')
  assert.match(appLayers, /@layer\s+nisoo-base,\s*nisoo-theme,\s*craft-ui,\s*nisoo-legacy,\s*nisoo-shell,\s*nisoo-components,\s*nisoo-workspace,\s*nisoo-overrides;/)
  assert.match(wsLayers, /layer\(nisoo-legacy\)/)
  assert.match(wsLayers, /layer\(nisoo-workspace\)/)
  const layoutCss = fs.readFileSync(path.resolve(srcDir, 'styles/nisoo-layout.css'), 'utf8')
  const shellCss = fs.readFileSync(path.resolve(srcDir, 'styles/nisoo-shell.css'), 'utf8')
  assert.doesNotMatch(layoutCss, /\.nisoo-icon-rail\b/)
  assert.doesNotMatch(shellCss, /\.nisoo-icon-rail\b/)
})
