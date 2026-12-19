import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { resolve } from 'node:path'
import postcss from 'postcss'

const root = fileURLToPath(new URL('../../../', import.meta.url))
const git = (...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8' })
const metrics = ['directColors', 'important', 'backdrop']

export function measure(files) {
  const counts = { allColors: 0, directColors: 0, important: 0, backdrop: 0 }
  const lines = new Map()
  for (const [path, source] of files) {
    postcss.parse(source, { from: path }).walkDecls(decl => {
      const value = decl.value.replace(/url\([^)]*\)|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/gi, '')
      const colors = value.match(/#(?:[a-f\d]{8}|[a-f\d]{6}|[a-f\d]{4}|[a-f\d]{3})\b|\b(?:rgba?|hsla?)\(/gi)?.length ?? 0
      const changes = {
        allColors: colors,
        directColors: decl.prop.startsWith('--') ? 0 : colors,
        important: Number(Boolean(decl.important)),
        backdrop: Number(/^(?:-webkit-)?backdrop-filter$/i.test(decl.prop)),
      }
      const key = `${path}:${decl.source.start.line}`
      const line = lines.get(key) ?? {}
      for (const [metric, n] of Object.entries(changes)) {
        counts[metric] += n
        line[metric] = (line[metric] ?? 0) + n
      }
      lines.set(key, line)
    })
  }
  return { counts, lines }
}

function snapshot(revision) {
  const commit = git('rev-parse', '--verify', '--end-of-options', `${revision}^{commit}`).trim()
  const files = git('ls-tree', '-rz', '--name-only', commit, '--', 'go/webui/src/').split('\0').filter(p => /\.css$/i.test(p))
  if (!files.length) throw new Error(`No CSS baseline at ${commit}`)
  console.log(commit, files.length, 'CSS files')
  return measure(files.map(file => [file, git('show', `${commit}:${file}`)]))
}

export function increases(before, after) {
  return metrics.filter(metric => after.counts[metric] > before.counts[metric])
}

if (resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [, , base, target = 'HEAD'] = process.argv
  if (!base) throw new Error('Expected base Git revision')
  const before = snapshot(base)
  const after = snapshot(target)
  for (const [metric, n] of Object.entries(after.counts)) {
    console.log(`${metric}: ${before.counts[metric]} -> ${n} (delta ${n - before.counts[metric]})`)
  }
  for (const metric of increases(before, after)) {
    process.exitCode = 1
    for (const [location, line] of after.lines) {
      const old = before.lines.get(location)?.[metric] ?? 0
      if (line[metric] > old) console.error(`${location} ${metric}: ${old} -> ${line[metric]} (+${line[metric] - old})`)
    }
  }
}
