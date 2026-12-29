# One MCP query shows sales reps their own orders and managers their region’s orders

[Static example in Chinese](https://agentsql.cn/guide/mcp-rows/) · [MCP integration](INTEGRATIONS.md) · [Roadmap](../../ROADMAP.en.md) · [Chinese](../mcp-row-access.md)

**AgentSQL v8.10.4 supports row filtering by user.** For supported single-table MySQL and PostgreSQL queries, the application forwards verifiable user credentials. The gateway verifies the user’s identity and effective roles, then adds the configured row filters to the query. A client-supplied `X-Role: manager` header, a department name or a model-generated condition cannot grant access.

The v8.10.5 [trusted CAS application integration](mcp-cas-bridge.md) works with existing authenticated sessions without individual user provisioning. On v8.10.4 use delegation or OAuth below.

Users can share one read-only Agent for the same orders table. Administrators manage access centrally, so developers can use one query endpoint for all roles. The integration effort depends on whether your system can forward credentials for each user and whether your tables have reliable tenant, employee or region fields. If you only have a shared key, set up user authentication first.

Teams using Q&A can also [link gateway account status](CHATBI-DIRECTORY.md). Linking grants no MCP permissions.

[Configure signing, verification and rotation](mcp-delegation-jwt.md) · The default delegation format remains available. Opt-in JWTs last at most five minutes. The gateway keeps the private key and checks authorization online.

[v8.20.2 · Guided Q&A, metric comparisons and access retests](qa-and-retests.md) · Q&A administrators can look up a request, recheck their configuration and preview a sanitized support bundle. Review grant origins and migration conflicts in the gateway. Receipt capture is opt-in for isolated synthetic environments. Missing evidence and untested items stay pending.

[v8.20.0 · Generate and read an access report](access-report.md) · Two channels may each return two orders yet show different pairs. Compare digests of synthetic order ID sets against each channel’s planned scope. Keep an allowed empty result distinct from an access denial.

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

### Do employees need another account?

The gateway manages database access. Q&A manages workspaces and conversations. Names do not link the two accounts. MCP-only users do not need a Q&A account. The gateway must identify the person and tenant, and map the person to an employee code for self access. Administrators can set up gateway accounts or manage users and groups with SCIM. There is no need to copy the application’s user table or passwords. Use login names to reconcile records and a stable identifier for managed identities.

The gateway issues short-lived delegation tokens. To automate issuance, call the endpoint above with the current user’s own gateway session token. The delegation token is signed and readable. It does not carry client-supplied roles. Keep it away from the model. The gateway resolves current roles for the verified account. A username header from a custom sign-in system cannot be exchanged directly for a token. Establish trusted authentication first. Single sign-on alone does not synchronize product permissions.

### Configure and verify MySQL

Use an InnoDB table such as `app.orders` on MySQL 8.4.13 (`lower_case_table_names=0`). Set up a dedicated read-only Agent and data source in isolation before distributing its key.

1. Configure database `app`. Grant the business account only `SELECT` on the table. Give a separate metadata account only global `PROCESS` to identify the physical table. Enable `column_authorization.enabled` and `column_authorization.mysql_single_table_enabled`. Key `mysql_metadata_accounts` by **data source ID** and load the password from an environment variable. See the [deployment guide](DEPLOY.md).
2. Create exactly one table allow policy for `orders` or `app.orders` and one column allow policy for `app.orders`. Enroll the columns via `POST /api/v1/policies/{id}/bind-mysql` with the current `If-Match`. Allow output for `order_id` and reference for `status`, `tenant_id`, `staff_id`, `region` and any sort key.
3. Select the Agent and MySQL source in Policies. Open the row scope editor or bulk migration on the table policy. If the controls are missing, check the running gateway and console versions, read-only Agent, table policy and management permissions. Use real gateway IDs in the CSV below, review the preview, apply and save the rollback receipt.
4. Use each employee’s own HTTP MCP credentials to run `SELECT order_id FROM app.orders WHERE status = 'paid' OR status = 'shipped' ORDER BY orders.order_id LIMIT 20` with the `query` tool. Check that tenant and staff or region filters apply to both statuses. Revoke a role, retry and inspect the audit. Offline checks cannot prove access.

![MySQL table policy controls with sample data](../screenshots/mysql-mcp-entry-zh.png)

![MySQL bulk migration preview with sample data](../screenshots/mysql-mcp-review-zh.png)

**MySQL limits.** Use supported single-table detail SELECTs with explicit output columns. Qualify sort keys with the table name or alias. Use LIMIT up to 10000 without OFFSET. Database and table names use lowercase ASCII letters, digits or underscores and start with a letter or underscore. Use VARCHAR (utf8mb4, utf8mb3 or ascii), VARBINARY or in-range integers for comparisons. Generated columns are excluded. Store employee codes with leading zeros as strings. Bound values match byte for byte. Case and trailing spaces matter. Raw filter fragments, joins, subqueries, CTEs, aggregates and writes are excluded. Re-enroll and review again after rebuilding the table. Use the rollback receipt instead of deleting the policy. For PostgreSQL, follow the next section.

## Step 2. Configure row scopes on the Permissions page (PostgreSQL)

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

**PostgreSQL scope.** Configure a single protected physical table for each dedicated Agent and data source pair. Use fully qualified table names. Comparison columns must use supported `text` or `varchar` types. Business values must contain 1 to 64 ASCII letters, digits, underscores or hyphens. Each rule supports up to 32 roles and 128 users, with a total size limit of 16 KiB. Extension-free mode focuses on detail queries and has additional restrictions on aggregation, sorting and pagination. This path excludes JOINs, subqueries, CTEs, writes, temporary task keys, execution through approvals, stdio and standalone Q&A.


## MCP identity checks and bulk row permission migration

**Operator access.** The gateway administrator needs `strategy.manage`, `user.manage` and `role.manage`. Back up the control plane and select an existing exact table allow policy. Rehearse with an isolated read-only Agent. Keep its key private until review, and inspect other allow policies.

**Prepare the CSV.** Open the bulk migration action for the table under Permissions and download the template. Match the organization export against existing gateway user and role IDs and business employee IDs. Save a UTF-8 CSV up to 64 KiB. Replace the example IDs and preserve leading zeros. The template cannot create accounts, assign roles or accept SQL fragments.

```csv
type,id,scope,column,value,restrict
role,sales,self,,,
role,east,fixed,region,EAST,
user,alice,,,S001,true
user,bob,,,S002,false
```

Each `role` row refers to a gateway role. Use `self` for the employee owner field or `fixed` for a specific column and value. Each `user` row maps one gateway user ID to a unique employee ID. `restrict=true` adds an owner check to a fixed scope. `false` leaves `self` checks intact. The CSV describes the complete target mapping for the policy. Review omissions carefully. Restrict access to the file and rollback receipt because they contain personnel information.

**Check and preview.** Enter `tenant_id`, the business tenant value `T01` and owner column `staff_id`. Select the CSV and run the preview. Review delegation or OAuth settings, Agent, datasource and column permissions, then compare each person's previous and proposed scope. Resolve invalid IDs, duplicate employee IDs, role conflicts and missing grants. Check the actual client separately with its own credentials.

![Reviewing individual scopes in the Chinese console with synthetic data and simulated responses](../../website/public/guide/mcp-rows/migration-zh.png)

**Review limits.** Use one exact table and one healthy column grant per dedicated Agent and datasource pair, with up to 128 enrolled columns. Use the comparison types specified for each database and allow reference access to every filter column. A review stops if the tenant exceeds 4,096 users, 512 roles or 32,768 entries in any one of the user membership, role inheritance or role permission lists. Check directory size before importing.

**Apply and roll back.** Confirm the migration. Download the rollback receipt immediately and verify with separate users. To restore, select the receipt on the same policy, run a fresh preview, review and confirm. The receipt is bound to the policy and its resulting revision. Further edits or signing key rotation invalidate it. Reload current state after conflicts. If the initial policy had no person scope, rollback denies everyone to avoid opening the table.

**Delivery checks.** Check the operator and changes in the audit log. Verify order visibility, denial for unauthorized users, revocation and rollback. The import updates a single policy. Later changes in the original system require a new review.
