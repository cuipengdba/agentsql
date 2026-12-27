# MCP hub integration with existing CAS sessions and per-service credentials

[Chinese](../mcp-hub.md) · [Row access](mcp-row-access.md) · [Direct CAS](mcp-cas-bridge.md) · [Gateway JWTs](mcp-delegation-jwt.md)

**v8.10.8 adds an optional CAS proof exchange and a Node.js backend example.** Sales staff and managers can sign in to the same business application and use one orders service. A salesperson sees their own orders. A manager sees orders in their assigned region. The backend verifies the employee, and the gateway evaluates current roles, tenant and table policies. This works with MySQL and PostgreSQL without creating a gateway account per CAS employee.

## 1. Choose an integration

| Existing deployment | Backend mode | Personal credential per query |
| --- | --- | --- |
| The backend verifies a CAS session and looks up groups. The service needs gateway-issued JWTs | `exchange` | Exchange a signed single-use proof for a gateway JWT lasting up to 60 seconds |
| Direct CAS bridge from v8.10.5 | `direct` | Application-signed assertion, up to 90 seconds at the gateway and 60 in the example |
| Gateway login with an ordinary Agent | `delegation` | Request a delegation JWT with the user's own session, up to 5 minutes |

All modes require an independent Agent Key held by the backend for that service. A CAS ticket, username or self-reported role alone cannot authorize an exchange. The reference backend supports only the read-only `query` tool. Integrate your session, directory and secret store and validate your own MCP hub, MOVO and CAS versions in staging.

### Check the current gateway mode (v8.11.0)

With both data source and policy management permissions, open **Agent Access Center → Effective access**, select a data source and click **Read snapshot**. **MCP identity checks** shows the `mode` to configure in the application backend. The card uses the current workspace ceiling even when previewing a proposed one. Read a new snapshot after switching data sources. Older gateways and the static demo omit this card.

| Finding | Next step |
| --- | --- |
| User identity mode unavailable | Check the console, human credential requirement and gateway JWT settings. Requiring human credentials affects other MCP clients on this gateway. |
| CAS binding or exchange path blocked | Match the dedicated Agent, tenant and data source. The example appends `/api/v1/auth/cas-exchange` to the gateway HTTPS origin. Confirm the host and port on the application side. |
| Column grant or row scope blocked | Under Policies, check the row rule, output columns and filter reference columns on the same table. For MySQL, also check the single-table setting and metadata account. Preview the role mappings in the batch migration tool. |
| No configuration blockers | Run the same query as two employees and a manager in staging and compare their results. Disable one test employee or revoke their role and check the denial record and the other users' results. |

The read-only snapshot checks the Agent, data source, human credential requirement, CAS binding, gateway JWT, column grant, row scope and exchange path. The check returns states only and omits private keys, tokens and personal data. It issues no credentials and contacts neither CAS nor the business database. Each request still enforces account status, authorization, row filtering and masking. No schema change is needed. Rolling back to v8.10.8 removes the card and new field while preserving query settings.

## 2. Configure an orders service

Back up the configuration. Follow the [row access guide](mcp-row-access.md) to bind the database, table and columns and configure a dedicated read-only Agent. Assign self scope to sales and a fixed region to managers. Follow the [key guide](mcp-delegation-jwt.md) to set an independent gateway RSA private key and application RSA public key. Merge the following into your configuration, replace every sample value and restart.

```yaml
server:
  console_enabled: true
mcp:
  delegation:
    require_human_token: true
    jwt:
      enabled: true
      issuer: https://gateway.example.org
      audience: https://gateway.example.org/mcp
      kid: gateway-01
      private_key_file: /run/secrets/agentsql-delegation.pem
  cas_bridge:
    enabled: true
    issuer: https://portal.example.org
    client_id: orders
    audience: https://gateway.example.org/mcp
    exchange_audience: https://gateway.example.org/api/v1/auth/cas-exchange
    kid: portal-01
    public_key_pem: |
      -----BEGIN PUBLIC KEY-----
      <application RSA public key>
      -----END PUBLIC KEY-----
    tenant_id: company
    agent_id: orders-reader
    datasource_id: orders-db
    group_role_map:
      sales: [field-sales]
      east: [east-manager]
```

- Set both `audience` values to the same HTTPS resource identifier. Set `exchange_audience` separately to the public exchange endpoint. This dedicated Agent then requires a gateway-issued CAS JWT. Test in isolation before switching both ends together. For rollback stop traffic, restore both configurations, restart and verify direct access.
- From v8.14.0, one gateway can use `mcp.cas_bridges` for 1 to 128 applications. Give each a dedicated read-only Agent and verification key. Single-application deployments can keep `mcp.cas_bridge`. Use only one format. [Configure two applications and plan rollback](mcp-cas-bridge.md). Replicas need the same transactional metadata store, signing configuration and gateway secret, with synchronized clocks. Separate SQLite replicas cannot guarantee single use across replicas.
- Enabling `require_human_token` affects other ordinary HTTP MCP clients on the deployment. Use HTTPS, forward the required headers unchanged and disable sensitive header and response logging. Private keys stay with their issuer. Use public keys only for verification. Treat all tokens as sensitive.

## 3. Bind services in your backend

Use Node.js 24. Keep the [example adapter](../../examples/mcp/hub.mjs) and [signing helper](../../examples/mcp/cas-bridge.mjs) on the server. Implement the four callbacks in your application. Only an authorized session may select a service by name. Administrators configure the address, tenant, Agent and secret reference.

```js
import { createHub } from './examples/mcp/hub.mjs';

const orders = {
  name: 'orders', mode: 'exchange', enabled: true, scope: 'query',
  origin: 'https://gateway.example.org', gatewayIssuer: 'https://gateway.example.org',
  audience: 'https://gateway.example.org/mcp',
  issuer: 'https://portal.example.org', client_id: 'orders', kid: 'portal-01',
  tenant_id: 'company', agent_id: 'orders-reader', datasource_id: 'orders-db',
  secretRef: 'orders-credentials',
};
const query = createHub({
  services: [orders],
  resolveSession: loadCurrentEmployee,
  resolveSecrets: readServiceCredentials,
  isEnabled: checkServiceEnabled,
  audit: writeSafeEvent,
});
const rows = await query('orders', serverSession, 'SELECT order_id FROM orders LIMIT 10');
```

`loadCurrentEmployee(serverSession, profile)` verifies the session, service authorization and current groups on every call. Look up exactly one active employee by tenant and authenticated login. Throw on ambiguity. Replace the synthetic expiry below with the original session expiry in Unix seconds. Change `sessionVersion` when the session changes.

```json
{
  "active": true, "sub": "employee-001", "employee_id": "E101",
  "groups": ["sales"], "tenant_id": "company",
  "sessionExpiresAt": 1800000000, "sessionVersion": 7
}
```

- `readServiceCredentials(secretRef)` returns `{ agentKey, privateKey }` from your secret store. The application key is a Node.js RSA KeyObject. Ordinary delegation only needs the Agent Key plus the user's own gateway `accessToken` on the session record and gateway user ID in `sub`.
- `checkServiceEnabled(name)` returns the current service status. `writeSafeEvent(event)` records the service name, outcome and latency. Keep tokens, SQL and business data out of these logs. Give each service its own `name` and `secretRef`. Callers cannot supply a target URL, auth headers or keys.
- The adapter obtains fresh credentials for each query and checks identity before sending and before returning data. It stops if the service is disabled, the user signs out, employment details change or the directory is unavailable. The gateway checks local roles and policies on every request. Without the event integration in section 6, outstanding credentials may remain usable until expiry after CAS logout. Revoke the relevant gateway authorization for an emergency cutoff.

### Check a service list offline before rollout (v8.12.0)

From the repository root, run Node.js 24 against the [example covering all three modes](../../examples/mcp/hub.example.json). To test your own services, supply the same `services` array you pass to `createHub`. Use only a credential reference in `secretRef`. Keep Agent Keys, private keys, tokens and request headers out of the file.

```sh
node examples/mcp/check-hub.mjs < examples/mcp/hub.example.json
```

In PowerShell, use `Get-Content -Raw -Encoding UTF8 examples/mcp/hub.example.json | node examples/mcp/check-hub.mjs`. The tool reads standard input and prints a single line of JSON without configuration values.

| Exit code | Result | Next step |
| --- | --- | --- |
| `0` | `[{"index":0,"code":"ok"}]` | Compare with the identity checks in the console. Then test with accounts in two different roles. |
| `1` | For example, `[{"index":2,"code":"duplicate_secret_ref"}]` | Service 2 reuses a credential reference. Give it its own reference and service credentials, then check again. |
| `2` | Invalid input with `index` set to 0 | Supply a UTF-8 JSON array with 1 to 128 entries and a maximum size of 256 KiB. Remove duplicate fields and check encoding and syntax. |

- `duplicate_name` and `duplicate_secret_ref` flag repeated service names and credential references. Matching is case sensitive and includes disabled services. Entry numbers start at 1. Run the check again after each fix.
- Use a canonical HTTPS `origin` such as `https://gateway.example.org`, without a trailing slash, path or parameters. The `exchange` mode appends the fixed path `/api/v1/auth/cas-exchange`. Keep the MCP audience distinct from that endpoint. The `direct` mode can also use an agreed URN.
- `field` identifies an unsupported property. When upgrading, store custom metadata separately and only pass the supported fields to the adapter. For `binding`, check the tenant, Agent and data source IDs. Compare any other field errors with the example for your mode.

The [offline checker](../../examples/mcp/check-hub.mjs) and the adapter share configuration rules. The checker uses no network and never resolves credential references or looks up employees. Verify the proxy, credentials, actual row scope and revocation before rollout. Keep a copy of the old adapter and configuration so you can restore them together.

## 4. Inspect requests and troubleshoot

```text
POST /api/v1/auth/cas-exchange
Authorization: Bearer <agent-key>
X-AgentSQL-Exchange-Assertion: Bearer <app-proof>

GET /api/v1/auth/delegation-jwks

POST /mcp/2026-07-28
Authorization: Bearer <agent-key>
X-AgentSQL-CAS-Assertion: Bearer <gateway-cas-jwt>
```

Exchange uses an empty body. Sign an `RS256` assertion with `typ=agentsql-cas-exchange+jwt` and the [direct bridge claims](mcp-cas-bridge.md) plus a random 16-byte lowercase hex `jti`. Set `aud` to the exchange endpoint. Limit the proof to 60 seconds and the original session expiry. The response supplies `token` with type `agentsql-cas-delegation+jwt` and `expires_at` in Unix seconds. The gateway also caps lifetime by proof and Agent expiry. A proof can be redeemed once. The resulting JWT can be used for its bound MCP service until expiry.

| Symptom | Check |
| --- | --- |
| `binding`, `disabled`, `credentials` | Fixed HTTPS origin, service state, secret reference |
| `directory`, `identity`, `changed`, 401 | Session, active employee, group mapping, Agent Key, duplicate proof, service binding |
| `audience`, `keys`, `signature`, `expiry` | Issuer, audience, public key rotation, clock synchronization and parent expiry |
| `denied`, 403 | Read-only Agent, datasource, column enrollment, row policy and conflicting roles |
| `issue`, `verify`, `query`, 503 | Audit, metadata database and connectivity. Check audit before repeating a query with an uncertain outcome |

Run the isolated examples from the repository root. Test self scope, regional access, tenant separation and revocation with two employees and a manager before deployment. The example rejects redirects, never retries a business query automatically and never falls back to an administrator.

```sh
node --test examples/mcp/cas-bridge.test.mjs examples/mcp/hub.test.mjs
```

### Locate the gateway audit for one call (v8.13.0)

Check `stage` and `outcome` in the event received by your backend's `audit(event)`. For example, if a sales employee runs the same order query twice, use these steps to distinguish the two requests.

1. Copy one event's `traceId`. In the gateway console, open Audit → More filters → MCP trace or call ID, then paste it and search. Use an account with audit viewing permission in the correct workspace. Clear other filters such as data source and action to include issuance records.
2. In exchange and delegation modes a trace links an issuance to subsequent queries using that credential. If several requests reuse a credential, search by `callId` to isolate one query. Direct CAS has no gateway issuance step. Each request gets a fresh ID used for both fields.
3. Compare application `issueMs`, `queryMs` and `totalMs` with gateway timings. Application `issueMs` spans the start of the call through credential preparation, including directory lookup, credential retrieval and verification. `queryMs` includes network and gateway processing as well as database execution.

The gateway generates IDs with prefix `mct_` and 32 lowercase hexadecimal characters. Preserve the `X-AgentSQL-Trace-ID` and `X-AgentSQL-Call-ID` response headers on your proxy. Request headers with those names do not control the audit record or authorization. The admin endpoint `GET /api/v1/audit?mcp_trace_id=<full-id>` accepts an exact ID and returns records in the current tenant.

IDs may be absent on older gateways, if a proxy drops headers, on early authentication failures or during network interruptions. A `traceMismatch` flag indicates malformed or inconsistent response IDs. Check the proxy and gateway logs. An ID alone cannot confirm successful execution. Never retry automatically. Keep application logs limited to the configured service name, stage, outcome, receipts and timings. Exclude credentials, personal information, SQL and result values. The gateway retains its existing successful query audit. No database migration is needed. Restoring an older gateway stops generating new IDs.

## 5. Rotate a CAS application's signing key (v8.15.0)

When several application servers sign orders requests, a period in which the gateway accepts both public keys lets you switch servers in batches. A plan affects one CAS application in direct or exchange mode. The Agent Key, gateway JWT signing keys and database row policies stay unchanged. Applications without a plan keep using their original public key.

### Step 1. Load the new public key on the gateway

1. Back up both configurations and synchronize the UTC clocks on all nodes. Generate an RSA key pair in the application backend (2048–4096 bits, exponent 65537). Store the private key in the backend's secret store. Verify the public key's source and fingerprint through a trusted channel.
2. Under `mcp.cas_bridge` in section 2, or inside the orders entry in `mcp.cas_bridges`, keep the original `kid` and `public_key_pem`. Add this block alongside them. Substitute the entire public key and your own schedule. Set a different `kid` for the new key within this application. Both public keys must be distinct from all keys used by other applications, including paused applications, and from the gateway's delegation signing and verification keys.

```yaml
key_rotation:
  next_kid: portal-02
  next_public_key_pem: |
    -----BEGIN PUBLIC KEY-----
    <new application RSA public key>
    -----END PUBLIC KEY-----
  accept_from: "2027-01-15T02:00:00Z"
  retire_at: "2027-01-16T02:00:00Z"
```

Supply all four fields. Use UTC timestamps with whole seconds and set `accept_from` strictly before `retire_at`. Upgrade all gateway replicas ahead of time. Restart each replica with the new configuration and confirm the original signature still works before switching application servers.

| Gateway time | Accepted application signatures | Console phase |
| --- | --- | --- |
| Before the start | Original key only | Scheduled |
| From the start until just before the deadline | Both keys | Both keys accepted |
| At and after the deadline | New key only | Original key retired |

### Step 2. Switch application servers in batches

Open **Agent Access Center → Effective access**, select the orders Agent and datasource, and click **Read snapshot**. Find **CAS application key rotation** under **MCP identity checks**. When the gateway accepts both keys, change `orders.kid` in section 3 to `portal-02` on one application server. At the same time, change `secretRef` to a reference that resolves to the same Agent Key and the new private key. Reload the service configuration. Each service signs with one private key at a time.

Run a read-only query as an authorized salesperson and confirm they still see only their own orders. Use `traceId` and `callId` from the application event to check the audit and the actual result. Then switch the remaining servers. Assertions signed by the new key must have an `iat` at or after the start. The deadline caps the validity of direct assertions signed with the original key and gateway tokens obtained with that key. Their original expiry times may be earlier.

**Reading the last verification times.** Each gateway replica records successful verifications locally since startup. A restart clears the observations. In exchange mode, the time reflects successful issuance. Subsequent queries using that token do not update it. If a key has no observations, check which replica received the request. After seeing a new-key observation, still confirm the switch on every application server and check query results.

### Step 3. Finish or roll back

- **Before the deadline**, if the original key remains trusted, restore the original `kid` and private key reference together in the application backend. Verify a query, restore the single-key configuration, and restart each gateway replica.
- **After the deadline**, promote the new key ID and public key to `kid` and `public_key_pem`. Remove the entire `key_rotation` block, restart and verify that only the new key works. Complete this step before downgrading to v8.14 to avoid restoring the retired key.
- **If a key is compromised**, suspend affected calls immediately. Remove the untrusted public key and verify the trusted configuration on every replica before resuming. Do not wait for the deadline.

## 6. Notify the gateway of sign-out and deactivation (v8.16.0)

An employee may sign in on a phone and a laptop. Signing out on the phone closes that login only. Disabling the employee in the application stops access on both devices. Both devices need a fresh login after reactivation. This option applies to direct CAS and CAS exchange. The application continues to own employees and groups without provisioning individual gateway logins.

### Configure the gateway and application

1. Connect all replicas to the same metadata primary and complete migrations. Replicas sharing PostgreSQL check state on that primary. Bind a dedicated read-only Agent and business datasource per application. Keep the previous configuration and schedule a maintenance window to avoid mixed enforcement during rollout.
2. Add this block inside the application in `mcp.cas_bridge` or `mcp.cas_bridges`. Give events a distinct audience. The example uses the gateway HTTPS endpoint.

~~~yaml
session_events:
  audience: https://gateway.example.org/api/v1/auth/cas-session-events
~~~

3. Set `"sessionEvents": true` in the corresponding service profile with `origin` set to `https://gateway.example.org`. The example derives the audience above. Run the profile check from section 3. Confirm login, logout and deactivation with a pilot application before rolling out.
4. Allocate a new `sid` per login and a new `event_id` per event on the server. Encode each as 16 random bytes in 32 lowercase hexadecimal characters. Never pass a CAS ticket, browser cookie or original session identifier. Persist a positive integer `account_epoch` per application and user, starting at 1. Increment on deactivation and reactivation. Share the counter across application instances.

### Send events from the application backend

Use a durable outbox. The worker loads immutable facts by event ID and service. Keep browser and model inputs out of event construction. The example sends one queued event. The application owns persistence, retries and alerts.

~~~js
import { createEventSender } from './examples/mcp/hub.mjs';

const send = createEventSender({
  services,
  resolveSecrets: readServiceCredentials,
  resolveEvent: (id, profile) => outbox.loadForService(id, profile.name),
});
const receipt = await send('orders', eventID);
~~~

Each record includes `event_id`, `action`, `sub`, `client_id`, `tenant_id`, `agent_id`, `datasource_id` and `account_epoch`. The following rules apply per event.

| Event | Application action |
| --- | --- |
| `login` | Include `sid` and `session_until`, the login expiry in Unix seconds up to 24 hours ahead. After confirmation, return the same `sid` and `account_epoch` from `resolveSession`. |
| `logout` | Stop local issuance first. Include the current login's `sid`. Other device logins remain active. |
| `disable` | Stop all logins for this employee in the application. Advance the account epoch and omit session fields. |
| `enable` | Advance the account epoch again and omit session fields. Submit a new login with a fresh `sid`. Closed sessions stay closed. |

The sender calls `POST /api/v1/auth/cas-session-events` with the Agent identity and a separately signed event header valid for up to 60 seconds. Store receipts and omit request headers from logs. If the response is lost, sign the same event ID and facts again. A `duplicate` indicates a repeated delivery. A `stale` result indicates an outdated event. Check current state before permitting access after a stale event or unconfirmed login. Retry and alert on unconfirmed deactivation. Revoke gateway access when urgent.

### Acceptance and recovery

Register two logins on replica A and query the same allowed table from B. After one logout, only the other login should succeed. Disable the account and confirm that both fail. After reactivation and a fresh login, only the new session should succeed. Disconnect the metadata database in an isolated test environment and check that issuance and results stop. Confirm the old sessions remain denied after recovery.

Gateway state changes when the event commits. Events still awaiting delivery have no effect. Data already returned cannot be recalled. Notify each application separately. To roll back, disable the affected Agent, reconcile configuration across replicas and wait for old credentials to expire before considering reactivation. Preserve deactivation and logout records in metadata.

Before upgrading, back up the metadata database and configuration and test the restore. Automatic rollback of this migration requires empty session event tables. If records exist, retain the backup and have an administrator reconcile disabled accounts, closed sessions and event receipts before approving a recovery plan. Do not drop tables or restore a stale snapshot directly. After recovery, confirm that every replica rejects old sessions before allowing fresh logins.
