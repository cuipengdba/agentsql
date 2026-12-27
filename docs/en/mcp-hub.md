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
- The adapter obtains fresh credentials for each query and checks identity before sending and before returning data. It stops if the service is disabled, the user signs out, employment details change or the directory is unavailable. The gateway checks local roles and policies on every request. It does not subscribe to CAS logout events, so outstanding credentials can remain usable until expiry. Revoke the relevant gateway authorization for an emergency cutoff.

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
