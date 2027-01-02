import {
  DEFAULT_BOT2API_BASE_URL,
  DEFAULT_BOT2API_CREDENTIAL_REF,
} from '../config/nisooConfig';
import type {
  Bot2ApiGatewayState,
  Bot2ApiPlatformItem,
  Bot2ApiProbeResult,
} from '../components/partners/partnersTypes';
import { apiRequest } from './api';

export type {
  Bot2ApiGatewayState,
  Bot2ApiPlatformItem,
  Bot2ApiProbeResult,
};

export function defaultBot2ApiGatewayState(): Bot2ApiGatewayState {
  return {
    enabled: false,
    baseUrl: DEFAULT_BOT2API_BASE_URL,
    credentialRef: DEFAULT_BOT2API_CREDENTIAL_REF,
    credentialReady: false,
    syncMuseNativeBot: true,
    platforms: [],
  };
}

export function mergeBot2ApiGatewayState(
  prev: Bot2ApiGatewayState,
  res?: Partial<Bot2ApiGatewayState> | null,
): Bot2ApiGatewayState {
  if (!res) return prev;
  return {
    enabled: res.enabled !== undefined ? Boolean(res.enabled) : prev.enabled,
    baseUrl: res.baseUrl || prev.baseUrl,
    credentialRef: res.credentialRef || prev.credentialRef,
    credentialReady:
      res.credentialReady !== undefined ? Boolean(res.credentialReady) : prev.credentialReady,
    syncMuseNativeBot:
      res.syncMuseNativeBot !== undefined ? Boolean(res.syncMuseNativeBot) : prev.syncMuseNativeBot,
    platforms: Array.isArray(res.platforms) ? res.platforms : prev.platforms,
  };
}

export async function fetchBot2ApiConfig(signal?: AbortSignal): Promise<Partial<Bot2ApiGatewayState>> {
  return apiRequest<Partial<Bot2ApiGatewayState>>('/api/v1/bot2api/config', { signal });
}

export async function saveBot2ApiConfig(params: {
  baseUrl: string;
  credentialRef?: string;
  apiKey?: string;
  enabled?: boolean;
  syncMuseNativeBot?: boolean;
}): Promise<Bot2ApiGatewayState> {
  const payload: Record<string, unknown> = {
    baseUrl: params.baseUrl.trim(),
    credentialRef: params.credentialRef?.trim() || DEFAULT_BOT2API_CREDENTIAL_REF,
    enabled: params.enabled ?? true,
    syncMuseNativeBot: params.syncMuseNativeBot ?? true,
  };
  if (params.apiKey?.trim()) {
    payload.apiKey = params.apiKey.trim();
  }
  return apiRequest<Bot2ApiGatewayState>('/api/v1/bot2api/config', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export async function probeBot2ApiGateway(params: {
  baseUrl: string;
  apiKey?: string;
  credentialRef?: string;
}): Promise<Bot2ApiProbeResult> {
  return apiRequest<Bot2ApiProbeResult>('/api/v1/bot2api/probe', {
    method: 'POST',
    body: JSON.stringify({
      baseUrl: params.baseUrl.trim(),
      apiKey: params.apiKey?.trim() || '',
      credentialRef: params.credentialRef?.trim() || DEFAULT_BOT2API_CREDENTIAL_REF,
    }),
  });
}

export async function attachBot2ApiPlatform(spec: {
  platform: string;
  name: string;
  model: string;
  memoryScope?: 'all' | 'project' | 'isolated';
  permissionLevel?: 'readonly' | 'approve' | 'project_write';
}): Promise<{ partner?: { id: string; name: string }; message?: string }> {
  return apiRequest<{ partner?: { id: string; name: string }; message?: string }>(
    '/api/v1/bot2api/attach',
    {
      method: 'POST',
      body: JSON.stringify({
        platform: spec.platform,
        name: spec.name,
        model: spec.model,
        memoryScope: spec.memoryScope || 'isolated',
        permissionLevel: spec.permissionLevel || 'readonly',
      }),
    },
  );
}
