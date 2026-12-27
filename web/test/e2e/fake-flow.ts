// A fake of Flow's holds API (workfort.flow.v1 as ProtoJSON), for agent-hold.spec.ts. Every change of a hold
// is sent to the daemon as a signed Standard Webhook, as Flow does. Specs drive it with POST /test/<action>.
import { createHmac, randomBytes, randomUUID } from 'crypto';
import { createServer, type IncomingMessage, type ServerResponse } from 'http';
import type { AddressInfo } from 'net';

interface FakeHold {
  hold_id: string;
  generation: number;
  target: { kind: string; id: string };
  state: string;
  updated_at: string;
  [field: string]: unknown;
}

/** Who a delegated request names by issuer and subject, as Flow would look them up. The setup's subjects are `<username>-id`. */
const person = (actor: { actor_issuer: string; actor_subject: string }) => ({
  username: actor.actor_subject.replace(/-id$/, ''),
  kind: 'user',
  subject: actor.actor_subject,
  issuer: actor.actor_issuer,
});

export async function startFakeFlow(webhookUrl: string) {
  const key = randomBytes(24);
  const holds = new Map<string, FakeHold>();
  const requests: Array<{ path: string; body: any }> = [];
  let failures = 0;

  async function notify(hold: FakeHold) {
    const at = new Date();
    const body = JSON.stringify({
      type: `hold.${hold.state}`,
      timestamp: at.toISOString(),
      data: { meta: { source: 'flow', subject: hold.hold_id }, hold, timestamp: at.toISOString() },
    });
    const id = `msg_${randomUUID()}`;
    const ts = String(Math.floor(at.getTime() / 1000));
    const signature = `v1,${createHmac('sha256', key).update(`${id}.${ts}.${body}`).digest('base64')}`;
    // Twice with one ID, as after a lost answer: the daemon must drop the second.
    for (let i = 0; i < 2; i++) {
      const res = await fetch(webhookUrl, {
        method: 'POST',
        headers: { 'webhook-id': id, 'webhook-timestamp': ts, 'webhook-signature': signature },
        body,
      });
      if (res.status !== 204) throw new Error(`hold event refused: ${res.status} ${await res.text()}`);
    }
  }

  async function handle(req: IncomingMessage, res: ServerResponse) {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    const body = raw ? JSON.parse(raw) : {};
    const url = new URL(req.url!, 'http://flow');
    const send = (status: number, value: unknown) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(value));
    };

    if (url.pathname === '/test/fail') {
      failures = body.times;
      return send(200, {});
    }
    if (url.pathname === '/test/requests') return send(200, requests);
    if (url.pathname === '/test/change') {
      // Merges fields into a target's hold; `silent` sends no event, as when it is still under way.
      const { target, silent, ...fields } = body;
      const hold = { ...holds.get(target)!, updated_at: new Date().toISOString(), ...fields };
      holds.set(target, hold);
      if (!silent) await notify(hold);
      return send(200, hold);
    }

    if (req.method === 'POST') requests.push({ path: url.pathname, body });
    if (failures > 0) {
      failures--;
      return send(500, { detail: 'hold request failed' });
    }
    const release = /^\/v1\/delegated\/holds\/([^/]+)\/release$/.exec(url.pathname);
    if (req.method === 'GET' && url.pathname === '/v1/holds') {
      const hold = holds.get(url.searchParams.get('target')!);
      return send(200, hold && hold.state !== 'released' ? { active: true, hold } : { active: false });
    }
    const one = /^\/v1\/holds\/([^/]+)$/.exec(url.pathname);
    if (req.method === 'GET' && one) {
      const hold = [...holds.values()].find((h) => h.hold_id === one[1]);
      return hold ? send(200, hold) : send(404, { detail: 'hold not found' });
    }
    if (req.method === 'POST' && url.pathname === '/v1/delegated/holds') {
      const target = `${body.target_kind}:${body.target_id}`;
      const last = holds.get(target);
      if (last && last.state !== 'released') return send(200, last);
      const now = new Date().toISOString();
      const hold: FakeHold = {
        hold_id: `hld_${randomUUID().slice(0, 8)}`,
        generation: (last?.generation ?? 0) + 1,
        target: { kind: body.target_kind, id: body.target_id },
        state: 'accepted',
        actor: person(body.actor),
        delegate: { username: 'sharkfin', kind: 'service' },
        reason: body.reason,
        created_at: now,
        updated_at: now,
        runner: { status: 'pending' },
        vm: { status: 'pending' },
        origin: 'flow',
      };
      holds.set(target, hold);
      send(201, hold);
      return notify(hold);
    }
    if (req.method === 'POST' && release) {
      const [target, hold] = [...holds].find(([, h]) => h.hold_id === release[1]) ?? [];
      if (!hold) return send(404, { detail: 'hold not found' });
      if (body.hold_id !== hold.hold_id) return send(400, { detail: 'hold_id differs from the path' });
      if (hold.generation !== body.generation) return send(409, { code: 'stale_generation', hold });
      const now = new Date().toISOString();
      const released = { ...hold, state: 'released', updated_at: now, released_at: now, released_by: person(body.actor) };
      holds.set(target!, released);
      send(200, released);
      return notify(released);
    }
    send(404, { detail: 'not found' });
  }

  const server = createServer((req, res) => {
    handle(req, res).catch((err) => {
      console.error('fake Flow:', err);
      if (!res.headersSent) res.writeHead(500);
      res.end();
    });
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    secret: `whsec_${key.toString('base64')}`,
    close: () => server.close(),
  };
}
