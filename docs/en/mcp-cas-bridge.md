# Carry a signed-in CAS user into an MCP request

[Chinese](../mcp-cas-bridge.md) · [Row filters and bulk migration](mcp-row-access.md)

**v8.10.5 integration, off by default.** Use this when the application backend already validates CAS sessions and can look up job assignments and employee codes. It attaches a short-lived signed assertion to each MCP request. The gateway verifies the assertion and applies its role and row policies. This dedicated route requires neither individual gateway or Q&A accounts nor CAS passwords.

## We already use CAS. Which accounts do we maintain?

Suppose an employee signs in to the AI app as `wang01`. Both systems know this name. The backend gets `wang01` from a valid CAS session and resolves it to one active employee, `E101`, with the `sales` assignment. The backend signs an assertion for this MCP request. The gateway maps `sales` to a local role that can see orders belonging to `E101` in the configured tenant. Another salesperson can query the same table through the same app and see only their own orders.

| Existing integration | What to do |
| --- | --- |
| CAS supplies trusted employee codes and job assignments | Check the attribute source, freshness and current employment status. Sign only the assignments allowed for this app. |
| CAS returns only a login name | Resolve the session name and tenant in the business directory to an active employee code, immutable subject and assignments. Stop if there are zero or multiple matches. |
| The MCP client supports only static headers | Route requests through an application backend that can read the current session. Never share one employee's assertion across users. |

This path needs no personal delegation token from the gateway. The backend holds the application credentials and signs each request. Administrators maintain mappings from assignments to data scopes. Signed claims are readable, so use HTTPS. MCP-only deployments can leave standalone Q&A and its user synchronization disabled.

## Responsibilities and limits

- **Application backend.** Validate CAS login, check the live session and look up current business assignments. A CAS ticket is bound to its service and is valid for one validation attempt. Never forward a consumed ticket, cookies or client-supplied identity and roles. [CAS specification 3.1.1](https://apereo.github.io/cas/7.3.x/protocol/CAS-Protocol-Specification.html)
- **Administrator.** Bind a trusted application, a dedicated read-only Agent, a single data source, one protected table, exactly one table and one column grant and trusted groups mapped to gateway roles. Each role must have exactly `query.execute`. Missing query access, administrative permissions, unknown groups or conflicting scopes deny access.
- **Gateway.** Verify application signature, Agent key, tenant and data source before checking live roles. Users are never merged by name or signed into the console. Audit records use a stable subject digest scoped to the identity domain. If the application gets only a login name, resolve it server-side to a trusted employee code and job assignment. Use an immutable employee ID as `sub` if names can be reassigned.

## 1. Configure the gateway

Configure a [governed MySQL or PostgreSQL table](mcp-row-access.md) and enroll its columns in isolation. Enable the console and human delegation. The latter affects ordinary HTTP MCP across the deployment. Check other clients first. Provision a dedicated RSA signing key for the application in a key manager. Only the public key goes to the gateway. Substitute all values and real role IDs below, keep existing settings and check after restarting.

```yaml
mcp:
  delegation:
    require_human_token: true
  cas_bridge:
    enabled: true
    issuer: https://portal.example.org
    client_id: portal
    audience: urn:agentsql:orders
    kid: key-2026-01
    public_key_pem: |
      -----BEGIN PUBLIC KEY-----
      <base64-encoded public key>
      -----END PUBLIC KEY-----
    tenant_id: tenant_default
    agent_id: orders_reader
    datasource_id: sales_database
    group_role_map:
      sales: [sales_role_id]
      east: [east_manager_role_id]
```

`issuer` identifies the signing backend. Use a PEM SubjectPublicKeyInfo public key with RSA 2048 to 4096 bits and exponent 65537. Keep the private key on the backend and away from the browser, sample configuration, logs and models. The CAS server does not need to support OIDC. Avoid repurposing a live shared Agent.

## Connect two CAS applications to one gateway (v8.14.0)

Employee `E101` uses a sales portal and an operations system. Both call the employee’s group `staff`. Sales should show the employee’s own orders, while operations should show orders for the eastern region. The gateway selects the application by the authenticated Agent before verifying the employee assertion and group mapping. Two Agents can apply different row policies to the same table.

**Set up roles and table permissions first.** Follow the role configuration steps below. Give sales a self scope and operations a fixed eastern region. Create a dedicated read-only Agent for each application, bind its data source and configure table and column access. Each backend keeps its own Agent key and signing private key. The gateway receives the corresponding public key. Back up the current settings.

**Choose one configuration format.** Existing single-application deployments can keep `mcp.cas_bridge`. To migrate, copy its entire configuration to the first entry under `mcp.cas_bridges`, remove the old field and add the second entry. The list accepts 1 to 128 complete entries. This example shows two direct applications. Replace the sample keys and identifiers, including role IDs, and keep other gateway settings.

```yaml
mcp:
  delegation:
    require_human_token: true
  cas_bridges:
    - enabled: true
      issuer: https://portal.example.org
      client_id: sales
      audience: urn:agentsql:orders
      kid: sales-01
      public_key_pem: |
        -----BEGIN PUBLIC KEY-----
        <sales application public key in base64>
        -----END PUBLIC KEY-----
      tenant_id: tenant_default
      agent_id: sales_reader
      datasource_id: sales_database
      group_role_map:
        staff: [sales_self_role_id]
    - enabled: true
      issuer: https://portal.example.org
      client_id: operations
      audience: urn:agentsql:orders
      kid: operations-01
      public_key_pem: |
        -----BEGIN PUBLIC KEY-----
        <operations application public key in base64>
        -----END PUBLIC KEY-----
      tenant_id: tenant_default
      agent_id: operations_reader
      datasource_id: sales_database
      group_role_map:
        staff: [operations_east_role_id]
```

Each entry needs its own Agent and application public key. The combination of `tenant_id`, `issuer` and `client_id` must also be unique. Duplicate bindings prevent startup. These two applications share the issuer, audience and data source but use distinct client IDs, Agents and public keys.

If one application needs exchange, enable the gateway JWT as described in the [MCP hub guide](mcp-hub.md). Set a separate HTTPS `exchange_audience` for that entry, match its `audience` to `mcp.delegation.jwt.audience` and switch that backend to exchange mode. Leave `exchange_audience` unset on direct entries.

**Validation and rollback**

1. Restart the gateway and read the effective access snapshot for each Agent and data source. Prepare test orders owned by the employee, other employees in the same region and employees outside it. Run one query from both applications and compare the visible orders.
2. To pause one application, set its list entry to `enabled: false`, retain all other settings and restart. Check that this application is denied and the other retains its scope. A disabled entry reserves the Agent and blocks ordinary delegation. To restore it, set `enabled: true`, restart and check again.
3. Before rolling back to a single-application version, stop traffic from the application being removed and revoke its dedicated Agent key and grants. Confirm denial, restore the previous single-application configuration and version, restart and verify the remaining application's scope.

## 2. Configure roles only

In Policies select the target table. Set tenant column `tenant_code`, fixed tenant value `ACME` and owner column `owner_id`. Leave the users list empty. The first role in this CSV filters by the verified employee code and the second uses a fixed East region. Substitute gateway role IDs. Check each group before applying. `EMPLOYEE_ID` in the preview stands for a real code. Verify access with actual user sessions.

```csv
type,id,scope,column,value,restrict
role,sales_role_id,self,,,
role,east_manager_role_id,fixed,region,EAST,
```

## 3. Send backend requests

The [Node.js backend example](../../examples/mcp/cas-bridge.mjs) takes trusted configuration, a private key object, the Agent key and a server function that resolves a current employee. Read only the authenticated session and approved business groups on each request. Use HTTPS with `/mcp` or `/mcp/2026-07-28` and the two headers below in addition to the usual protocol headers. Do not mix delegation credentials, OAuth or SQLBot bindings.

```http
Authorization: Bearer <agent-key>
X-AgentSQL-CAS-Assertion: Bearer <signed-application-assertion>
```

The RS256 JWT header contains exactly `alg=RS256`, `typ=JWT` and `kid`. The payload contains exactly `iss`, `aud` (a string), `client_id`, `tenant_id`, `agent_id`, `datasource_id`, `sub`, `employee_id`, `groups`, `iat`, `nbf` and `exp`. Use whole Unix seconds with `iat ≤ nbf ≤ now < exp` and a lifetime of at most 90 seconds. Employee codes contain 1 to 64 ASCII letters, digits, underscores or hyphens. Preserve leading zeros. Subject and group names also accept dots, colons and @, up to 128 characters. Send 1 to 32 groups. Keep credentials out of URLs, tools and chat.

## 4. Test and disconnect

1. Have two salespeople and a manager call `query` with only `datasource_id` and `sql`. Verify self, region and tenant isolation, then missing credentials, changed employee codes, unknown and conflicting groups, absent filters and revoked roles. Reinitialize MCP sessions when identity or permissions change.
2. Protect assertions as reusable credentials until expiry. Stop issuing immediately on logout or directory disablement. The gateway receives no CAS logout notifications. An existing assertion may remain valid for up to 90 seconds. Disable the dedicated Agent or revoke the gateway grant for immediate blocking.
3. Plain username headers, raw CAS tickets, writes, stdio and approval execution are excluded. Before disabling the feature revoke the dedicated credentials and grants, then verify old connections are blocked. Test with the actual CAS deployment, proxies and directory.
