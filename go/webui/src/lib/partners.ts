import { apiRequest } from './api';
import type { DispatchResult, LedgerItem, Partner } from './partners-core';
export * from './partners-core';

export const fetchPartners = () =>
  apiRequest<{ partners: Partner[] }>('/api/v1/partners').then((d) => d.partners || []);
export const dispatchPartner = (body: {
  goal: string; context?: string; partnerId?: string; capability?: string; personaId?: string; stream?: boolean;
}) => apiRequest<DispatchResult>('/api/v1/partners/dispatch', { method: 'POST', body: JSON.stringify(body) });
export const decidePartner = (delegationId: string, decision: 'approve' | 'reject', note?: string, resultHash?: string) =>
  apiRequest<{ delegationId: string; state: string; resultHash?: string }>('/api/v1/partners/decide', {
    method: 'POST',
    body: JSON.stringify({ delegationId, decision, note: note || '', ...(resultHash ? { resultHash } : {}) }),
  });
export const fetchLedger = () =>
  apiRequest<{ items: LedgerItem[] }>('/api/v1/partners/ledger').then((d) => d.items || []);

