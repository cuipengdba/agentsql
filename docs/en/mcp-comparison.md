# v8.17.0 Compare job scopes across two trusted CAS services

[Chinese](../mcp-comparison.md) · [Register a trusted application](mcp-cas-bridge.md) · [MCP hub integration](mcp-hub.md) · [Row access](mcp-row-access.md)

Before connecting a second application to your orders table, check which orders a salesperson could see and which columns the new service could return. A group named `sales` can map to different gateway roles across applications.

## Before you start

- Use an active gateway account with permission to manage data sources, policies, roles and users in the same tenant. The permissions are `datasource.manage`, `strategy.manage`, `role.manage` and `user.manage`. The static website demo omits this feature.
- Register two CAS services, each with a dedicated read-only Agent, a data source binding and application group mappings. Both direct CAS and CAS exchange are supported.
- Enroll the required columns and configure a role-based row policy on the same MySQL or PostgreSQL table. The gateway contacts the database to check its catalog. It reads no business rows, never runs SQL entered in the panel and ignores proposed access ceilings. To compare scope sizes, both services must use the same data source, enrolled table identity and tenant condition.

## Walk through an orders example

1. Open **Agent Access Center → Effective access**, select the orders Agent and its bound data source, then click **Read snapshot**.
2. Under **Compare trusted services**, click **Load services**. Check the baseline Agent and data source, then select a different **Comparison service**. Use the IDs to distinguish similarly named services.
3. Select `sales` under **Baseline groups**. Click **Copy baseline groups** to spot missing mappings, or choose the corresponding job under **Comparison groups**. Select 1–32 distinct groups per side. Include all groups for that job because combinations can change the row conditions.
4. Click **Compare job scopes**. Read **Row scope** and the changes to output columns separately. Changes always run from the baseline to the comparison service.

In this example, the orders service maps `sales` to personal orders and `east` to a regional manager. The comparison service reverses those mappings.

| Baseline groups | Comparison groups | Row scope | What to review |
| --- | --- | --- | --- |
| `sales` | `sales` | Review required | Personal orders and a fixed region might overlap only partly. Neither scope necessarily includes the other. |
| `sales` | `east` | Same | Both templates filter by employee. Equivalence assumes the same employee ID. |
| `sales` and `east` | `sales` | Comparison blocked | Personal and regional predicates conflict. Check group mappings, direct roles and inherited roles. The gateway does not combine their rows into a broader grant. |
| An unmapped group | A mapped group | Potentially wider | The comparison service has a conditional match where the baseline lacks a mapping. Reversing direction can show a narrower scope. Confirm whether the gap is intentional. |

**Check output columns separately.** Suppose the MySQL orders service can return `order_id` and use `status` as a filter. If the second service may also return `status`, the view lists `status` as an added output column. Reference-only columns do not count as outputs. PostgreSQL comparisons also use enrolled output permissions. When each service has unique outputs, the result shows both additions and removals. The masking rule count covers the entire data source and cannot establish whether an individual column is visible in plain text.

## Recheck and troubleshoot

Click **Recheck** to verify the same selection again. The panel shows when the gateway read the configuration and when the review expires, in UTC. The review lasts at most five minutes. Rechecking keeps the original deadline. Changing a selection clears the result. Reload the service list after leaving the window, expiry or a configuration change warning. If the baseline Agent or data source changes, read a new snapshot first.

| Symptom | Next step |
| --- | --- |
| No comparison card or only one service | Check all four management permissions, the baseline CAS binding and registration of the second service in this tenant. |
| Missing mapping or a partial role match | Check the group names and gateway roles in the relevant application, then inspect role inheritance and the row policy on the table. |
| Table structure cannot be verified | Check catalog access and column enrollment. On MySQL, check single-table column authorization and the metadata account. Recheck object bindings after rebuilding a table. |
| Configuration changed, a service is disabled or verification timed out | Inspect the services, roles and policies. Restore dependencies and reload. A blocked comparison cannot establish a narrower scope. |

The comparison reviews current configuration only. It changes no grants, issues no credentials and reveals neither fixed predicate values nor order counts. Before rollout, use two test salespeople and one regional manager to query the same synthetic orders through both services and inspect the audit records. Each live request still checks identity, roles, sessions and data policies.

When checking live queries, [find each call in the gateway audit](mcp-hub.md) and compare the two services’ records.
