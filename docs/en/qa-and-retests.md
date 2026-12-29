# v8.20.2 From the first question to job transfer review

[Chinese](../qa-and-retests.md) · [Create a test plan](access-review.md) · [Legacy offline format](access-report.md)

Screenshots use the Chinese interface and simulated users, orders, audit IDs and API responses. The website demo is static. Use your own installation to follow the steps.

## Your first question

Choose **New conversation → First query**. To count the rows in a table, start with where the data lives.

| Route | Storage | First check |
| --- | --- | --- |
| Personal Excel | Personal file storage in Q&A. No business table is created. | Pick a sheet and use the supported local statistics without a model. |
| Managed Excel | Administrators configure a dedicated PostgreSQL instance. Import creates tables there. | Reconcile the preview and select the imported source. Check the binding, tables and default model. |
| Business database | The wizard reads authorized tables in place. | Select a bound source, choose the trial option, then pick a table and a question. |

Before import, check the read, header, blank, anomalous and usable row counts on each sheet. Keep `0012` as text. Repeated IDs are retained. Correct duplicate headers and mixed types first. Confirm import after reviewing the preview and reconcile the final receipt.

Examples use visible fields. Clicking an example fills the editor. The readiness check does not invoke inference. For a business database, choose “Try one column” and check the table and field. The question requests up to 20 values. A column policy may deny aggregates such as a total count. For a managed file, choose “Try a row count”. Both require confirmation and may incur model charges. Check pending approvals, interruptions and truncation separately from a valid empty result.

![Suggested questions for authorized fields](../../website/public/assets/promo/guided-first-query-zh.png)

## Check definitions before comparing a dashboard

For monthly sales, choose a published metric or keep a free-form question and specify the order or payment date and relevant table. Cancelling does not submit the question. Supported single-table metrics accept an authorized date field and a half-open date range. A calendar month may differ from the last 30 days.

![Resolve metric and date ambiguity](../../website/public/assets/promo/confirm-meaning-zh.png)

Expand the calculation details to check version, aggregation, date range, truncation and retrieval time. Row count differs from distinct customers. Personal dashboards report per-card status for loss of access, empty results and timeouts. Comparing a metric requires access to both records. Missing evidence stays unknown. Retrieval time does not establish source freshness. Sharing and exports still require full checks.

## When a question fails

Send the `QA-` reference to a Q&A administrator of the current workspace. A `LOCAL-` marker only records local time. In Q&A settings, look up the reference to inspect available timings for authentication, selection, inference, gateway and response. Missing stages remain unknown. Only an explicit preview cache hit proves that a preview skipped a database read.

Follow the guidance for model configuration, binding, permissions or approval. The administrator can recheck their own selected source and preview the text and JSON support bundle. The original user must confirm recovery. Summaries last up to seven days by default, capped at 1,024 per workspace. Set `support_retention_days` in the Q&A configuration to 0 through 7. Zero disables recording.

## Job transfers

In the Agent permission center, choose a saved row policy in permission origins. Review application, Agent, data source, confirmed person or group mappings, roles and column usage. Distinguish output from reference-only columns. Review matching usernames in different applications separately. A CAS group establishes only a group mapping.

Check department inheritance in the enterprise permissions panel in Q&A. Review departments lost and gained even if the number is unchanged. Only authorized dependencies can be listed. Confirm unknown dependencies such as private dashboards manually. Matching names do not merge Q&A and gateway accounts.

In MCP permission migration, group conflicts, missing dependencies and unlinked records. Export the corrections and recheck them. Revalidate all dependencies before applying the batch. A post-change retest draft is a work list. The owner must confirm expected access independently.

## Capture receipts in an isolated environment

Use a dedicated test tenant, Agent, source and synthetic orders. Set `AGENTSQL_SYNTHETIC_REVIEW` on the gateway and Q&A processes to the same `tenantID/agentID/sourceID` tuple. It is unset by default. Keep it disabled in production. Grant normal access to the test table `agentsql_access_fixture` and column `fixture_order_id`. Select only that column with distinct integer IDs from 1 through 10000.

Exercise Q&A, MCP and BI using normal test accounts. Create or import a plan under Agent permissions → Access review and expand batch review. Fill in the round and authorization baseline, select a check and enter its full audit ID to download the receipt. Audit view permission is required. Capture only reads existing audit records. It cannot query for a user, grant access or prove an individual was present.

Test history reopening separately. A rejection before execution after revocation may be recorded manually with missing audit evidence. Receipts contain decisions, time, identifiers and scope digests without order rows. Timeouts, truncation and unverified outcomes do not count as denials.

The MCP example reads `AGENTSQL_REVIEWER_TOKEN` from the reviewer's environment for the trusted management service only. Keep it out of MCP clients, source, logs and command arguments. From the repository root use your own service address, plan digest and audit ID.

```sh
agentsqlctl doctor access-batch --plan plan.json --digest-only
node examples/mcp/capture-review.mjs "$ADMIN_URL" "$PLAN_SHA256" r2 policy1 1 query "$AUDIT_ID" mcp.json
```

## Targeted retests

Select current and previous files separately. Each file is limited to 1 MiB, with 256 files and 8 MiB per request in total. Explicitly confirm round and baseline for legacy observations. Exact duplicates count once. Differing records conflict. Changes to plan, database or authorization baseline require a new full review. Supply audit IDs as decimal strings.

![Illustration with one of eleven checks retested](../../website/public/assets/promo/review-batch-zh.png)

File matches and online audit corroboration are counted separately. A query alone does not prove row scope. Treat unverified origins as self-reports. Select affected checks, export the list and import fresh receipts after rerunning. Retesting one of eleven checks leaves ten pending. Evidence older than seven days is marked expired.

```sh
agentsqlctl doctor access-batch --plan plan.json --baseline policy1 --round r2 \
  --observations qa.json --observations mcp.json --observations bi.json \
  --prior-round r1 --prior previous.json
```

Omit both previous-round options if not applicable. Add `--confirm-legacy` only after checking legacy file attribution. The offline command compares files only. `passed` means the entire current round matches its plan. A partial retest exits nonzero even when each observed record matches. The existing `doctor access-report` command retains its original format.
