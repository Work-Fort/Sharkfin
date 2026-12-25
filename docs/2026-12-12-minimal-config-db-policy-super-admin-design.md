# Minimal Bootstrap Config, DB-Managed Settings & Policy, and Protected `super_admin`

**Status:** Draft (Design Proposal)  
**Target:** Sharkfin `v0.30.x` (3 bounded slices, SQLite + Postgres parity)

---

## 1. Goals & Principles

1. **Minimal Static Bootstrap Configuration:** Static daemon flags/env/config files should hold only what is required to bind listeners, connect to storage, verify external identity providers, load TLS/mTLS roots, and bootstrap recovery access (`super_admin`).
2. **Dynamic Database-Managed Operations:** Operational settings, roles, and channel/group ACL policy should live in the database (SQLite and Postgres) and be inspectable, validatable, and editable live by `admin` and `super_admin` principals via API, CLI, and Web UI without editing files or restarting the daemon.
3. **Protected `super_admin` Tier Above `admin`:** Infrastructure automation needs `admin` authority to operate channels, settings, policies, and normal identities. A distinct, protected `super_admin` tier ensures the primary owner/operator cannot be demoted, locked out, stripped of permissions, or session-revoked by `admin` automation (intentionally or accidentally).
4. **Zero-Downtime Backwards Compatibility:** Existing `--policy-file` (`permissions.hujson`) and CLI flags continue working unchanged until explicitly migrated or overridden in DB.

---

## 2. Configuration Split (Static Bootstrap vs. Dynamic DB)

### Static Bootstrap Config (Flags / Env / File Only)

These values define process binding, cryptographic roots, database connectivity, and break-glass identity bootstrap, so they stay outside the database:

| Flag | Env Var | Purpose |
| :--- | :--- | :--- |
| `--daemon` | `SHARKFIN_DAEMON` | Primary HTTP bind address (e.g. `:16000`) |
| `--db` | `SHARKFIN_DB` | SQLite path or Postgres DSN |
| `--ui-dir` | `SHARKFIN_UI_DIR` | Optional built web UI directory override |
| `--oidc-*`, `--jwks-cache-file` | `SHARKFIN_OIDC_*`, `SHARKFIN_JWKS_CACHE_FILE` | IdP issuer, client ID/secret file, audiences, redirect URL, CA cert, JWKS cache path |
| `--passport-url` | `SHARKFIN_PASSPORT_URL` | Legacy Passport URL (optional) |
| `--mtls-*` | `SHARKFIN_MTLS_*` | Dedicated mTLS listener address, server cert/key, client CA, SAN suffix |
| `--alertmanager-webhook-secret-file` | `SHARKFIN_ALERTMANAGER_WEBHOOK_SECRET_FILE` | Bearer shared secret for Alertmanager webhook endpoint |
| `--bootstrap-super-admin` | `SHARKFIN_BOOTSTRAP_SUPER_ADMIN` | Comma-separated IdP `sub` UUIDs, `sub:<id>`, `mtls:<name>`, or verified usernames guaranteed `super_admin` |
| `--policy-file` | `SHARKFIN_POLICY_FILE` | Authoritative HuJSON policy file whenever set until explicit DB cutover |

### Dynamic DB Settings (`settings` Table)

Managed live at runtime via `/api/v1/admin/settings` and WS/MCP/CLI admin tools. Startup flags remain fallback defaults when a DB key is unset:

| Setting Key | Fallback Flag | Semantics |
| :--- | :--- | :--- |
| `auto_join_channels` | Default `general:all` | Comma-separated `channel[:all\|mentions\|none]` specs auto-joined for provisioned callers (existing) |
| `webhook_url` | `--webhook-url` | Legacy global webhook target URL (existing) |
| `session_ttl` | `--session-ttl` | Duration (e.g. `720h`) applied to newly minted `sf_sess_` sessions |
| `presence_timeout` | `--presence-timeout` | Presence/WS pong inactivity window (used dynamically for newly evaluated timers/connections) |
| `alertmanager_channel` | `--alertmanager-channel` | Target channel name for Alertmanager webhook alerts (`POST /api/v1/webhooks/alertmanager`) |

---

## 3. Protected `super_admin` Role & Invariants

### Role Model (`018_super_admin.sql`)

Add a built-in role `super_admin` (`built_in = true`) alongside `admin`, `user`, `agent`, and `bot` in both SQLite and Postgres:

- Grants every permission present in `permissions` (and automatically includes any newly added permissions via migration or seed).
- Resolves ahead of `admin` in `Policy.ResolvedRole` whenever an identity is in `group:super_admin` or listed in `--bootstrap-super-admin`.
- Implicitly bypasses channel-level ACL restrictions for `read`, `write`, and `manage` (`*`) in `CanChannelAccess` so a malformed policy cannot lock out a `super_admin`.

### Bootstrap Guarantee

`--bootstrap-super-admin` (`SHARKFIN_BOOTSTRAP_SUPER_ADMIN`) accepts a comma-separated allowlist with explicit subject/username safety:

- **Immutable Subject Entries (recommended):** Bare UUIDs (matched case-insensitively), `sub:<id>`, and `mtls:<name>` match **only** the immutable external identity (`AuthID` / OIDC `sub` / mTLS SAN/CN identity), never mutable usernames — preventing account-name spoofing.
- **Bare Username Entries:** Non-UUID bare names match `username` for local/static auth setups; when OIDC is enabled, startup emits an advisory warning encouraging immutable IdP `sub` UUIDs instead.

Whenever a matching identity authenticates or is provisioned via OIDC, `sfk_` API keys, sessions, or mTLS:

- Its DB role is promoted to `super_admin` if not already `super_admin`.
- Existing DB identities already holding `super_admin` are never downgraded during OIDC or policy group sync.

### Backend Protection Invariants

Enforced consistently across REST, WebSocket, MCP, and `sharkfin admin` where applicable (returning `403 Forbidden` on authorization violations and `400 Bad Request` on invalid state transitions):

1. **No Demotion / Modification of `super_admin` by `admin`:**
   - A caller with role `admin` CANNOT invoke `SetUserRole`, `SetUserType`, or session-revocation APIs targeting any identity whose current role is `super_admin`, and CANNOT assign `role = super_admin` to any identity (escalation prevention).
2. **Role Definition Immutability:**
   - Neither `admin` nor `super_admin` may delete the `super_admin` role or revoke any permission from `super_admin`.
3. **Last-Owner & Bootstrap Protection:**
   - Even a `super_admin` cannot demote an identity listed in `--bootstrap-super-admin` via runtime APIs, nor demote the final remaining `super_admin` identity in the database.
4. **Policy Mutation Guard:**
   - In DB-managed policy updates (`PUT /api/v1/admin/policy`), an `admin` cannot edit `groups.super_admin` or `groups.admin`.
5. **Provisioning Lock:**
   - `provisionCaller` only syncs `admin`/`agent`/`user` roles downward when the caller's current stored role is NOT `super_admin`.

---

## 4. DB-Managed Policy Store & `--policy-file` Coexistence

### Schema (`019_policy_store.sql`)

Store policy revisions durably with an audit trail in both SQLite and Postgres:

```sql
CREATE TABLE IF NOT EXISTS policy_revisions (
    version     INTEGER PRIMARY KEY, -- SERIAL / AUTOINCREMENT depending on dialect
    policy_json TEXT NOT NULL,
    updated_by  TEXT NOT NULL,       -- identity username or 'bootstrap'
    note        TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
```

### Runtime Evaluation (`PolicyProvider`)

Introduce a small interface/provider shared across HTTP/WS/MCP/Hub/Notification handlers:

- `Current() *policy.Policy` returns an immutable pointer to the active parsed policy (swapped atomically on reload or DB update — zero per-request DB queries).
- **Precedence & Zero-Downtime Coexistence (Deterministic Authoritative Mode):**
  1. When `--policy-file` is configured, it remains **strictly authoritative** (including `fsnotify` + `SIGHUP` hot-reloading) across restarts so multi-service deployments sharing one `permissions.hujson` never hit silent split-brain.
  2. Operators switch to DB-managed policy via explicit cutover: call `POST /api/v1/admin/policy/import` to snapshot the current policy into `policy_revisions` (`version = 1`), then omit `--policy-file` (or flip explicit cutover mode) on rollout.
  3. When `--policy-file` is unset and `policy_revisions` contains a row, the latest DB revision is active in memory and updates atomically on `PUT /api/v1/admin/policy` without restarts.

### Admin APIs & CLI

All policy-management routes require `manage_roles` (or a dedicated `manage_policy` permission granted to `admin` and `super_admin`), plus the `super_admin` protection guards above:

- `GET /api/v1/admin/policy` — returns `{ source: "db" | "file" | "none", version, policy_raw, policy, updated_by, created_at }`.
- `POST /api/v1/admin/policy/validate` — parses HuJSON and runs optional `tests` suite (`policy.RunTests`) without persisting.
- `PUT /api/v1/admin/policy` — validates, enforces `groups.super_admin` and `groups.admin` immutability for non-`super_admin` callers, stores a new revision row, and atomically swaps `PolicyProvider.Current()`.
- `POST /api/v1/admin/policy/import` — imports the active `--policy-file` (or supplied HuJSON payload) into `policy_revisions` as the initial/next DB revision.
- `GET /api/v1/admin/policy/revisions` — lists historical revisions (`version`, `updated_by`, `note`, `created_at`).
- `sharkfin admin policy show|validate|set|import` CLI subcommands mirroring the REST endpoints.

---

## 5. Bounded Delivery Plan (3 Slices)

### Slice 1 — `super_admin` Role & Protection Invariants
- Migration `018_super_admin.sql` (SQLite + Postgres) adding `super_admin` built-in role.
- `--bootstrap-super-admin` / `SHARKFIN_BOOTSTRAP_SUPER_ADMIN` wiring in `cmd/daemon` and `pkg/daemon/identity_sync.go`.
- Enforce all `super_admin` protection checks across `SetUserRole`, `SetUserType`, `RevokePermission`, `DeleteRole`, session revocation, `provisionCaller`, and `CanChannelAccess`.
- Unit & integration coverage for SQLite, Postgres, REST, WS, MCP, and `cmd/admin`.

### Slice 2 — DB Policy Store & `--policy-file` Coexistence
- Migration `019_policy_store.sql` (SQLite + Postgres) adding `policy_revisions`.
- Atomic `PolicyProvider` unifying DB revisions and legacy `--policy-file` watcher (`SIGHUP` reloads DB or file appropriately).
- Admin policy REST endpoints (`/api/v1/admin/policy*`), `groups.super_admin` mutation guard, and CLI subcommands.
- Integration tests covering authoritative `--policy-file` fallback, explicit import cutover, live `PUT` policy swap, and rollback/revision listing.

### Slice 3 — Remaining Dynamic DB Settings & Admin UI
- Dynamic resolution for `session_ttl`, `presence_timeout`, and `alertmanager_channel` from DB `settings` with flag fallbacks.
- Admin UI tabs in Voidable `SettingsDialog` for editing DB settings, roles (`super_admin` read-only badge), and DB policy (with live HuJSON validation before save).
