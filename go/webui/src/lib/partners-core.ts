
export type Partner = {
  id: string; name: string; baseUrl?: string; model?: string;
  capabilities?: string[]; simulated?: boolean;
  available: boolean; detail?: string; inFlight: number;
};
export type PartnerAttempt = { partnerId: string; ok: boolean; durationMs: number; error?: string };
export type DispatchResult = {
  delegationId: string; partnerId?: string; partnerName?: string; simulated?: boolean;
  selectionWhy: string; state: string; result?: string; summary?: string;
  usage?: Record<string, unknown> | null; durationMs: number; streamChunks?: number;
  resultHash?: string;
  attempts: PartnerAttempt[]; error?: string;
};
export type LedgerItem = {
  delegationId: string; fromAgent: string; toAgent: string; goal: string; state: string;
  resultSummary?: string; errorMessage?: string; createdAt: string; updatedAt: string;
};
export type LedgerDetail = {
  result?: string; summary?: string; selectionWhy?: string; durationMs?: number;
  usage?: Record<string, unknown> | null; attempts?: PartnerAttempt[]; simulated?: boolean;
};

export function ledgerStateLabel(state: string): string {
  return ({ waiting_human: '等你拍板', completed: '已记账', cancelled: '已打回' } as Record<string, string>)[state] || state;
}
export function parseLedgerDetail(item: LedgerItem): LedgerDetail {
  try { return JSON.parse(item.resultSummary || '{}') as LedgerDetail; } catch { return {}; }
}
export function filterPartners(partners: Partner[], query: string, capability: string): Partner[] {
  const q = query.trim().toLowerCase();
  return partners.filter((p) =>
    (!capability || (p.capabilities || []).includes(capability)) &&
    (!q || p.name.toLowerCase().includes(q) || p.id.toLowerCase().includes(q) ||
      (p.capabilities || []).some((c) => c.toLowerCase().includes(q))));
}
export function sortPartners(partners: Partner[], pinned: string[], recent: string[]): Partner[] {
  const rank = (p: Partner) => {
    const pi = pinned.indexOf(p.id); if (pi >= 0) return pi;
    const ri = recent.indexOf(p.id); if (ri >= 0) return 1000 + ri;
    return 2000;
  };
  return [...partners].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}
export function formatDuration(ms?: number): string {
  if (!ms && ms !== 0) return '—';
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`;
}
