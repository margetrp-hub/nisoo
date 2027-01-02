// Nisoo Self-Hostable Blind E2E Relay (Cloudflare Workers + Durable Object)
// Zero-knowledge transport: routes strictly by sha256(routingToken) and forwards
// opaque P-256 / AES-256-GCM frames without ever seeing pairing keys or plaintext.

export class NisooRelayRoom {
  constructor(state) {
    this.state = state;
    this.desktop = null;
    this.clients = new Set();
  }

  async fetch(request) {
    const url = new URL(request.url);
    if (request.headers.get('Upgrade')?.toLowerCase() !== 'websocket') {
      return new Response('Upgrade Required', { status: 426 });
    }
    const pair = new WebSocketPair();
    const [client, server] = Object.values(pair);
    server.accept();

    if (url.pathname.startsWith('/agent')) {
      if (this.desktop) {
        try { this.desktop.close(1000, 'replaced'); } catch {}
      }
      this.desktop = server;
      server.addEventListener('message', (ev) => {
        for (const peer of this.clients) {
          try { peer.send(ev.data); } catch {}
        }
      });
      server.addEventListener('close', () => {
        if (this.desktop === server) this.desktop = null;
      });
    } else {
      this.clients.add(server);
      server.addEventListener('message', (ev) => {
        if (this.desktop) {
          try { this.desktop.send(ev.data); } catch {}
        }
      });
      server.addEventListener('close', () => this.clients.delete(server));
    }

    return new Response(null, { status: 101, webSocket: client });
  }
}

async function sha256Hex(input) {
  const buf = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(input));
  return Array.from(new Uint8Array(buf), (b) => b.toString(16).padStart(2, '0')).join('');
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === '/healthz') {
      return Response.json({ ok: true, service: 'nisoo-e2e-relay', zeroKnowledge: true });
    }
    if (url.pathname === '/agent') {
      const th = (url.searchParams.get('th') || '').trim().toLowerCase();
      if (!/^[0-9a-f]{64}$/.test(th)) return new Response('invalid token hash', { status: 400 });
      const room = env.NISOO_RELAY_ROOM.get(env.NISOO_RELAY_ROOM.idFromName(th));
      return room.fetch(request);
    }
    const match = url.pathname.match(/^\/c\/([A-Za-z0-9_-]{16,64})\/__nisoo_e2e__$/);
    if (match) {
      const th = await sha256Hex(match[1]);
      const room = env.NISOO_RELAY_ROOM.get(env.NISOO_RELAY_ROOM.idFromName(th));
      return room.fetch(request);
    }
    return new Response('Not Found', { status: 404 });
  },
};
