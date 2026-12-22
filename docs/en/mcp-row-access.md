# One MCP query shows sales reps their own orders and managers their region’s orders

[Static example in Chinese](https://agentsql.cn/guide/mcp-rows/) · [MCP integration](INTEGRATIONS.md) · [Roadmap](../../ROADMAP.en.md) · [Chinese](../mcp-row-access.md)

**AgentSQL v8.10.2 supports row filtering by user.** For supported single-table PostgreSQL queries, the application forwards verifiable user credentials. The gateway verifies the user’s identity and effective roles, then adds the configured row filters to the query. A client-supplied `X-Role: manager` header, a department name or a model-generated condition cannot grant access.

Users can share one read-only Agent for the same orders table. Administrators manage access centrally, so developers can use one query endpoint for all roles. The integration effort depends on whether your system can forward credentials for each user and whether your tables have reliable tenant, employee or region fields. If you only have a shared key, set up user authentication first.

## Start with an orders table

Suppose all four orders match the original query. In tenant T01, orders 101 and 102 belong to sales reps S001 and S002 in East China, respectively. Order 103 belongs to sales rep S003 in South China. Order 104 belongs to another tenant. The table shows the expected results of the same query using synthetic data.

| Current user | Additional restrictions applied by the gateway | Visible orders |
| --- | --- | --- |
| Alice, a sales rep | Tenant T01, employee S001 | 101 |
| East China manager | Tenant T01, region EAST | 101, 102 |
| Employee S001 with the East China role and a self-only restriction | Tenant T01, region EAST and employee S001 | 101 |
| User with no matching role or conflicting scopes | Request denied | No data returned |

```sql
SELECT order_id FROM public.orders
WHERE status = 'paid' OR status = 'shipped'
LIMIT 20;
```

The gateway preserves the grouping of the two status conditions, applies the tenant filter, any separate static filters and the user’s scope, then checks column permissions again. There is no need to send SQL in a request header or ask the model to write access control conditions.

## Step 1. Authenticate the current user

**Option 1. User delegation.** In a test environment, first check that all standard HTTP MCP clients can send both credentials. Enable `server.console_enabled` and `mcp.delegation.require_human_token`. The latter affects standard HTTP MCP endpoints across the deployment. A user with `query.execute` signs in to the gateway and opens **Task grants → MCP user identity delegation** to issue a token for the specified Agent. A trusted backend can also use that user’s own console session token to call `POST /api/v1/auth/delegation-token` with the request body `{"agent_id":"<agent-id>"}`.

For every request to `/mcp` or `/mcp/2026-07-28`, include the following two authentication headers alongside the other headers required by the protocol. The delegation token is bound to the specified Agent and is valid for up to 30 minutes. Reinitialize a stateful session when switching users.

```http
Authorization: Bearer <agent-api-key>
X-AgentSQL-User-Authorization: Bearer <user-delegation-token>
```

**Option 2. Enterprise OAuth.** Configure the separate `/mcp/oauth` endpoint. Send the user’s access token issued for this resource along with `X-AgentSQL-Agent-Key`. Verify the OIDC issuer, audience, scope, tenant and managed account. An ordinary application login token cannot be forwarded directly. Choose one of these two methods, use HTTPS and keep credentials out of prompts, tool arguments and logs.

If you already use OIDC or LDAP, map trusted groups to gateway roles with `auth.oidc.group_role_map` or `auth.ldap.group_role_map`. SCIM-managed accounts use their synchronized local roles. Check when role changes and revocations take effect. Review each business rule in the existing system individually.

## Step 2. Configure row scopes on the Permissions page

Set up users, a dedicated read-only Agent and a read-only PostgreSQL connection in the same gateway tenant. In an isolated environment, follow the procedure verified on PostgreSQL 16. Enable column authorization with `column_authorization.enabled` and complete B2 column binding. Grant access to the exact table `public.orders`. Allow queries to return `order_id` and reference `status`, `tenant_id`, `staff_id` and `region`. Keep the database’s own row security policies in place.

In the gateway console, open **Permissions**, find the allow policy for the table and click **MCP row scope**. Use actual gateway user and role IDs. They are case-sensitive. The values below are examples.

| Setting | Example | Effect |
| --- | --- | --- |
| Tenant column and value | `tenant_id`, `T01` | All scopes are limited to business tenant T01 |
| Owner column and user mapping | `staff_id`, `alice` → `S001` | Maps the gateway user to an employee ID in the application |
| Self only | `sales` | Filters by employee ID and denies access if the mapping is missing |
| Fixed scope | `east`, `region`, `EAST` | Limits results to East China, with no employee ID required by default |
| Additional restriction for a specific user | Select **Restrict fixed scopes to the holder’s own rows as well** | Requires both the region and employee ID to match |

![MCP row scope settings and simulated preview using synthetic data](../screenshots/mcp-row-scope-zh.png)

The preview shows Alice with the East China role and an additional self-only restriction. It evaluates only this rule. Submitting the change replaces the row filter on this grant. Save the original configuration first and review existing static filters and other allow policies. After checking the changes, click **Add to submit**, then **Confirm and commit serially**. If a revision conflict occurs, reload the policy and review it again.

## Step 3. Verify access with real accounts

Have the sales rep and the manager use their own credentials to run the same query through the HTTP MCP `query` tool. Check the exact order IDs and audit IDs. Then test an unauthorized account, records belonging to another tenant and a session opened before a role was revoked. The gateway uses the roles currently in effect on the server, including inherited roles. Roles that resolve to the same scope can be combined. Conflicting scopes cause the gateway to deny the request without taking their union.

**Current scope.** Configure a single protected physical table for each dedicated Agent and data source pair. Use fully qualified table names. Comparison columns must use supported `text` or `varchar` types. Business values must contain 1 to 64 ASCII letters, digits, underscores or hyphens. Each rule supports up to 32 roles and 128 users, with a total size limit of 16 KiB. Extension-free mode focuses on detail queries and has additional restrictions on aggregation, sorting and pagination. This path excludes JOINs, subqueries, CTEs, writes, temporary task keys, execution through approvals, stdio and standalone Q&A.

## Planned for v8.10.3 · Easier migration of existing permissions

**The following features are in planning.** The goal is to reuse existing user and role relationships in **MCP row scope**, reducing manual entry of employee IDs and repeated checks. The gateway will continue to verify user identities and current roles.

**Integration checks.** Show whether the client can distinguish users, whether the credentials match the current Agent and which table or column permissions are missing. Display only the results and practical steps to resolve issues.

**Bulk mapping.** Provide templates for users, employee IDs and role scopes. Match existing accounts by stable ID within the same tenant. Imports will generate drafts only, without creating accounts or granting roles. Flag duplicate names, duplicate employee IDs, cross-tenant entries, inactive accounts and source rules that cannot be represented. Explain each issue and block publication until it is resolved.

**Comparison and rollback.** Let administrators compare which rows each user gains or loses access to before submitting a reviewed change against the policy revision. Record a summary of the changes and support reviewed rollbacks that preserve subsequent edits by others. Keep denying access when the scope is uncertain. Exclude arbitrary scripts and SQL fragments from automatic migration.

**Planned acceptance tests.** Run the same query as two sales reps, one manager and one unauthorized user. Cover inherited role conflicts, invalid credentials, user switching, revocation, repeated imports, revision conflicts and rollback. Check the results and audit records for each case. The release notes will define the final scope.
