# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: question.spec.ts >> in the Scope mount: the card loads and answers
- Location: web/test/e2e/question.spec.ts:438:1

# Error details

```
Error: expect(locator).toBeVisible() failed

Locator: locator('void-compose-input')
Expected: visible
Timeout: 5000ms
Error: element(s) not found

Call log:
  - Expect "toBeVisible" locator('void-compose-input') with timeout 5000ms
  - waiting for locator('void-compose-input')

```

```yaml
- complementary
- main
```

# Test source

```ts
  91  |     #app { display: grid; grid-template-columns: 240px minmax(0, 1fr); }
  92  |     #sidebar { overflow: auto; border-right: 1px solid var(--void-color-border); }
  93  |     main { display: flex; flex-direction: column; min-height: 0; }
  94  |     @media (max-width: 640px) {
  95  |       #app { grid-template-columns: minmax(0, 1fr); }
  96  |       #sidebar { position: fixed; inset: 0 auto 0 0; width: 280px; transform: translateX(-100%); }
  97  |     }
  98  |   </style>
  99  | </head>
  100 | <body>
  101 |   <div id="app"><aside id="sidebar"></aside><main><div id="chat" style="display:contents"></div></main></div>
  102 |   <script type="module">
  103 |     // Scope's BFF proxies ${BFF}/ws to the daemon's /ws.
  104 |     const NativeWebSocket = window.WebSocket;
  105 |     window.WebSocket = class extends NativeWebSocket {
  106 |       constructor(url, protocols) {
  107 |         const rewritten = String(url).replace('${BFF}/ws', '/ws');
  108 |         // WebKit rejects an explicit undefined protocols argument.
  109 |         if (protocols !== undefined) super(rewritten, protocols);
  110 |         else super(rewritten);
  111 |       }
  112 |     };
  113 |     ${muted ? "// Scope's mute toggle or quiet hours.\n    window.__WORKFORT_NOTIFICATIONS_MUTED__ = true;\n    document.documentElement.dataset.notificationsMuted = 'true';" : ''}
  114 |     // Scope shares @workfort/auth but never calls init(), so getUser() is null.
  115 |     const auth = {
  116 |       getAuthClient: () => ({
  117 |         getUser: () => null, getSession: () => null, isAuthenticated: false,
  118 |         on() {}, off() {}, init: async () => {}, refresh: async () => {}, logout: async () => {},
  119 |       }),
  120 |     };
  121 |     ${old ? "await import('/host-assets/voidable.js');" : ''}
  122 |     await import('${BFF}/ui/${voidableChunk()}');
  123 |     const container = await import('${BFF}/ui/remoteEntry.js');
  124 |     await container.init({
  125 |       '@workfort/auth': {
  126 |         '0.1.1': {
  127 |           version: '0.1.1', from: 'scope', loaded: true, scope: ['default'],
  128 |           get: () => Promise.resolve(() => auth),
  129 |           shareConfig: { singleton: true, requiredVersion: '^0.1.1' },
  130 |         },
  131 |       },
  132 |     });
  133 |     const remote = (await container.get('./index'))();
  134 |     window.__sharkfinRemote = remote;
  135 |     remote.mount(document.getElementById('chat'), { connected: true, route: '/chat' });
  136 |     remote.mountSidebar(document.getElementById('sidebar'));
  137 |   </script>
  138 | </body>
  139 | </html>`;
  140 | }
  141 | 
  142 | export interface HostOptions {
  143 |   /** Who is signed in; alice by default. */
  144 |   token?: string;
  145 |   channel?: string;
  146 |   /** A message in the channel to open, as a deep link in the page URL (`&seq=`). */
  147 |   seq?: number;
  148 |   /** A host whose Voidable is older than void-image, void-player and void-file-chip: its theme has no rules for them. */
  149 |   oldTheme?: boolean;
  150 |   /** A host that registers Voidable 0.28's elements and theme first, like a Scope that hasn't upgraded yet. */
  151 |   oldVoidable?: boolean;
  152 |   /** A Scope with notifications muted: sets window.__WORKFORT_NOTIFICATIONS_MUTED__ before mounting. */
  153 |   notificationsMuted?: boolean;
  154 | }
  155 | 
  156 | /** Opens a channel in the host page, as alice in the lounge unless told otherwise. Returns the page's errors, which keep coming in. */
  157 | export async function openScopeHost(page: Page, options: HostOptions = {}): Promise<string[]> {
  158 |   const { daemonAddr, aliceToken } = getConfig();
  159 |   const { token = aliceToken, channel = 'lounge', seq, oldTheme = false, oldVoidable = false, notificationsMuted = false } = options;
  160 |   const origin = `http://${daemonAddr}`;
  161 |   const errors: string[] = [];
  162 |   page.on('pageerror', (err) => errors.push(err.message));
  163 | 
  164 |   await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  165 |   await page.route(`${origin}/host-assets/*.css`, (route) => {
  166 |     const name = new URL(route.request().url()).pathname.endsWith('aurora.css') ? 'themes/aurora.css' : 'void.css';
  167 |     const dir = oldVoidable ? OLD_THEME_DIR : THEME_DIR;
  168 |     const css = readFileSync(join(dir, name), 'utf-8');
  169 |     const body = oldTheme ? css.replace(/(?<!--)void-(image|player|file-chip)\b/g, 'not-yet-$1') : css;
  170 |     return route.fulfill({ contentType: 'text/css', body });
  171 |   });
  172 |   if (oldVoidable) {
  173 |     const bundle = await oldVoidableBundle();
  174 |     await page.route(`${origin}/host-assets/voidable.js`, (route) =>
  175 |       route.fulfill({ contentType: 'text/javascript', body: bundle }),
  176 |     );
  177 |   }
  178 |   // Scope's BFF: strip the fort prefix and forward to the daemon.
  179 |   await page.route(`${origin}${BFF}/**`, async (route) => {
  180 |     const url = new URL(route.request().url());
  181 |     url.pathname = url.pathname.slice(BFF.length);
  182 |     const response = await route.fetch({ url: url.toString() });
  183 |     await route.fulfill({ response });
  184 |   });
  185 |   await page.route(`${origin}/forts/${FORT}/chat**`, (route) =>
  186 |     route.fulfill({ contentType: 'text/html', body: hostHtml(oldVoidable, notificationsMuted) }),
  187 |   );
  188 | 
  189 |   await page.goto(`${origin}/forts/${FORT}/chat?channel=${channel}${seq != null ? `&seq=${seq}` : ''}`);
  190 |   if (channel === 'lounge') await expect(page.getByText('Welcome', { exact: false }).first()).toBeVisible();
> 191 |   else await expect(page.locator('void-compose-input')).toBeVisible();
      |                                                         ^ Error: expect(locator).toBeVisible() failed
  192 |   return errors;
  193 | }
  194 | 
```