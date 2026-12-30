# v8.20.2 Connection checks and access review

[Chinese](../access-review.md) · [Offline CLI and JSON reference](access-report.md) · [Compare applications](mcp-comparison.md)

Should a salesperson see the same orders in Q&A and MCP? Should BI deny the same person access to Finance? Set expectations first and collect observations independently. The screenshots use synthetic accounts, orders and API responses on a local build. The public Q&A demo is static.

[Guided Q&A, metric comparisons and access retests](qa-and-retests.md)

## 1. Check readiness

Start a new Q&A conversation, select a source and click **Check readiness**. Review sign-in, workspace, binding, visible tables, gateway and default model. Check again after changing the source. This reads authorized metadata without sending prompts or running user SQL. It does not test inference or prove runtime access.

![Preflight in the Chinese UI](../../website/public/assets/promo/preflight-zh.png)

| Observation | Next step |
| --- | --- |
| No visible table or binding | Check imports, current workspace, individual binding and column grants. |
| Default model or key unavailable | Check the workspace model. Test the connection separately. Keyless services do not require a saved key. |
| Personal file | Administrators can use **Check Excel setup**. Local statistics skip model inference and managed provisioning. |
| Managed file | Check the PostgreSQL binding and file provisioning service before importing and checking the new source. |
| Gateway unavailable or unclear | Verify gateway health and mappings. A failed metadata request is inconclusive. |

## 2. Diagnose a failed question

Expand failure details and share the reference and time with support. Administrators can look up the numeric part of a QA reference in the service log under `reference`. LOCAL codes only identify local time. Sign in again for an expired session. Review grants after a denial, check for approval when explicitly required, and check history after timeouts or interruptions. Do not send SQL, personal information or credentials.

## 3. Review the connection

In **Agent Access Center**, open the selected agent’s effective access and inspect the correct tenant and source. Check identity links, trusted applications, group mappings, columns and row restrictions. Compare each application separately. Q&A administrators review [directory links](chatbi-directory-review.md) in Q&A. Configuration does not establish runtime results.

## 4. Create a plan

Open **Access review** in Agent Access Center. This requires data source, strategy, role and user management permissions. Audit viewing is separate. Demo mode disables review.

1. Choose MySQL or PostgreSQL and a new hire, transfer or departure preset.
2. For example, allow Q&A and MCP to see synthetic orders `101,103` and deny BI. Use `[]` for an allowed empty set. Use up to 10,000 distinct positive integer order IDs. Browser hashing requires HTTPS or localhost.
3. Add up to 100 cases. Use the same ordinal for the same test identity across channels. Export the plan before collecting results.

![Plan editor in Chinese](../../website/public/assets/promo/review-plan-zh.png)

## 5. Collect evidence

Use isolated test accounts through the normal entry points. Complete initial queries, restricted requests and applicable history checks for all users before revoking access. After revocation repeat queries and reopen prior results. MCP and planned initial denials have no reopening steps.

Enter the actual outcome, local time, scope and audit ID. Allowed results require an audit ID. Record timeouts, truncation and inconclusive results as unverified. Import existing observations or download a partial draft. To resume, import the same plan followed by its draft. Close discards page state. Files are validated by the current management service. Use synthetic data only, up to 1 MiB per file.

## 6. Compare channels

Complete all applicable observations. Expand the matrix. Returning orders `101,102` instead of `101,103` is a scope mismatch even though both sets contain two orders. A planned BI denial is a match. The v8.20.0 CLI and JSON format remain available.

![Example scope mismatch](../../website/public/assets/promo/review-result-zh.png)

## 7. Review findings

Unexpected access is listed first and blocks delivery. Expand a row for scope digests and remediation. Open the existing tenant audit view. Confirm the channel, time, request correlation, range and decision. The service checks the tenant and exact ID, then verifies time within one minute, engine and decision. Batch review supports long decimal IDs as strings. For manual navigation in the legacy view, missing, expired or unrelated evidence, missing permissions and IDs outside the safe browser integer range remain unverified. Manual confirmation has no effect on grants or comparison outcomes.

## 8. Retest and hand over

Export the current round. Start another round with the same plan or import the current round in an empty workspace. Compare with the previous round. Changes to engine, cases or expected scope invalidate comparisons. Each new observation must be later than the previous one. A resolved finding still needs audit review. Imported rounds contain only plans and observations and always require a fresh audit review.

Export structured JSON or download the Chinese HTML report and print it to PDF. Reports include version, generation time, sources and outstanding items. Import a round file to reproduce the comparison, not the delivery report.

## Upgrade and recovery

Back up configuration, keys and metadata and verify recovery before upgrading from v8.20.1. Use the [existing deployment method](USER_GUIDE.md) to upgrade both services. No new report store or recreation of users, policies or connections is needed. Test login, bindings, readiness, queries, revocation and history before switching traffic. Preserve failure evidence and restore the previous release with its matching backup if necessary.
