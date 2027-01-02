// Pure WebCrypto (SubtleCrypto) client for Nisoo Mobile Relay E2E (P-256 + HKDF-SHA256 + AES-256-GCM).
// Wire-compatible with go/internal/relaye2e (zero external dependencies).

export type ParsedPairingLink = {
  relayUrl: string;
  lanUrl: string;
  connectCode: string;
  e2e: boolean;
  version: string;
  raw: string;
};

export type StoredMobilePairing = {
  relayUrl: string;
  lanUrl: string;
  connectCode: string;
  deviceId: string;
  deviceName: string;
  pairedAt: string;
};

export type RelayTunnelResponse = {
  status: number;
  headers?: Record<string, string>;
  body: unknown;
  rawText: string;
};

const STORAGE_KEY = 'nisoo.mobileRelay.pairing.v1';
const DEVICE_ID_KEY = 'nisoo.mobileRelay.deviceId.v1';
const PROTOCOL_DOMAIN = 'nisoo-relay-e2e/v1';
const ROUTING_SALT = 'nisoo-relay-e2e/v1/routing';

function bytesToBase64Url(bytes: Uint8Array): string {
  let bin = '';
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '');
}

function base64UrlToBytes(raw: string): Uint8Array {
  const padded = raw.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((raw.length + 3) % 4);
  const bin = atob(padded);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function concatBytes(...chunks: Uint8Array[]): Uint8Array {
  const total = chunks.reduce((sum, c) => sum + c.length, 0);
  const out = new Uint8Array(total);
  let off = 0;
  for (const c of chunks) {
    out.set(c, off);
    off += c.length;
  }
  return out;
}

function constantTimeEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a[i] ^ b[i];
  return diff === 0;
}

function toArrayBuffer(bytes: Uint8Array): ArrayBuffer {
  const copy = new Uint8Array(bytes.byteLength);
  copy.set(bytes);
  return copy.buffer;
}

async function hkdfSha256(ikm: Uint8Array, salt: Uint8Array, info: Uint8Array, lengthBytes: number): Promise<Uint8Array> {
  const key = await crypto.subtle.importKey('raw', toArrayBuffer(ikm), 'HKDF', false, ['deriveBits']);
  const bits = await crypto.subtle.deriveBits(
    { name: 'HKDF', hash: 'SHA-256', salt: toArrayBuffer(salt), info: toArrayBuffer(info) },
    key,
    lengthBytes * 8,
  );
  return new Uint8Array(bits);
}

export async function deriveRelayRoutingToken(connectCode: string): Promise<string> {
  const enc = new TextEncoder();
  const out = await hkdfSha256(enc.encode(connectCode), enc.encode(ROUTING_SALT), new Uint8Array(0), 16);
  return bytesToBase64Url(out);
}

export function getOrCreateMobileDeviceId(): string {
  try {
    const existing = window.localStorage.getItem(DEVICE_ID_KEY)?.trim();
    if (existing) return existing;
    const rand = new Uint8Array(12);
    crypto.getRandomValues(rand);
    const created = `mob-${bytesToBase64Url(rand)}`;
    window.localStorage.setItem(DEVICE_ID_KEY, created);
    return created;
  } catch {
    return `mob-${Date.now().toString(36)}`;
  }
}

export function getStoredMobilePairing(): StoredMobilePairing | null {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as StoredMobilePairing;
    if (!parsed?.connectCode) return null;
    return parsed;
  } catch {
    return null;
  }
}

export function saveStoredMobilePairing(pairing: StoredMobilePairing): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(pairing));
  } catch {
    // ignore storage errors
  }
}

export function clearStoredMobilePairing(): void {
  try {
    window.localStorage.removeItem(STORAGE_KEY);
  } catch {
    // ignore
  }
}

export function parsePairingUri(input: string): ParsedPairingLink | null {
  const raw = input.trim();
  if (!raw) return null;
  let candidate = raw;
  if (!candidate.includes('://')) {
    return null;
  }
  try {
    // Replace custom nisoo:// scheme with https:// for consistent URL parsing across WebViews
    const normalized = candidate.replace(/^nisoo:\/\//i, 'https://nisoo.local/');
    const url = new URL(normalized);
    const connectCode = (url.searchParams.get('k') || url.searchParams.get('code') || '').trim();
    const relayUrl = (url.searchParams.get('u') || url.searchParams.get('relay') || '').trim();
    const lanUrl = (url.searchParams.get('lan') || '').trim();
    if (!connectCode || (!relayUrl && !lanUrl)) return null;
    return {
      relayUrl,
      lanUrl,
      connectCode,
      e2e: url.searchParams.get('e2e') !== '0',
      version: url.searchParams.get('v') || '1',
      raw,
    };
  } catch {
    return null;
  }
}

function toWebSocketBase(httpOrWsUrl: string): string {
  const trimmed = httpOrWsUrl.trim().replace(/\/+$/, '');
  if (trimmed.startsWith('ws://') || trimmed.startsWith('wss://')) return trimmed;
  if (trimmed.startsWith('https://')) return 'wss://' + trimmed.slice('https://'.length);
  if (trimmed.startsWith('http://')) return 'ws://' + trimmed.slice('http://'.length);
  return 'wss://' + trimmed;
}

function buildNonce(counter: number): Uint8Array {
  const nonce = new Uint8Array(12);
  const view = new DataView(nonce.buffer);
  view.setUint32(0, 0, false);
  view.setUint32(4, Math.floor(counter / 0x100000000), false);
  view.setUint32(8, counter >>> 0, false);
  return nonce;
}

export class MobileRelaySession {
  readonly route: 'lan' | 'relay';
  readonly endpoint: string;
  readonly desktopDeviceId: string;
  private ws: WebSocket;
  private c2sKey: CryptoKey;
  private s2cKey: CryptoKey;
  private sendSeq = 0;
  private pending = new Map<string, { resolve: (res: RelayTunnelResponse) => void; reject: (err: Error) => void }>();
  private listeners = new Set<(evt: Record<string, unknown>) => void>();
  private reqCounter = 0;

  constructor(
    ws: WebSocket,
    c2sKey: CryptoKey,
    s2cKey: CryptoKey,
    route: 'lan' | 'relay',
    endpoint: string,
    desktopDeviceId: string,
  ) {
    this.ws = ws;
    this.c2sKey = c2sKey;
    this.s2cKey = s2cKey;
    this.route = route;
    this.endpoint = endpoint;
    this.desktopDeviceId = desktopDeviceId;
    this.ws.binaryType = 'arraybuffer';
    this.ws.onmessage = (ev) => {
      void this.handleIncoming(ev.data);
    };
    this.ws.onclose = () => {
      for (const [, p] of this.pending) p.reject(new Error('加密隧道已断开'));
      this.pending.clear();
    };
  }

  onEvent(listener: (evt: Record<string, unknown>) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  private async handleIncoming(raw: unknown) {
    try {
      let buf: Uint8Array;
      if (raw instanceof ArrayBuffer) {
        buf = new Uint8Array(raw);
      } else if (typeof raw === 'string') {
        buf = base64UrlToBytes(raw);
      } else {
        return;
      }
      if (buf.length < 12 + 16) return;
      const nonce = buf.slice(0, 12);
      const ct = buf.slice(12);
      const ptBuf = await crypto.subtle.decrypt(
        { name: 'AES-GCM', iv: toArrayBuffer(nonce) },
        this.s2cKey,
        toArrayBuffer(ct),
      );
      const text = new TextDecoder().decode(ptBuf);
      const frame = JSON.parse(text) as Record<string, unknown>;
      if (frame.t === 'hres' && typeof frame.id === 'string') {
        const waiter = this.pending.get(frame.id);
        if (waiter) {
          this.pending.delete(frame.id);
          const rawText = typeof frame.body === 'string' ? frame.body : JSON.stringify(frame.body ?? {});
          let parsed: unknown = rawText;
          try {
            parsed = JSON.parse(rawText);
          } catch {
            // keep text
          }
          waiter.resolve({
            status: Number(frame.status || 200),
            headers: (frame.headers as Record<string, string>) || {},
            body: parsed,
            rawText,
          });
        }
        return;
      }
      for (const fn of this.listeners) fn(frame);
    } catch {
      // drop corrupted/unauthenticated frame
    }
  }

  async sendFrame(frame: Record<string, unknown>): Promise<void> {
    const seq = this.sendSeq++;
    const nonce = buildNonce(seq);
    const plain = new TextEncoder().encode(JSON.stringify(frame));
    const ct = new Uint8Array(
      await crypto.subtle.encrypt({ name: 'AES-GCM', iv: toArrayBuffer(nonce) }, this.c2sKey, toArrayBuffer(plain)),
    );
    const packet = concatBytes(nonce, ct);
    this.ws.send(toArrayBuffer(packet));
  }

  async request(method: string, path: string, body?: unknown): Promise<RelayTunnelResponse> {
    const id = `r${++this.reqCounter}`;
    const payload: Record<string, unknown> = { t: 'hreq', id, method, path };
    if (body !== undefined) {
      payload.body = typeof body === 'string' ? body : JSON.stringify(body);
    }
    return new Promise<RelayTunnelResponse>((resolve, reject) => {
      const timer = window.setTimeout(() => {
        if (this.pending.delete(id)) reject(new Error('加密隧道请求超时'));
      }, 10000);
      this.pending.set(id, {
        resolve: (res) => {
          window.clearTimeout(timer);
          resolve(res);
        },
        reject: (err) => {
          window.clearTimeout(timer);
          reject(err);
        },
      });
      void this.sendFrame(payload).catch((err) => {
        window.clearTimeout(timer);
        this.pending.delete(id);
        reject(err instanceof Error ? err : new Error(String(err)));
      });
    });
  }

  close() {
    try {
      this.ws.close(1000, 'client_closed');
    } catch {
      // ignore
    }
  }
}

async function dialAndHandshake(
  wsUrl: string,
  connectCode: string,
  deviceId: string,
  deviceName: string,
  route: 'lan' | 'relay',
  timeoutMs: number,
): Promise<MobileRelaySession> {
  const kp = await crypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-256' }, true, ['deriveBits']);
  const epkI = new Uint8Array(await crypto.subtle.exportKey('raw', kp.publicKey));
  const nonceI = new Uint8Array(16);
  crypto.getRandomValues(nonceI);

  return new Promise<MobileRelaySession>((resolve, reject) => {
    let settled = false;
    const ws = new WebSocket(wsUrl);
    ws.binaryType = 'arraybuffer';
    const fail = (msg: string) => {
      if (settled) return;
      settled = true;
      window.clearTimeout(timer);
      try {
        ws.close();
      } catch {
        // ignore
      }
      reject(new Error(msg));
    };
    const timer = window.setTimeout(() => fail('连接桌面端超时'), timeoutMs);

    ws.onerror = () => fail('无法建立加密连接');
    ws.onopen = () => {
      ws.send(
        JSON.stringify({
          t: 'hi',
          v: 1,
          epk: bytesToBase64Url(epkI),
          n: bytesToBase64Url(nonceI),
          dev: deviceId,
          name: deviceName,
          route,
        }),
      );
    };

    ws.onmessage = async (ev) => {
      if (settled) return;
      try {
        const msg = JSON.parse(typeof ev.data === 'string' ? ev.data : new TextDecoder().decode(ev.data as ArrayBuffer)) as Record<string, string>;
        if (msg.t === 'err') {
          if (msg.code === 'pairing-replaced') {
            fail('桌面端已重置配对码，请重新扫码配对');
          } else if (msg.code === 'device_revoked') {
            fail('该设备已在桌面端被移除，请重新扫码授权');
          } else {
            fail(msg.message || '配对握手被拒绝');
          }
          return;
        }
        if (msg.t !== 'hi' || !msg.epk || !msg.n || !msg.cr) {
          fail('收到无效握手响应');
          return;
        }
        const epkR = base64UrlToBytes(msg.epk);
        const nonceR = base64UrlToBytes(msg.n);
        const peerKey = await crypto.subtle.importKey('raw', toArrayBuffer(epkR), { name: 'ECDH', namedCurve: 'P-256' }, false, []);
        const shared = new Uint8Array(await crypto.subtle.deriveBits({ name: 'ECDH', public: peerKey }, kp.privateKey, 256));

        const enc = new TextEncoder();
        const transcriptBuf = await crypto.subtle.digest(
          'SHA-256',
          toArrayBuffer(concatBytes(enc.encode(PROTOCOL_DOMAIN), epkI, epkR, nonceI, nonceR)),
        );
        const transcript = new Uint8Array(transcriptBuf);
        const salt = enc.encode(connectCode);

        const [c2sRaw, s2cRaw, expectedCr, ciRaw] = await Promise.all([
          hkdfSha256(shared, salt, concatBytes(enc.encode('c2s|'), transcript), 32),
          hkdfSha256(shared, salt, concatBytes(enc.encode('s2c|'), transcript), 32),
          hkdfSha256(shared, salt, concatBytes(enc.encode('confirm-r|'), transcript), 32),
          hkdfSha256(shared, salt, concatBytes(enc.encode('confirm-i|'), transcript), 32),
        ]);

        const gotCr = base64UrlToBytes(msg.cr);
        if (!constantTimeEqual(gotCr, expectedCr)) {
          fail('端到端密钥校验失败（配对码不匹配或连接被篡改）');
          return;
        }

        ws.send(JSON.stringify({ t: 'ok', ci: bytesToBase64Url(ciRaw) }));

        const [c2sKey, s2cKey] = await Promise.all([
          crypto.subtle.importKey('raw', toArrayBuffer(c2sRaw), { name: 'AES-GCM' }, false, ['encrypt']),
          crypto.subtle.importKey('raw', toArrayBuffer(s2cRaw), { name: 'AES-GCM' }, false, ['decrypt']),
        ]);

        settled = true;
        window.clearTimeout(timer);
        resolve(new MobileRelaySession(ws, c2sKey, s2cKey, route, wsUrl, msg.desktopId || 'desktop'));
      } catch (err) {
        fail(err instanceof Error ? err.message : 'E2E 握手异常');
      }
    };
  });
}

/**
 * Connects to desktop Nisoo using LAN-first priority and automatic E2E relay fallback.
 */
export async function connectMobileRelayE2E(
  link: ParsedPairingLink,
  opts?: { deviceName?: string },
): Promise<MobileRelaySession> {
  const deviceId = getOrCreateMobileDeviceId();
  const deviceName = opts?.deviceName || (typeof navigator !== 'undefined' && /iPhone|iPad|Android/i.test(navigator.userAgent) ? '手机端 Nisoo' : '远程浏览器端');
  const attempts: Array<{ url: string; route: 'lan' | 'relay'; timeoutMs: number }> = [];

  if (link.lanUrl) {
    const base = toWebSocketBase(link.lanUrl);
    attempts.push({ url: `${base}/ws/mobile-relay/e2e`, route: 'lan', timeoutMs: 2200 });
  }
  if (link.relayUrl && link.relayUrl !== link.lanUrl) {
    const base = toWebSocketBase(link.relayUrl);
    const token = await deriveRelayRoutingToken(link.connectCode);
    const isDirectNisoo = /127\.0\.0\.1|localhost|^ws:\/\/(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(base);
    attempts.push({
      url: isDirectNisoo ? `${base}/ws/mobile-relay/e2e` : `${base}/c/${encodeURIComponent(token)}/__nisoo_e2e__`,
      route: isDirectNisoo ? 'lan' : 'relay',
      timeoutMs: 6500,
    });
  }

  let lastErr: Error | null = null;
  for (const attempt of attempts) {
    try {
      const session = await dialAndHandshake(
        attempt.url,
        link.connectCode,
        deviceId,
        deviceName,
        attempt.route,
        attempt.timeoutMs,
      );
      saveStoredMobilePairing({
        relayUrl: link.relayUrl,
        lanUrl: link.lanUrl,
        connectCode: link.connectCode,
        deviceId,
        deviceName,
        pairedAt: new Date().toISOString(),
      });
      return session;
    } catch (err) {
      lastErr = err instanceof Error ? err : new Error(String(err));
    }
  }
  throw lastErr || new Error('未能连上桌面端（局域网与中继均不可达）');
}
