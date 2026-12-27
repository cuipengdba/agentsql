# AgentSQL

**Language:** [Simplified Chinese](README.md) | [English](README.en.md)

![Version v8.16.0](https://img.shields.io/badge/Version-v8.16.0-blue)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue)](LICENSE)

**AgentSQL is a self-hosted AI data Q&A product with fine-grained access control.** Ask questions, follow up, and build charts and dashboards in AgentSQL’s own workspace. Its native Q&A service interprets questions, selects authorized tables, orchestrates the model, and generates candidate SQL. The gateway executes queries under current permissions.

AgentSQL can also run as a **standalone MCP Server database security gateway**. Employees and external AI clients each use their own identities and grants, with shared controlled execution, result masking, and durable audit records.

[Website](https://agentsql.cn/en/) · [Simulated Q&A demo](https://agentsql.cn/en/demo/qa/) · [Download v8.16.0 (Gitee)](https://gitee.com/dbaer/agentsql/releases/tag/v8.16.0) · [Original downloads on GitHub](https://github.com/cuipengdba/agentsql/releases/tag/v8.16.0) · [Documentation](docs/en/README.md)

[GitHub upstream](https://github.com/cuipengdba/agentsql) · [Gitee mirror for access from mainland China](https://gitee.com/dbaer/agentsql)

**Send sign-outs and account changes to the MCP gateway**

An employee signs in to the orders app on a phone and a laptop. Signing out on the phone leaves the laptop session active. Disabling the account ends both sessions. With session events enabled, the application sends signed notifications. Once the gateway commits an event to the shared metadata primary, each replica uses the new state at its next check. Reactivation requires a fresh login. [Set up session events in section 6](docs/en/mcp-hub.md) · [Row filtering example](https://agentsql.cn/guide/mcp-rows/)

In **Data Sources**, initialize personal file queries, preview a CSV or Excel workbook and choose a sheet. Ask “How many rows?” or group totals by a column. This administrator-only mode checks the gateway and workspace policy and computes on your own upload without a model. [File setup and limits](docs/en/CHATBI.md#ask-about-a-spreadsheet) · [MCP row access](docs/en/INTEGRATIONS.md#mcp-row-access-by-user-and-role-v8101) · [Screenshot in Chinese](website/public/assets/promo/excel-first-query-zh.png)

[First connection](docs/en/CHATBI.md#first-connection-and-troubleshooting) · [Configure a model and connect a database](docs/en/CHATBI.md#configure-a-model-and-personal-datasources) · [Product roadmap](ROADMAP.en.md)

![AgentSQL product illustration showing independent AI Q&A and the MCP security gateway](website/public/assets/promo/agentsql-overview-zh.jpg)

## Current permissions apply to every query

| Control | What it does |
| --- | --- |
| **[Agent Access Center](docs/en/v5.0.0-agent-access.md)** | Set a workspace ceiling of policy-controlled access, read only, or paused. Request, approve, and revoke temporary query keys. Filter issued keys by status and review Agent-scoped audit. [Grant inventory guide](docs/en/v5.1.0-design.md) · [Access change preview](docs/en/v5.2.0-design.md) · [Enterprise identity and offboarding](docs/en/v5.3.0-design.md) · [Two-reviewer grants](docs/en/v5.5.0-design.md) |
| **[Effective access](docs/en/v6.0.0-effective-access.md)** | Inspect current policy sources, permanent key state and temporary grants for an Agent and datasource, and preview the workspace ceiling. |
| **[Identity lifecycle](docs/en/v6.1.0-identity-lifecycle.md)** | Provision directory users into a workspace, apply group roles, and revoke sessions and short-lived Agent workload keys on identity changes. |
| **[Data tags](docs/en/v6.2.0-data-tags.md)** | Tag enrolled PostgreSQL columns, then preview and narrow output and reference grants on one policy. |
| **Policy changes** | Find a rule, check each write and see which wildcard grants still match. [Search](docs/en/v6.12.0-policy-navigation.md) · [Receipts](docs/en/v6.11.0-policy-receipts.md) · [Revocation](docs/en/v6.13.0-revocation-review.md) |
| **Column and task grants** | Enroll PostgreSQL column uses, review tag associations and prioritize tasks by expiry. [Columns](docs/en/v6.14.0-pg-column-enrollment.md) · [Tag impact](docs/en/v6.15.0-tag-impact.md) · [Inbox](docs/en/v6.16.0-approval-inbox.md) |
| **Q&A metrics** | Confirm a metric, compare definitions before publishing and test each group independently. [Intent](docs/en/v6.17.0-metric-intent.md) · [Versions](docs/en/v6.18.0-metric-review.md) · [Groups](docs/en/v6.19.0-grouped-regression.md) |
| **[Personal BI screen](docs/en/v6.20.0-bi-screen.md)** | Save 1–6 results from one conversation as a personal dashboard. Opening or refreshing the screen reruns each query under current permissions and shows its audit ID on the card. |
| **Rollout evidence** | Verify signed records and separately check versions, configuration and service readiness. [Verify snapshots](docs/en/v6.20.0-signed-rollout.md) |
| **[Multi-instance upgrade and recovery checks](docs/en/v6.10.0-rollout.md)** | Check instances, versions and readiness before and after an upgrade and following recovery in Gateway, Q&A or combined mode. |
| **[MySQL single-table metrics](docs/en/v6.9.0-mysql-metrics.md)** | Choose a published MySQL metric and a frequent question. Check the version and audit ID for each authorized aggregate. |
| **[PostgreSQL single-row repair plans](docs/en/v6.8.0-customer-tier.md)** | Prepare a tier correction for one customer with an expected value and revision. Review the change and compensation separately. |
| **[Continuous audit archive intake](docs/en/v6.7.0-audit-receiver.md)** | Check signatures, continuity and event limits on a separate receiver before advancing its receipt. |
| **[MCP task tool catalog](docs/en/v6.6.0-task-tool-catalog.md)** | Inspect query parameters, expiry and remaining results with the current task key. |
| **[Q&A model regression](docs/en/v6.5.0-model-regression.md)** | Compare two models on the same synthetic cases in an isolated workspace and record matches, request times, and gateway audits. |
| **[Joined metrics and verified questions](docs/en/v6.4.0-managed-metric-questions.md)** | Run governed PostgreSQL metrics with one registered join, one dimension, version history, and audit records. |
| **[Risk-based approvals](docs/en/v6.3.0-risk-approvals.md)** | Route high-risk task grants to assigned reviewers, link tickets, and recheck reviewers before issuance. |
| **Identity and data source** | Scope access to the current person, workspace, data-source binding, or dedicated Agent Key. |
| **Table, row, and column permissions** | On verified PostgreSQL paths, select authorized tables and restrict readable rows and columns by policy. For example, show regional staff only their region’s orders. |
| **Denial and masking** | Check SQL and object grants before execution, deny unauthorized queries, and mask approved result fields according to policy. |
| **Revocation, history, and audit** | Recheck current grants when reopening history or exporting. Track allowed and denied requests and rule matches in durable audit records. Export [signed audit evidence](docs/en/v5.6.0-design.md) by workspace and reconcile archives independently. |

## Choose a usage mode

| Mode | What you do | Start here |
| --- | --- | --- |
| **Native Q&A** | Sign in to AgentSQL's own UI, choose a bound datasource, and review generated SQL, results, and audit. Use a published [metric definition](docs/en/v5.4.0-design.md) to run governed single-table PostgreSQL aggregates and review the metric version and query audit. | [Q&A operation and setup](docs/en/PRODUCT_MODES.md#mode-one-agentsql-native-qa-only) |
| **Independent MCP gateway** | Give an external AI agent an Agent API Key and let MCP tools query within its grants | [MCP Server operation](docs/en/PRODUCT_MODES.md#mode-two-agentsql-mcp-server-security-gateway-only) |
| **Both together** | Employees use AgentSQL Q&A and external agents use MCP; grant each path separately and share the security audit | [Combined use](docs/en/PRODUCT_MODES.md#mode-three-native-qa-and-mcp-server-together) |

| AgentSQL native charts | Row permissions and masking in native Q&A |
| --- | --- |
| ![Native multi-measure chart in v4.26.0](website/public/assets/screenshots/chart-per-measure-units-v426-zh.png) | ![v4.16.0 native Q&A test showing synthetic East China orders with masked email addresses](website/public/assets/screenshots/native-q5-masked-result-v416-zh.png) |

[See the actual Chinese product screens](https://agentsql.cn/en/#qa-gallery)

## Build a personal BI screen from Q&A

Select **Generate BI screen** below a result. Choose results from the same conversation, name the screen and its cards, then select **Save and generate**. To return later, open the saved dashboard under **Dashboards** and select **Present on screen**. [See the steps and display limits](docs/en/v6.20.0-bi-screen.md)

The example uses synthetic data and the English interface. The default language is Simplified Chinese.

![Personal BI screen](website/public/assets/screenshots/bi-screen-620-en.png)

## Capabilities and acceptance scope

| Capability | Verified scope |
| --- | --- |
| **Independent AI Q&A** | AgentSQL’s own Web UI and model orchestration. PostgreSQL filtering, grouping, registered two-table joins, and cold, warm, and restarted selection from 128 authorized tables. |
| **Files, charts, and downloads** | Managed CSV/XLSX, preserved identifiers and high-precision values, per-measure chart units, and history and exports that recheck current grants. [File and result guide](docs/en/v4.26.0-query-guide.md) |
| **Standalone MCP gateway** | Current identity and grants, controlled SQL, masking, and durable audit. Streamable HTTP queries, rejection, Key rotation, and recovery verified using the original SDK. [MCP guide](docs/en/INTEGRATIONS.md) |
| **Models and datasources** | Qwen3-4B and DeepSeek Flash inference and recovery. Verified PostgreSQL paths and MySQL 8.4.13 InnoDB single-table queries, column enrollment, and credential rotation, with optional [two-table equi-joins in one database](docs/en/v5.7.0-design.md). |
| **Workspaces and business context** | Verified query and history isolation for members with different grants. Business terms, SQL examples, field descriptions, and registered relationships inform table selection and SQL generation. |
| **Shared gateway query limits** | With shared PostgreSQL metadata enabled, the same workspace and Agent share rate and concurrency limits across gateways. [Configuration guide](docs/en/v5.8.0-design.md) |
| **Deployment** | Signed Linux amd64/arm64 packages and multi-architecture images. Offline systemd installation, upgrade, and rollback verified on amd64 and QEMU ARM64. |
| **Production verification guide** | Verify bounded PostgreSQL multi-table aggregates, governed metrics, column permissions, masking, and revocation. [Read the guide](docs/en/v5.20.0-delivery-baseline.md) |
| **Offline preflight and recovery guide** | Offline preflight checks the signed inventory, host, and staging space. Rehearse recovery of configuration, metadata, and audit backups. [Read the guide](docs/en/v5.9.0-offline-recovery.md) |

Release acceptance used authorized identities and synthetic datasets. The public demo uses a simulated model and synthetic data. [Scenario-by-scenario results](docs/en/v4.26.0-matrix.md) · [Test environment and limits](docs/en/v4.26.0-acceptance.md)

## Quick start

Linux `amd64` / `arm64` native packages require glibc ≥ 2.28 and systemd as PID 1. Verify the official package signature and hashes against the [release notes](https://gitee.com/dbaer/agentsql/releases/tag/v8.16.0) first. This command installs the gateway; native Q&A also requires the Q&A component, a local text model, and personal datasource bindings as described in [three usage modes](docs/en/PRODUCT_MODES.md).

```bash
curl -fsSLo install.sh https://gitee.com/dbaer/agentsql/raw/v8.16.0/scripts/install.sh
# Verify install.sh against the signed release manifest before running it.
sudo sh ./install.sh install --version v8.16.0
```

Docker uses the official multi-architecture image. The quickstart script binds only to loopback and creates a persistent volume:

```bash
curl -fsSL https://gitee.com/dbaer/agentsql/raw/v8.16.0/scripts/quickstart.sh -o quickstart.sh && sh quickstart.sh --version v8.16.0
```

The gateway console defaults to `http://127.0.0.1:7780`; after the Q&A component is installed, its native UI defaults to `http://127.0.0.1:8000`. The installer generates a persistent administrator password. Non-interactive logs do not display it; root can inspect `/etc/agentsql/agentsql.env`. For remote access, use an SSH tunnel or controlled HTTPS reverse proxy rather than exposing the management port. See the [deployment guide](docs/en/DEPLOY.md) for offline installation, keys, backups, and upgrades.

## Find the right guide

| Task | Document |
| --- | --- |
| Three product modes and acceptance steps | [Three usage modes](docs/en/PRODUCT_MODES.md) |
| Native Q&A model and personal binding | [Native Q&A configuration](docs/en/CHATBI.md) |
| MCP clients, protocols, and tools | [MCP integration guide](docs/en/INTEGRATIONS.md) |
| Console grants, rules, masking, and audit | [User guide](docs/en/USER_GUIDE.md) · [Security boundaries](SECURITY.en.md) |
| Optional integration for existing SQLBot deployments | [SQLBot integration](docs/en/SQLBOT.md) · [Type 1 advanced assistant deployment](docs/en/v4.6.0-design.md#production-deployment-boundary) |
| Database capability tiers and evidence | [Website compatibility matrix](https://agentsql.cn/en/#compatibility) · [Database research and acceptance](docs/en/ecosystem-db-compat-research.md) |
| Offline install, upgrade, backup, and recovery | [Deployment guide](docs/en/DEPLOY.md) · [Operations guide](docs/en/OPERATIONS.md) |

“Registered,” “connection level,” “specified-version controlled read,” and “specified-scenario complete protection” are different database capability tiers. The website matrix retains per-database versions, topologies, and acceptance boundaries. A successful connection does not establish safe Q&A or vendor certification.

## Community and project

[Historical Releases](https://gitee.com/dbaer/agentsql/releases) · [CHANGELOG](CHANGELOG.en.md) · [Roadmap](ROADMAP.en.md) · [Issues](https://github.com/cuipengdba/agentsql/issues) · [Discussions](https://github.com/cuipengdba/agentsql/discussions) · [Contributing](CONTRIBUTING.en.md)

Current source is released under [Apache-2.0](LICENSE) with a [NOTICE](NOTICE). The license does not grant rights to the AgentSQL name or logo. Report unfixed vulnerabilities privately through [SECURITY.en.md](SECURITY.en.md); do not put real credentials or connection strings in public issues.
