# AgentSQL documentation

The current release is **v8.20.2**. See the [official release notes](https://gitee.com/dbaer/agentsql/releases/tag/v8.20.2), [three usage modes](PRODUCT_MODES.md), and [Agent Effective Access](v6.0.0-effective-access.md) for the current scope.

**Language:** [English](README.md) | [Simplified Chinese](../README.md)

| scene | current document |
| --- | --- |
| Native Q&A, independent MCP gateway, and combined use | [Three usage modes](PRODUCT_MODES.md) |
| Guided Q&A, metric comparisons and access retests | [Illustrated guide](qa-and-retests.md) |
| Connection checks and access review | [Open the illustrated review guide](access-review.md) |
| Compare queries, restricted requests and revocation across three channels | [Generate and read an access report](access-report.md) · [Configure Q&A single sign-on](chatbi-web-sso.md) |
| Install and complete the first controlled query | [Get started quickly](GETTING_STARTED.md) |
| Inspect Agent permissions and preview a ceiling | [Effective Access Center](v6.0.0-effective-access.md) |
| Connect a directory, offboard users, or issue an Agent workload key | [Identity lifecycle](v6.1.0-identity-lifecycle.md) |
| Restrict PostgreSQL column grants using tags | [Data tags](v6.2.0-data-tags.md) |
| Save 1–6 results from one Q&A conversation and present them in full screen | [Personal BI screen](v6.20.0-bi-screen.md) |
| Sign deployment snapshots and check the relationship between pre-upgrade, post-upgrade and recovery stages. | [Signed rollout evidence](v6.20.0-signed-rollout.md) |
| Extend scalar regression checks to compare bounded dimension and value pairs. | [Grouped Q&A regression checks](v6.19.0-grouped-regression.md) |
| Compare aggregates, dimensions, relationships and verified questions before publication or restore. | [Metric publication and restore review](v6.18.0-metric-review.md) |
| When wording differs from the verified question, confirm the fixed metric or return to free-form Q&A. | [Confirming metric intent](v6.17.0-metric-intent.md) |
| Find temporary access reviews by reviewer, status and ticket. Check the nearest deadlines first. | [Task grant review inbox](v6.16.0-approval-inbox.md) |
| Find policy and column associations by tag and distinguish current metadata from registrations needing review. | [Data tag impact inventory](v6.15.0-tag-impact.md) |
| Review the table, columns and revision in Policies before enrolling both output and reference rights for each PostgreSQL column. | [PostgreSQL column enrollment](v6.14.0-pg-column-enrollment.md) |
| Look up a PostgreSQL table after a revocation to identify remaining allow and deny policies, including wildcards. | [Reviewing remaining grants](v6.13.0-revocation-review.md) |
| Find agents, data sources and policies beyond the first page. Keep pending changes when filtering or paging in one scope. | [Finding policies at scale](v6.12.0-policy-navigation.md) |
| Review a partial policy submission | [Policy change receipts](v6.11.0-policy-receipts.md) · [HTTP 428](v6.10.1-policy-commit.md) |
| Check instances after upgrade and recovery | [Multi-instance upgrade and recovery checks](v6.10.0-rollout.md) |
| Check MySQL order totals | [MySQL single-table metrics](v6.9.0-mysql-metrics.md) |
| Correct a customer support tier | [PostgreSQL single-row repair plans](v6.8.0-customer-tier.md) |
| Receive signed audit archives | [Continuous audit archive intake](v6.7.0-audit-receiver.md) |
| Inspect task parameters and remaining results | [MCP task tool catalog](v6.6.0-task-tool-catalog.md) |
| Compare baseline and candidate Q&A models | [Q&A model regression](v6.5.0-model-regression.md) |
| Publish joined metrics and verified questions | [Joined metrics and verified questions](v6.4.0-managed-metric-questions.md) |
| Route time-limited task grants by risk | [Risk-based approvals and external tickets](v6.3.0-risk-approvals.md) |
| Console, permissions, approval, masking and auditing | [ User Manual](USER_GUIDE.md) |
| MCP protocol and client | [ Access Guide](INTEGRATIONS.md) |
| Logo and brand usage | [Brand logo](BRAND.md) |
| SQLBot access AgentSQL | [SQLBot integration](SQLBOT.md), [Type 1 advanced assistant deployment](v4.6.0-design.md#production-deployment-boundary) |
| Native data Q&A and identity migration | [Go Q&A service](CHATBI.md) |
| Deployment, upgrades, backup and recovery | [ Deployment Guide ](DEPLOY.md), [ Current Operation and Maintenance Manual ](OPERATIONS.md) |
| Identity authentication and personnel delegation | [Identity authentication](AUTHENTICATION.md) |
| Sensitive column discovery and drafting | [ Sensitive discovery ](DISCOVERY.md) |
| Notification outgoing and delivery | [Notification Guide](NOTIFICATIONS.md) |
| Local synthesis demo | [Demo Guide](DEMO.md) |
| Task-level temporary authorization | [Temporary read-only authorization](task-read-grants.md) |
| Architecture and Security Contracts | [Engineering Specifications](SPEC.md), [Safety Policy](../../SECURITY.en.md) |
| Issuance and signature verification | [ delivery process ](RELEASE_ROUTINE.md), [ issuance process ](RELEASE_PROCESS.md), [ asset list ](RELEASE_ASSETS.md) |
| Current release scope | [v8.20.2 official release notes](https://gitee.com/dbaer/agentsql/releases/tag/v8.20.2), [Three-mode delivery verification](v5.20.0-delivery-baseline.md), [Roadmap](../../ROADMAP.en.md) |

The English version is compared section by section with the same Chinese source document, retaining executable examples and historical evidence, without replacing the full text with an abstract. The operation and maintenance entrance of the current version is `OPERATIONS.md`.

## History

Versioned release notes, acceptance reports, designs, and performance records apply to the releases they name. Use the current guides above for installation and operations. Local paths and open items in historical reports reflect the date of each report.
