import type { SettingsSectionId } from '../components/NisooSettingsModal';

/**
 * Maps retired legacy `/control/*` or `/?admin=1&view=...` bookmarks cleanly
 * to the single-surface full-page Settings section so old links never 404 or blank-screen.
 */
export function resolveLegacyControlRedirect(
  pathname: string,
  search: string,
): SettingsSectionId | null {
  const params = new URLSearchParams(search || '');
  const pathMatch = /^\/control(?:\/([^/?#]+))?\/?$/i.exec(pathname || '');
  const isLegacyAdmin = Boolean(pathMatch) || params.get('admin') === '1';
  if (!isLegacyAdmin) return null;

  const view = (pathMatch?.[1] || params.get('view') || 'overview').trim().toLowerCase();
  const section = (params.get('section') || '').trim().toLowerCase();

  switch (view) {
    case 'models':
    case 'routing':
      if (section === 'routing' || section === 'engines') return 'pools';
      if (section === 'usage') return 'usage';
      return 'providers';
    case 'runtime':
    case 'integrations':
      return 'channels';
    case 'tools':
    case 'skills':
    case 'knowledge':
      return 'connectors';
    case 'memories':
      return 'memory';
    case 'roles':
    case 'appearance':
    case 'visual':
    case 'scenes':
    case 'worldbook':
    case 'samples':
      return section === 'voice' ? 'voice' : 'avatar';
    case 'media':
    case 'assets':
    case 'stickers':
      return section === 'voice' ? 'voice' : 'avatar';
    case 'security':
      return 'toolbox';
    case 'system':
      if (section === 'credentials') return 'vault';
      if (section === 'sync') return 'device';
      return 'storage';
    case 'operations':
    case 'points':
    case 'overview':
    default:
      return 'general';
  }
}
