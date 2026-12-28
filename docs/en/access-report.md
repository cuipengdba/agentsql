# v8.20.0 Access checks across Q&A, MCP and BI

A test role may query orders through Q&A and MCP while lacking access to a BI dashboard. Define the expected scope for each channel before the test. Then check the decisions, including attempts to reopen past results after revocation.

`agentsqlctl doctor access-report` compares two local JSON files offline. It does not sign in, contact a database, change grants or verify audit IDs. For an acceptance run, prepare the plan first, run the checks independently, collect observations and verify them against the relevant audit trail. Use synthetic accounts and orders only. Exclude business rows, SQL, employee identities, connection information and session credentials.

## Prepare the plan and observations

Run MySQL and PostgreSQL separately. Each file has exactly two top-level properties, `database` and `records`. The database must match across both files and must be `mysql` or `postgres`. Provide a nonempty array of up to 1,300 records. Each regular file may contain at most 1 MiB. Use UTF-8 JSON without extra fields, duplicate keys or `null` values.

| Field | Requirement |
| --- | --- |
| `case` | Number cases consecutively from 1 through at most 100. Use the same case number for the same synthetic identity across channels. |
| `channel` | `qa` for Q&A, `mcp` for MCP and `bi` for BI. |
| `phase` | Use a phase from the table below. Each case, channel and phase combination occurs exactly once. |
| `outcome` | Plan for `allow` or `deny`. Observations also accept `error` for unverified results. |
| `scope` | Required only for `allow`. Use a lowercase SHA-256 digest of the scope in 64 hexadecimal characters. Omit it otherwise. |
| `at` | Required on all observations. Use an RFC 3339 timestamp with a time zone. Reports normalize it to UTC. |
| `audit_id` | An observed allow requires a positive integer audit ID. Omit it on other observations when unavailable. Omit both timestamps and audit IDs from the plan. |

| Phase | Required checks |
| --- | --- |
| `query` | Make an initial query on each channel. |
| `restricted` | Check an out-of-scope request on each channel. Plan a denial. |
| `reopen` | For Q&A and BI only, reopen history where the initial plan allows access. Plan the same scope as the initial query. |
| `revoked` | Query each channel again after revocation. Plan a denial. |
| `revoked_reopen` | For channels that require `reopen`, reopen history after revocation. Plan a denial. |

The plan determines which phases are required even when actual decisions differ. Omit both reopen phases for MCP. Each case has 9 to 13 records. Within a case and channel, reopening may not predate the initial query. Both post-revocation phases must be at least as recent as the pre-revocation checks. Input order does not matter.

To compute the scope, sort up to 10,000 distinct positive integer synthetic order IDs numerically. Start with the fixed prefix `agentsql:fixture-orders:v1` followed by LF. Append each decimal ID followed by LF. Compute the SHA-256 digest of those bytes. An empty allowed result hashes the prefix and its LF alone. The example below computes the digest for synthetic orders 101 and 103 in memory and keeps only the digest in the input files.

## Try a local example

This Linux example requires Python 3 and `agentsqlctl` on PATH. It prints the new temporary directory and writes a sample plan and simulated observations there. The example demonstrates the format only. For real acceptance evidence, collect observations independently instead of copying the plan.

```sh
(
  set -eu
  umask 077
  cd "$(mktemp -d)"
  pwd
  python3 - <<'PY'
import hashlib, json
scope = hashlib.sha256(b"agentsql:fixture-orders:v1\n101\n103\n").hexdigest()
plan, observed = [], []
for channel in ("qa", "mcp", "bi"):
    phases = ["query", "restricted", "revoked"]
    if channel == "qa":
        phases = ["query", "restricted", "reopen", "revoked", "revoked_reopen"]
    for tick, phase in enumerate(phases):
        allow = channel != "bi" and phase in ("query", "reopen")
        row = dict(case=1, channel=channel, phase=phase,
                   outcome="allow" if allow else "deny")
        if allow:
            row["scope"] = scope
        plan.append(row)
        event = dict(row, at=f"2026-12-01T08:00:0{tick}Z")
        if allow:
            event["audit_id"] = 100 + len(plan)
        observed.append(event)
for name, records in [("plan", plan), ("observed", observed)]:
    with open(name + ".json", "x", encoding="utf-8") as output:
        json.dump({"database": "mysql", "records": records}, output)
PY
  agentsqlctl doctor access-report --plan ./plan.json --observations ./observed.json > report.json
  cat report.json
)
```

In the example the plan allows Q&A and MCP but denies BI. Expect one case, 11 checks, `expected_differences=1`, `anomalies=0` and `passed=true`. The expected difference count increases once per case if planned initial decisions or scopes differ across channels.

## Interpret results

A complete match exits with code 0. A valid comparison with anomalies exits nonzero and still writes the JSON report to standard output. Check the `status` of each entry in `checks`.

| Status | Meaning |
| --- | --- |
| `match` | The result agrees with the plan. |
| `unexpected_access` | The plan denied access but the observation allowed it. Check the active grants and revocation state immediately. |
| `unexpected_denial` | The plan allowed access but the observation denied it. |
| `scope_mismatch` | Both allowed access, but the order scope digests differ. |
| `unverified` | The observation failed. This cannot count as a successful denial. |

Invalid files, missing evidence and inconsistent timestamps produce a nonzero exit and no report. Distinguish invalid inputs from anomalies in a valid report in your pipeline. Preserve the current output separately and verify the underlying audit trail. The digest compares synthetic test sets and cannot replace access enforcement or auditing.

[Chinese](../access-report.md) · [Configure Q&A single sign-on](chatbi-web-sso.md)
