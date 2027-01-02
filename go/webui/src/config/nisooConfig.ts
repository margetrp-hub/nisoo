/**
 * Nisoo 前端统一特性开关与默认常量（单一事实源，避免在各组件散落硬编码）。
 */

export const DEFAULT_COMPANION_ID = '';
export const DEFAULT_COMPANION_NAME = 'Nisoo';

export const NISOO_FEATURES = {
  /**
   * 3D 模型（.glb / .vrm / Three.js 人偶）暂转入后续研发阶段，当前版本全面聚焦 2.5D 成品体验。
   * 设为 true 即可无损恢复前端 3D 入口与上传面板。
   */
  experimental3DStage: false,
} as const;

export const OFFICIAL_PRETUNED_REGISTRY_URL = '/puppets/registry.json';

/** 本机默认服务端点与外部工坊源（统一真源，供引导/设置/伙伴接入页共用） */
export const DEFAULT_BOT2API_BASE_URL = 'http://127.0.0.1:18610';
export const DEFAULT_BOT2API_CREDENTIAL_REF = 'NISOO_BOT2API_API_KEY'; // gitleaks:allow (env var reference name, not a secret)
export const DEFAULT_MAGPIE_API_BASE = 'http://127.0.0.1:3425/v1';
export const DEFAULT_OLLAMA_API_BASE = 'http://127.0.0.1:11434/v1';
export const CLOUD_WORKSHOP_ORIGIN = 'https://nisoogo.cv';
