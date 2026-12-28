import { ApiError, apiRequest } from './api';
import {
  normalizeMemoryImportResult, normalizeOnboardingStatus, normalizePrivacyStatus,
  type MemoryImportFormat, type MemoryImportResult, type OnboardingMode,
  type OnboardingStatus, type PrivacyStatus,
} from './onboarding-core';
export * from './onboarding-core';

/* 入住层接口：后端并行落地，全部容错对接。
   状态/私密拉不到返回 null（界面诚实说明，不假装已就绪）；
   写入类（导入/选择）失败照常抛错，由界面把原因说清楚。 */

export const fetchOnboardingStatus = (): Promise<OnboardingStatus | null> =>
  apiRequest<unknown>('/api/v1/onboarding/status')
    .then((d) => normalizeOnboardingStatus(d))
    .catch(() => null);

export const fetchPrivacyStatus = (): Promise<PrivacyStatus | null> =>
  apiRequest<unknown>('/api/v1/privacy/status')
    .then((d) => normalizePrivacyStatus(d))
    .catch(() => null);

/* 记忆导入：内容只发给本地 core 解析，不经任何第三方。 */
export const importMemory = (body: {
  format: MemoryImportFormat;
  content: string;
  personaId?: string;
}): Promise<MemoryImportResult> =>
  apiRequest<unknown>('/api/v1/memory/import', {
    method: 'POST',
    body: JSON.stringify({
      format: body.format,
      content: body.content,
      ...(body.personaId ? { personaId: body.personaId } : {}),
    }),
  }).then((d) => normalizeMemoryImportResult(d));

export type OnboardingChooseBody = {
  mode: OnboardingMode;
  providerPreset?: string;
  apiBase?: string;
  apiKey?: string;
  model?: string;
  partnerId?: string;
};

/* 选入住方式。接口可能还没落地：404/405/501 时抛带标记的错误，
   界面据此提示「本地 core 还没开通这一步」，而不是笼统失败。 */
export class OnboardingChooseUnavailable extends Error {
  constructor() {
    super('本地 core 还没开通这一步入住接口');
    this.name = 'OnboardingChooseUnavailable';
  }
}

export const chooseOnboarding = async (body: OnboardingChooseBody): Promise<OnboardingStatus | null> => {
  try {
    const d = await apiRequest<unknown>('/api/v1/onboarding/choose', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    return d && typeof d === 'object' ? normalizeOnboardingStatus(d) : null;
  } catch (cause) {
    if (cause instanceof ApiError && [404, 405, 501].includes(cause.status)) {
      throw new OnboardingChooseUnavailable();
    }
    throw cause;
  }
};

/* 导入接口未就绪时的诚实文案（内容没有发到任何地方）。 */
export function memoryImportErrorText(cause: unknown): string {
  if (cause instanceof ApiError && [404, 405, 501].includes(cause.status)) {
    return '本地 core 还没开通记忆导入，这份内容没有发到任何地方。等 core 更新后再来带，或者先去和她聊聊。';
  }
  return cause instanceof Error && cause.message
    ? `没带进来：${cause.message}`
    : '没带进来，稍后再试。内容只在本机，没有发给第三方。';
}
