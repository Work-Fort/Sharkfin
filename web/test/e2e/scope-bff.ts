// Scope's BFF as a server of its own, in front of the daemon. Requests answered through page.route() don't show
// whether the browser sent its cookies, so a test of the session cookie needs a real server to receive them.
import { createServer, request, type IncomingMessage } from 'http';
import { connect, type AddressInfo } from 'net';
import { BFF } from './scope-host';

export const SESSION_COOKIE = { name: 'scope_session', value: 'signed-in' };

export interface ScopeBff {
  addr: string;
  /** The status of each answer to a request for a file, in order. */
  mediaStatuses: number[];
  close(): Promise<void>;
}

const signedIn = (req: IncomingMessage) =>
  (req.headers.cookie ?? '').split(/;\s*/).includes(`${SESSION_COOKIE.name}=${SESSION_COOKIE.value}`);

/** Forwards everything to the daemon, but files under the fort's prefix only with the session cookie: else 401. */
export async function startScopeBff(daemonAddr: string): Promise<ScopeBff> {
  const [host, port] = daemonAddr.split(':') as [string, string];
  const mediaStatuses: number[] = [];
  const server = createServer((req, res) => {
    const path = req.url!.startsWith(`${BFF}/`) ? req.url!.slice(BFF.length) : req.url!;
    const media = req.url!.startsWith(`${BFF}/media/`);
    if (media && !signedIn(req)) {
      mediaStatuses.push(401);
      res.writeHead(401).end();
      return;
    }
    const upstream = request({ host, port, path, method: req.method, headers: req.headers }, (answer) => {
      if (media) mediaStatuses.push(answer.statusCode!);
      res.writeHead(answer.statusCode!, answer.headers);
      answer.pipe(res);
    });
    upstream.on('error', () => res.destroy());
    req.pipe(upstream);
  });
  // The WebSocket: its handshake as it came, then the bytes both ways.
  server.on('upgrade', (req, socket, head) => {
    const upstream = connect(Number(port), host, () => {
      const headers: string[] = [];
      for (let i = 0; i < req.rawHeaders.length; i += 2) headers.push(`${req.rawHeaders[i]}: ${req.rawHeaders[i + 1]}`);
      upstream.write(`${req.method} ${req.url} HTTP/1.1\r\n${headers.join('\r\n')}\r\n\r\n`);
      upstream.write(head);
      upstream.pipe(socket).pipe(upstream);
    });
    upstream.on('error', () => socket.destroy());
    socket.on('error', () => upstream.destroy());
    socket.on('close', () => upstream.destroy());
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return {
    addr: `127.0.0.1:${(server.address() as AddressInfo).port}`,
    mediaStatuses,
    close: () =>
      new Promise((resolve) => {
        server.close(() => resolve());
        server.closeAllConnections();
      }),
  };
}
