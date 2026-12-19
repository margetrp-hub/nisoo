// go:embed is scoped to the desktop module. Stage the exact Vite build used
// by the kernel, dropping old hashed chunks when the build changes.
import { cpSync, lstatSync, realpathSync, rmSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = realpathSync(fileURLToPath(new URL('../', import.meta.url)));
const frontend = join(root, 'desktop', 'frontend');
const target = resolve(frontend, 'embedded-ui');
if (realpathSync(frontend) !== frontend || lstatSync(target, { throwIfNoEntry: false })?.isSymbolicLink()) {
  throw new Error(`Refusing to replace a linked UI directory: ${target}`);
}
rmSync(target, { recursive: true, force: true });
cpSync(join(root, 'go', 'webui', 'dist'), target, { recursive: true });
