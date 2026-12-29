# AgentSQL Roadmap

**Language:** [English](ROADMAP.en.md) | [Simplified Chinese](ROADMAP.md)

> This article distinguishes between published, under development and follow-up directions. The functions, test results and planned dates on the development branch are not public version commitments; the official support scope is subject to the release notes and reviewable evidence of the corresponding version.

## Product positioning

AgentSQL combines an independent AI data Q&A agent and an independent MCP Server database security gateway. Q&A interprets questions and proposes SQL; the gateway decides controlled execution, masking and auditing. The MCP gateway can also serve other AI clients independently. The community edition follows the repository license; commercial delivery and SLAs require written agreement.

Default rejection is the prerequisite for each database adaptation. Connection or PG protocol compatibility does not equate to full production support, nor does it automatically qualify for PostgreSQL B2 column-level authorization or B5 cross-request transaction capabilities. Re-verification is required after changes to the vendor version, compatibility mode, driver, licensing, and deployment topology.

## v8.20.1 · Connection checks and access review

The current release is v8.20.1. Check sources, gateway and model configuration when Q&A fails. Give support a reference. After a role change, compare visible orders and revoked access across Q&A, MCP and BI against one plan. Review the connection in Agent Access Center. Choose a new hire, transfer or departure preset. Collect synthetic observations per database, review audits, compare rounds and export Chinese printable reports or JSON. Preflight skips inference. Access review cannot change grants. [Open the illustrated review guide](docs/en/access-review.md)

## Features and acceptance criteria for v8.11.0 through v8.20.0

The table preserves the scope and acceptance criteria for these ten versions.

| Version | Feature | Acceptance criteria |
| --- | --- | --- |
| v8.11.0 | In Agent access center → Effective access, select a data source to see the MCP-Hub identity mode, blocking checks and corrective steps. | Exercise direct, exchange and delegation with MySQL and PostgreSQL configurations. Clear stale results on selection changes, flag missing grants and never query business data. |
| v8.12.0 | Check a service list offline before deployment. Identify duplicate services, reused credential references, invalid addresses and mode mismatches. | Use the same rules in the CLI and sample. Report only entry positions and reasons, with a CI exit code. Perform no network requests or secret lookups. |
| v8.13.0 | Follow a request from the application through exchange and query audits with a correlation ID and per-stage timings. | Distinguish concurrent requests by the same employee, isolate tenants and omit SQL, tokens and business values from failure logs. |
| v8.14.0 | Connect several CAS applications to one gateway, each with a separate tenant, read-only Agent, audience and data source binding. | Retain single-application settings. Isolate identical usernames across services, disable one independently and reject duplicate bindings at startup. |
| v8.15.0 | Schedule overlapping application signing keys and track progress for each service during rotation. | Test overlap, retirement and rollback. Use explicit retirement dates, never file timestamps, for reminders. |
| v8.16.0 | Receive trusted logout and deactivation events so unexpired delegations stop working across replicas. | Test two replicas with a shared metadata store, duplicate and out-of-order events, and dependency failure. Signing in again restores only the new session. |
| v8.17.0 | Compare job roles across services and highlight expanded or reduced access, conflicts and unmapped roles before applying changes. | Test owner, regional manager and conflicting groups on both engines. Keep preview read-only and invalidate it when configuration changes. |
| v8.18.0 | Bring the existing Q&A account linking and deactivation CLI workflow into the admin console with per-entry review and receipts. | Flag ambiguous identities and directory failures. Reject stale previews and prevent automatic account merging or reactivation. |
| v8.19.0 | Let verified employees enter Q&A from the business application with single sign-on while retaining Q&A membership checks. | Test a first question, unlinked users, deactivation and workspace removal. Keep the existing administrator sign-in path. |
| v8.20.0 | Use `agentsqlctl doctor access-report` to compare synthetic order checks across Q&A, MCP and BI offline. | Check queries, restricted operations and revocation separately for each engine. For allowed Q&A and BI queries, check history before and after revocation. Distinguish planned differences, anomalies and unverified checks. |

**Using these features**　Review employee identities and personal connections, then compare each role’s access across channels. Run query and revocation checks with synthetic orders and pass the plan and observations to the [offline report command](docs/en/access-report.md).

**Scope and release criteria**　Include migration and rollback instructions for each version. Run execution changes against actual MySQL and PostgreSQL separately. Support for other databases stays unchanged. Each release requires CI on the same commit, signature checks, offline installation, upgrade and rollback on both architectures, verification of the static demo, GitHub, Gitee and images, plus backup and retention checks. Record customer CAS or MOVO testing separately.

## v8.20.0 · Check data access across Q&A, MCP and BI

An employee can read orders in Q&A. Which orders should they see in BI? Record synthetic order queries, restricted requests and revocation checks across Q&A, MCP and BI. The offline report separates planned differences from unexpected access, unexpected denials, mismatched order sets and unverified checks. Run agentsqlctl doctor access-report for each database to compare a local plan with observations. When Q&A or BI should allow the first query, include history checks before and after revocation. The command opens no database connections and changes no grants. The report reflects the supplied records. Run separate checks in your deployment. [Generate and read an access report](docs/en/access-report.md)

## v8.19.0 · Open Q&A from an enterprise portal

Employees can follow a portal link, sign in through corporate OIDC and open their linked Q&A account’s default workspace. The source picker shows only reviewed personal database connections they can currently access. Administrators enable HTTPS sign-in on the gateway and Q&A service after checking identities and personal bindings. The session lasts up to 30 minutes and cannot switch workspaces. Signing out ends only this Q&A session. Local administrator sign-in remains available. [Configure enterprise sign-in and personal bindings](docs/en/chatbi-web-sso.md)

## v8.18.0 · Review identity links and suspensions in Q&A

In Q&A, open Users → Review identity. Check one local member’s identity reference, workspaces and data sources before confirming the link. When an employee leaves, the suspension action appears only after all linked sources agree the employee is disabled. The preview lasts at most five minutes. Confirmation ends existing sessions across the account’s workspaces. Review duplicate names, ambiguous matches and directory errors manually. Linking adds no data privileges. Upstream reactivation does not automatically restore a suspended Q&A account. [Preview a change and verify the receipt](docs/en/chatbi-directory-review.md)

## v8.17.0 · Compare job scopes across two trusted CAS services

Two applications may both call a group `sales` while one limits orders to the salesperson and the other filters by region. In Agent Access Center → Effective access, compare application groups, row conditions and output columns to spot missing mappings and conflicts. The gateway checks the MySQL or PostgreSQL catalog without reading business rows or changing grants. Overlapping row conditions may require manual review. Compare again after configuration changes. Every live query still checks current identity and policies. [Compare job scopes using sample orders](docs/en/mcp-comparison.md)

## v8.16.0 · Send sign-outs and account changes to the MCP gateway

An employee signs in to the orders app on a phone and a laptop. Signing out on the phone leaves the laptop session active. Disabling the account ends both sessions. With session events enabled, the application sends signed notifications. Once the gateway commits an event to the shared metadata primary, each replica uses the new state at its next check. Reactivation requires a fresh login. Enable events per application for direct CAS or CAS exchange. The application must deliver notifications and retry until confirmed. Back up metadata and configuration before upgrading. Existing session state or receipts block automatic rollback of this migration. Keep the backup and have an administrator approve the recovery plan. [Set up session events in section 6](docs/en/mcp-hub.md)

## v8.15.0 · Rotate CAS application signing keys in batches

For an orders service running on several servers, set when the gateway starts accepting the new public key and retires the original. Both keys work during the overlap, so the team can switch one server at a time. Read an Effective access snapshot to see the phase and the last successful verification for each key. This applies to direct CAS and CAS exchange. At the deadline, assertions signed with the original key and tokens obtained with it expire. Verification times cover only the current gateway replica since startup. Check each application server and verify query results. [Rotate keys in section 5](docs/en/mcp-hub.md)

## v8.14.0 · Connect multiple CAS applications to one gateway

A sales portal and an operations system can share one gateway. Give each application its own read-only Agent and verification key, then configure the data source and group mapping. The same employee can see different rows in each application. Existing single-application settings still work. The list accepts 1 to 128 complete entries and cannot be combined with the single-application setting. Restart the gateway after changes. A disabled entry reserves its Agent to prevent fallback to ordinary delegation. [Configure two CAS applications](docs/en/mcp-cas-bridge.md)

## v8.13.0 · Trace an MCP call in the audit log

An employee ran the same orders query twice. Which call was slow? Copy the trace ID from an audit event in the MCP hub example. In Audit → More filters, find the credential issuance and subsequent queries. Use the call ID to isolate one request when queries share a credential. Direct CAS skips gateway issuance and uses one ID for both fields on each request. Preserve both response headers at the proxy. Network interruptions or early authentication failures may leave the application without IDs. Check the logs before taking further action. [Trace one call](docs/en/mcp-hub.md)

## v8.12.0 · Offline checks for MCP hub services

Use Node.js 24 to check service lists before rollout. Find duplicate names, reused credential references, invalid addresses and identity configuration errors. The checker reports entry numbers and reason codes, with exit codes for CI. The checker and reference adapter use the same rules. Supply credential references only and move custom fields out of the list before upgrading. The offline checker makes no network requests or secret lookups. Verify access and revocation online. [Run the example and check your list](docs/en/mcp-hub.md)

## v8.11.0 · MCP identity checks

Open Effective access in the Agent access center. Select a MySQL or PostgreSQL data source and read a snapshot to identify the applicable mode and find missing bindings, row rules or column grants. The card covers direct CAS, CAS exchange and user delegation. The eight checks read gateway settings and policy records without connecting to the business database or signing in to CAS. Test row visibility and revocation with different roles before rollout. [Review checks and corrective steps](docs/en/mcp-hub.md)

## v8.10.8 · MCP-Hub integrations by service

Keep existing CAS logins and choose authentication per service. The backend can exchange a single-use signed proof for a gateway JWT valid for up to 60 seconds. MySQL and PostgreSQL enforce current user and role scopes. Includes a backend reference adapter and isolated tests. Verify each service audience and credentials before deployment. Customer MOVO installations require separate integration testing. [Configure services, users and headers](docs/en/mcp-hub.md)

## v8.10.7 · Gateway-issued short-lived JWTs and public key rotation

Applications can verify the issuer, target resource and expiry of a short-lived token locally using a public key. The gateway checks current sessions and access on every request for MySQL and PostgreSQL. The default delegation format remains available. Opt-in JWTs last at most five minutes. The gateway keeps the private key and checks authorization online. [Configure signing, verification and rotation](docs/en/mcp-delegation-jwt.md)

## v8.10.6 · Linked identities and disablement

Reuse explicit gateway to Q&A bindings. After an administrator confirms the links, recheck access against gateway status. Preview changes before applying. No account merges by name or new grants. Ambiguous identities, connection failures and loss of one data source cannot trigger bulk disablement.

## v8.10.5 · CAS application integration

Reuse the verified CAS session in a trusted application. A short-lived signed assertion supplies the employee and group mappings for single-table queries without per-person gateway accounts. Verify no user replication, conflicting groups, changed codes, tenant isolation and revocation. [Integration guide](docs/en/mcp-cas-bridge.md)

## v8.10.4 · MySQL row access by user and bulk migration

Sales reps see their own orders and managers see their assigned region with the same query. The gateway verifies each HTTP MCP user and filters single-table MySQL or PostgreSQL queries. Import a CSV in Policies, preview each change and save the receipt for rollback. [CSV template and rollback guide](docs/en/mcp-row-access.md) · [Try the static example in Chinese](https://agentsql.cn/guide/mcp-rows/)

## v8.10.3 · MCP identity checks and bulk row permission migration

Use a CSV file to map existing roles and people to employee IDs and row scopes for one PostgreSQL table. Review each person’s access before applying. Sales reps and regional managers can use the same query and see different orders. [CSV template and rollback guide](docs/en/mcp-row-access.md) · [Try the static example in Chinese](https://agentsql.cn/guide/mcp-rows/)

## Reliability and enterprise access plan

Patches focus on regression testing. Enterprise access leads the next feature series. This table is a plan. See [release notes](https://github.com/cuipengdba/agentsql/releases) for delivered scope and test limits.

| Version | Work | Acceptance focus |
| --- | --- | --- |
| v7.20.1 | Console session confirmation | Check sign-in, MFA, expiry and profile errors with safe retry |
| v7.20.2 | Q&A sign-in recovery | Workspace startup, expired sessions and sign-in recovery |
| v7.20.3 | Workbook import checks | Distinguish format, size, sheet and save failures for CSV and XLSX |
| v7.20.4 | Source selection and previews | Prevent stale table or preview data and fix narrow search controls |
| v7.20.5 | File deletion status | Distinguish deletion errors, confirmed removal and list refresh failures |
| v7.20.6 | Single-sheet row counts | Check bounded counts, truncation, empty sheets and grants |
| v7.20.7 | Q&A error handling | Handle interruption, access denial, service errors and stale answers |
| v7.20.8 | Model diagnostics | Separate access, parameter, save and provider connectivity issues |
| v7.20.9 | Grant updates and revocation | Check serial saves, revision conflicts, grant removal and in-flight revocation |
| v7.20.10 | Report access and core regression | Recheck dashboards, exports, shares, revocation, Q&A, gateway and upgrades |
| v8.1.0 | Enterprise data access center | Batch access by user, role and department with optional descendants, row filters, preview, revocation and audit |
| v8.2.0 | Access templates and impact review | Reuse scope templates and review affected people and data before applying changes |
| v8.3.0 | Knowledge selection for Q&A | Select permitted knowledge bases and recheck access on history and switch |
| v8.4.0 | Query progress | Show verified stages and where requests failed |
| v8.5.0 | Executed SQL details | Distinguish proposed and executed SQL with permission-checked audit context |
| v8.6.0 | Query result cache | Scope cached results to identity and grants and invalidate them on changes |
| v8.7.0 | Governed cache sources | Read approved metric keys with explicit scope and freshness limits |
| v8.8.0 | Personal BI from Q&A | Turn permitted results into an editable personal dashboard |
| v8.9.0 | Share by link and QR code | Authenticate recipients and enforce expiry, current access and revocation |
| v8.10.0 | Enterprise BI catalog | Submit personal dashboards for approval, publish to menus, withdraw and retest |
| v8.10.1 | MCP row access by user and role | Limit delegated queries by user and role, then verify revocation and audit events |
| v8.10.2 | Excel import and first query | Check the gateway and permissions, initialize personal file queries and inspect managed PostgreSQL settings |

## v7.0.0–v7.20.0 mobile and web onboarding plan

This plan starts with v6.20.0. Each row is a target. The website continues to run only static sample screens. A customer HTTPS endpoint handles identities and audited queries. The phone holds no database password, Agent key or provider key.

| Version | Focus | Planned delivery | Acceptance |
| --- | --- | --- | --- |
| v7.0.0 | First question and setup | Android sign-in by QR or URL, instance confirmation, source selection, an audited answer and installation checks. Add a database guide and precise model errors to the web app. | Reject 100 locally, distinguish account, provider and network errors, and show only authorized results. |
| v7.1.0 | Device sessions and diagnostics | Lock, sign out and revoke a lost device. Identify missing bindings, grants and service failures in the setup wizard. | Ignore stale responses across workspaces. Members cannot inspect connection secrets. |
| v7.2.0 | Network recovery and connections | Check request status before retrying. Let administrators select, create and test PostgreSQL or MySQL connections through the gateway. | No duplicate query on retry. Failed connections grant no access. Database credentials stay in the gateway. |
| v7.3.0 | History and binding | Continue desktop conversations. Preview effective access for a user, read-only Agent, source and columns before binding. | Reject cross-tenant, expired, repeated or excessive grants. Hide old results after revocation. |
| v7.4.0 | Metric review and onboarding pilot | Confirm metric definitions and time windows. Complete the supported web flow from connection to first question and revocation without hand-editing server files. | Cancel without executing. Test two distinct access scopes and correlate audit records. |
| v7.5.0 | Charts and details | Show indicators, trends, bars and precise values in a scrollable table. | Distinguish nulls, truncated rows, units and high-precision values. |
| v7.6.0 | Personal BI | Display one to six cards, rechecking access on each open and refresh. | Clear the entire view on revoked access and suppress stale responses. |
| v7.7.0 | Create a dashboard | Select audited results in one conversation, rename and reorder cards, then reopen on desktop. | Store configuration and references only. Prevent duplicate creation and lost edits. |
| v7.8.0 | Android enterprise delivery | Ship a signed APK, checksums and upgrade guide. Begin an invited iOS pilot. | Test installation, upgrade, recovery and server compatibility on physical devices. |
| v7.9.0 | Controlled sharing | Invite workspace members to a dashboard. Requery with the viewer’s identity. | A link grants no access. Verify region isolation and rejection across tenants. |
| v7.10.0 | Single sign-on | Pilot OIDC and link stable subjects independently to Q&A and gateway identities. | Never merge accounts by name or email. Revoke both sessions on offboarding. |
| v7.11.0 | Read-only approval inbox | Use an independent gateway session to show eligible tasks, risks, expiry and tickets. | Reject Q&A tokens, self-approval and stale eligibility. |
| v7.12.0 | iOS enterprise delivery | Target distribution on supported devices, compatibility guidance and update instructions. | Verify signing, installation, login, lock and network switching on physical iPhones. |
| v7.13.0 | Temporary task requests | Preview the requested Agent, source, ticket, purpose and lifetime. | Enforce the current policy ceiling and distinguish submission from authorization. |
| v7.14.0 | Standard approval | Reauthenticate to approve or reject a request, then display its receipt. | Two devices produce one decision. Check the receipt after losing a response. |
| v7.15.0 | High-risk review | Require two independent reviewers and show budgets, issuance and expiry. | One user cannot count twice. Changes stop stale requests. No credential issuance on mobile. |
| v7.16.0 | Emergency revocation | Revoke a specific grant and review remaining paths and related audit records. | The revoked task stops. Explain independent remaining permissions. |
| v7.17.0 | Metric subscriptions | Execute approved metrics under individual budgets, with thresholds and quiet periods. | Stop on revoked access or definition changes. Deduplicate and distinguish missing data from zero. |
| v7.18.0 | Daily briefing | Generate reproducible figures and optional narrative with definitions and audit references. | Handle a zero denominator and model failure without inventing figures. |
| v7.19.0 | Agent alerts | Show denials, expiring grants and abnormal request volumes to authorized operators. | External notifications default off. Keep values and credentials off lock screens. Recheck access when opening. |
| v7.20.0 | Fleet deployment | Manage minimum versions, device inventory, staged upgrades and supported rollback. | Exercise recovery in two isolated installations and verify legacy MCP, Q&A, dashboards and approvals. |

The v7.0.0 Android pilot collects user feedback after release. Automation is reported separately. Sign-in and the first query on a physical Android device remain unverified. By v7.4.0 at least four out of five first-time users should complete that flow in three minutes on a prepared installation. Enterprise distribution requires device, signing and upgrade evidence. A simulator cannot establish device acceptance.

## v6.11.0–v6.20.0 development plan

This plan starts with an administrator who needs to know which permissions actually changed after a partial submission. The next milestones connect policy inspection, controlled Q&A and upgrade recovery. Each row describes a target. Only published releases count as delivered.

| Version | User task | Delivery | Key checks |
| --- | --- | --- | --- |
| v6.11.0 | Policy change receipts | Show individual outcomes and keep only unattempted changes for review. | On a conflict or lost response at item two, never replay item one or send item three. Clear the receipt when switching scope. |
| v6.12.0 | Finding policies at scale | Navigate agents, data sources and policies beyond the first page while keeping a scoped review queue. | Reach item 101, keep pending items across pages and ignore late responses from a previous scope. |
| v6.13.0 | Reviewing remaining grants | Check which allow and deny policies still match a specific PostgreSQL table in one metadata snapshot. | Cover wildcards, deny precedence, no matches, missing privileges and size limits without executing SQL. |
| v6.14.0 | PostgreSQL column enrollment | Review column bindings and revisions through the existing enrollment API in the policy console. | Use a real PostgreSQL instance to check enrollment, stale revisions and preservation of structured policies. |
| v6.15.0 | Data tag impact inventory | Group tagged columns by policy and flag stale registrations for review. | Isolate workspaces, surface stale or oversized results and perform no writes during inspection. |
| v6.16.0 | Task grant review inbox | Find pending reviews by actor and state, including deadlines and ticket references. | Cover duplicate review, role changes and expiry. Keep SQL out of the list. |
| v6.17.0 | Confirming metric intent | Ask whether to use a fixed metric or return to a free-form question when the wording differs. | Extra date conditions cannot be silently ignored. Cancellation must send no question. |
| v6.18.0 | Metric publication and restore review | Compare aggregates, dimensions, relationships and verified questions before publication or restore. | Block stale or unsaved drafts and show differences before restoring a revision. |
| v6.19.0 | Grouped Q&A regression checks | Extend scalar regression checks to compare bounded dimension and value pairs. | Test duplicates, missing groups, precision, truncation and denials without disclosing raw results in summaries. |
| v6.20.0 | [Personal BI screen](docs/en/v6.20.0-bi-screen.md) and [signed rollout evidence](docs/en/v6.20.0-signed-rollout.md) | Build a screen from 1–6 results in one conversation. Sign deployment snapshots and check the relationship between pre-upgrade, post-upgrade and recovery stages. | Rerun queries under current permissions and clear the screen if a read fails. Reject incorrect keys, tampering, mixed deployments and reordered stages. Identify legacy evidence as unverified. |

Each release uses the previous official package as its upgrade baseline. Require exact-commit CI, signed archives, offline installation, upgrade and rollback on both architectures, public download checks and a static website demo. Database and identity support remains limited to verified paths.

## v6.0.0–v6.10.0 milestones

| Version | Target |
| --- | --- |
| v6.0.0 | Agent Effective Access Center, current configuration and ceiling previews |
| v6.1.0 | Enterprise identity lifecycle, directory sync, and Agent credentials |
| v6.2.0 | Data tags, row and column policies, and policy change validation |
| v6.3.0 | Risk-routed approvals, time-limited access, and external tickets |
| v6.4.0 | Multi-table metrics, dimensions, and verified questions |
| v6.5.0 | Q&A evaluation and model-change regression checks |
| v6.6.0 | MCP data tools, parameter scopes, budgets, and revocation |
| v6.7.0 | Continuous audit reconciliation, external delivery, and export governance |
| v6.8.0 | Pilot for bounded PostgreSQL data correction templates |
| v6.9.0 | Governed MySQL Q&A and common workbench tasks |
| v6.10.0 | Multi-node deployment, upgrade, and recovery for all three modes |

## Version status

| version | Status | confirmed or target range |
| --- | --- | --- |
| v6.10.1 | [Released](https://github.com/cuipengdba/agentsql/releases/tag/v6.10.1) | [Policy submission fix](docs/en/v6.10.1-policy-commit.md) |
| v6.0.0 | [Released](https://github.com/cuipengdba/agentsql/releases/tag/v6.0.0) | [Agent Effective Access Center](docs/en/v6.0.0-effective-access.md) |
| v5.20.0 | [Released](https://github.com/cuipengdba/agentsql/releases/tag/v5.20.0) | [Three-mode delivery verification](docs/en/v5.20.0-delivery-baseline.md) |
| v5.1.0 | [Released](https://github.com/cuipengdba/agentsql/releases/tag/v5.1.0) | [Temporary grant inventory and diagnostics](docs/en/v5.1.0-design.md) |
| v5.0.0 | [Release page](https://github.com/cuipengdba/agentsql/releases/tag/v5.0.0) | [Agent Access Center](docs/en/v5.0.0-agent-access.md) with a workspace access ceiling, temporary grants, revocation, and audit. |
| v4.26.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0)) | File import, exact query results and per-measure chart units. [Usage guide](docs/en/v4.26.0-query-guide.md) · [Acceptance and limits](docs/en/v4.26.0-acceptance.md). |
| v4.25.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.25.0)) | Authorized source ranking, follow-up context and index recovery. [Usage guide](docs/en/v4.25.0-query-guide.md) · [Acceptance and limits](docs/en/v4.25.0-acceptance.md). |
| v4.24.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.24.0)) | Provider model discovery and workspace model settings. [Usage guide](docs/en/v4.24.0-query-guide.md) · [Acceptance and limits](docs/en/v4.24.0-acceptance.md). |
| v4.23.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.23.0)) | Local model reliability and the Q&A matrix. [Usage guide](docs/en/v4.23.0-query-guide.md) · [Acceptance and limits](docs/en/v4.23.0-acceptance.md). |
| v4.22.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.22.0)) | Type 1 assistants and third-party HTTPS catalogs. [Usage guide](docs/en/v4.22.0-query-guide.md) · [Acceptance and limits](docs/en/v4.22.0-acceptance.md). |
| v4.21.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.21.0)) | Governed MySQL onboarding, enrollment and Q&A. [Usage guide](docs/en/v4.21.0-query-guide.md) · [Acceptance and limits](docs/en/v4.21.0-acceptance.md). |
| v4.20.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.20.0)) | Save and share governed dashboards from Q&A. [Usage guide](docs/en/v4.20.0-query-guide.md) · [Acceptance and limits](docs/en/v4.20.0-acceptance.md). |
| v4.19.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.19.0)) | Analysis of governed query results. [Usage guide](docs/en/v4.19.0-query-guide.md) · [Acceptance and limits](docs/en/v4.19.0-acceptance.md). |
| v4.18.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.18.0)) | Standalone MCP Server, basic assistant, and Type 4 page embedding. [Usage guide](docs/en/v4.18.0-query-guide.md) · [Acceptance and limits](docs/en/v4.18.0-acceptance.md). |
| v4.17.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.17.0)) | Governed PostgreSQL onboarding, credential rotation, and managed CSV/XLSX. [Usage guide](docs/en/v4.17.0-query-guide.md) · [Acceptance and limits](docs/en/v4.17.0-acceptance.md). |
| v4.16.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.16.0)) | Governed Q&A with row and column access, masking and concurrent isolation. [Usage guide](docs/en/v4.16.0-query-guide.md) · [Acceptance and limits](docs/en/v4.16.0-acceptance.md). |
| v4.15.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.15.0)) | Two-table joins and business context. [Usage guide](docs/en/v4.15.0-query-guide.md) · [Acceptance and limits](docs/en/v4.15.0-acceptance.md). |
| v4.14.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.14.0)) | Native single-table filtering, grouping, sorting and limits. Selection across 128 authorized tables with cold and warm verification. [Usage guide](docs/en/v4.14.0-query-guide.md) · [Acceptance and limits](docs/en/v4.14.0-acceptance.md). |
| v4.13.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.13.0)) | Dimensions, multiple-measure charts and defaults for independent Q&A; fixed same-package score 8/25. Unprovable empty-string numeric fields retain tables. [Acceptance and limits](docs/en/v4.13.0-acceptance.md). |

<details>
<summary>Historical releases and original acceptance (archive)</summary>

| version | Status | confirmed or target range |
| --- | --- | --- |
| v0.4.0 | Published | PostgreSQL B2 column-level authorization, B5 session transactions, audit chain, dual-architecture delivery and MCP basic capabilities. |
| v0.5.0、v0.5.1 | Published | Identity and tenant management, database adaptation, and authentic database verification of specified versions of domestic databases; see the corresponding release notes for each boundary. |
| v0.6.0 | Published | Approval archiving and single execution, management console and access wizard, restricted read-only adaptation of Vastbase G100 Build 9 PG mode; see [v0.6.0 release notes ](docs/en/release-notes-v0.6.0.md). |
| v0.6.1 | Released (2026-10-16; [ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v0.6.1)) | Fix v0.6.0 PostgreSQL metadata/audit branch management audit routing as a verifiable fallback baseline after upgrading this topology to v0.7.0; does not change the schema or database support range. The isolation rollback retest with the two official versions of the package must be completed before the release of v0.7.0; specific production deployment requires target environment acceptance. |
| v0.7.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v0.7.0)) | Stateless MCP new protocol entry, task-level temporary read-only authorization, migration pre-check and upgrade recovery, access and operation and maintenance diagnosis, and three domestic database specified version returns; for the scope, see the [ release note ](docs/en/release-notes-v0.7.0.md). |
| v0.8.0 | Published | Task authorization application/unknown person approval/one-time collection, authorization ID audit association, MCP Inspector new and old entrance real calls, access troubleshooting, and DM8, KingbaseES, Vastbase bounded regression and v0.7 upgrade recovery; see [ acceptance record ](docs/en/v0.8-acceptance.md). |
| v0.9.0 | Published | Task Key result budget, management audit delivery status and policy offline pre-check; see [ release note ](docs/en/release-notes-v0.9.0.md). |
| v1.0.0 | Published | Column policy failure closure, optional MCP personnel delegation, operation and maintenance explanation and complete delivery chain; for scope and threshold, see [ official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.0.0) and [ acceptance record ](docs/en/v1.0-acceptance.md). |
| v1.1.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.1.0)) | Dual identity is extended to B5 session and approval closed loop, individual token revocation and login current limit; see [ acceptance record ](docs/en/v1.1.0-acceptance.md). |
| v1.2.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.2.0)) | MCP OAuth/OIDC standard interoperability and actual measurement of old and new protocols; see [ acceptance record ](docs/en/v1.2.0-acceptance.md). |
| v1.3.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.3.0)) | MySQL 8.0/8.4 provable single-table InnoDB SELECT column strategy subset and failure closure; see [ acceptance record ](docs/en/v1.3.0-acceptance.md). |
| v1.4.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.4.0)) | PostgreSQL multi-gateway shared login attempt budget, dual-node audit failure and recovery; see [ acceptance record ](docs/en/v1.4.0-acceptance.md). |
| v1.5.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.5.0)) | In-depth acceptance of designated instances of Dameng DM8 Pack3, KingbaseES V9R1C10 PG mode and Vastbase G100 Build 9 PG mode; the official website and public network Demo are directly updated from v1.0.0 to v1.5.0. For the scope and unverified items, see [ acceptance record ](docs/en/v1.5.0-acceptance.md). |
| v1.6.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.6.0)) | Complement the masking re-inspection after independent audit library failure, lock wait timeout, client cancellation and recovery for designated instances of Dameng, KingbaseES and Vastbase; see [ acceptance record ](docs/en/v1.6.0-acceptance.md). |
| v1.7.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.7.0)) | KingbaseES V9R1C10 PG mode specifies certificate verification, certificate and credential rotation for the instance; HighGo HighGo 9.0.10 PG mode bounded read-only path. Dameng's verifiable TLS and formal active-standby switching have not yet been verified; see [ for official release and acceptance of ](docs/en/v1.7.0-release-evidence.md), [Dameng and KingbaseES for acceptance of ](docs/en/v1.7.0-dm-kingbase-depth-acceptance.md), and [High for acceptance of ](docs/en/v1.7.0-acceptance.md). |
| v1.8.0 | Published | Vastbase G100 V3.0 Build 9 PG mode specified instance's `verify-full`, certificate and credential rotation and MCP Inspector / Dify true call re-inspection; formal dual-architecture assets, upgrade recovery, GHCR, official website and Demo acceptance see [ release evidence ](docs/en/v1.8.0-release-evidence.md). Temporary permission does not mean formal permission and acceptance of active/standby switchover. |
| v1.9.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.9.0)) | Dify / MCP Inspector access instructions, target SQL offline interpretation, real call audit positioning; official assets, upgrades, GHCR, official website and Demo see [ release evidence ](docs/en/v1.9.0-release-evidence.md). The completion rate of the first access task for real customers has not been obtained. |
| v2.0.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.0.0)) | Fixed dual-gateway Kubernetes deployment and PostgreSQL single-list policy management terminal registration; official assets, dual nodes, upgrade recovery, GHCR, official website and Demo see [ release evidence ](docs/en/v2.0.0-release-evidence.md). No downtime rolling upgrades or arbitrary horizontal expansion are promised. |
| v2.1.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.1.0)) | YashanDB 23.4.1.109 specifies the minimum privilege account of the specified instance, real HTTP MCP, masking, R010, independent persistent auditing and fault shutdown; for scope and unverified items, see [ acceptance record ](docs/en/v2.1.0-acceptance.md), and for formal delivery, see [ release evidence ](docs/en/v2.1.0-release-evidence.md). |
| v2.2.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.2.0)) | Oracle AI Database 26ai Free, `FREEPDB1`, server `23.26.3.0.0` specified instance's controlled read-only MCP, minimum permissions, masking, R010, persistent auditing and fault shutdown; see [ acceptance record ](docs/en/v2.2.0-acceptance.md) and [ official release evidence ](docs/en/v2.2.0-release-evidence.md). Commercial editions, pre-execution plans, and full production support are not verified. |
| v2.3.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.3.0)) | SQL Server 2025 Developer specifies strict TLS, least privilege HTTP MCP, narrow SELECT, R010, masking, persistent auditing, dual clients, and fail-close for Linux x86_64 instances; see [ candidate acceptance ](docs/en/v2.3.0-acceptance.md) and [ official release evidence ](docs/en/v2.3.0-release-evidence.md). Other editions, Windows/Always On, Production Certificate Rotation, and Full Production Support are not verified. |
| v2.4.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.4.0)) | openGauss Community Edition 7.0.0 LTS specifies the built-in independent type, strict TLS, narrow single table SELECT, real MCP and fault closure; formal assets, upgrade recovery, GHCR, official website and Demo acceptance see [ release evidence ](docs/en/v2.4.0-release-evidence.md). Other versions, active and backup, and full production support have not been verified. |
| v2.5.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.5.0)) | MongoDB 7.0.43 specifies single-instance Agent-level collection/field controlled read-only, strict TLS, masking, persistent auditing and fault shutdown; for official assets, upgrade recovery, GHCR, official website and Demo acceptance, see [ release evidence ](docs/en/v2.5.0-release-evidence.md). Replica sets, sharding, writes, and full production support are not verified. |
| v2.6.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.6.0)) | Redis 8.2.9 / Valkey 8.1.10 specifies Agent-level precise key controlled reading of TLS/ACL single instance; real database, dual client, masking, persistent audit, fault shutdown, official assets, previous version upgrade recovery, GHCR, official website and Demo acceptance. See [ release evidence ](docs/en/v2.6.0-release-evidence.md). Other versions, Cluster/Sentinel and full production support are not verified. |
| v2.7.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.7.0)) | ClickHouse 26.8.31.2 Specifies controlled query of single-node native TLS, official assets, real database, dual client, upgrade recovery, GHCR, official website and Demo. For acceptance, see [ release evidence ](docs/en/v2.7.0-release-evidence.md); full production support has not been verified. |
| v2.8.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.8.0)) | Milvus 2.6.25 specifies single-node TLS controlled vector retrieval, official assets, real database, dual client, upgrade recovery, GHCR, official website and Demo. For acceptance, see [ release evidence ](docs/en/v2.8.0-release-evidence.md); cluster and full production support have not been verified. |
| v2.9.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.9.0)) | Tenant policy package, alien review, table-level atomic application, conservative offline playback, approval baseline drift prompt and external signature audit witness; formal assets, upgrade recovery, GHCR, official website and Demo acceptance see [ release evidence ](docs/en/v2.9.0-release-evidence.md). The database adaptation level is not expanded. |
| v3.0.0 | Released ([ Official Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.0.0)) | Unified capability catalog of 30 registered databases, read-only delivery diagnosis, reviewable MCP synthesis scenario acceptance; formal asset, upgrade recovery, GHCR, official website and Demo acceptance see [ release evidence ](docs/en/v3.0.0-release-evidence.md). No new database drivers or full production support statements will be added. |
| v3.0.1 | Published | The Chinese and English portals of the official website, GitHub project documents and Web console, and the scrolling of the console menu are fixed; the database support range is not changed. See [ design ](docs/en/v3.0.1-design.md), [ release notes ](docs/en/release-notes-v3.0.1.md) and [ release record ](docs/en/v3.0.1-release-evidence.md). |
| v3.0.2 | Released | Full Chinese and English documentation, current operation and maintenance portal, SQLBot v1.10.2 PostgreSQL execution layer adaptation, light-colored navigation and unified logo; see [ release notes ](docs/en/release-notes-v3.0.2.md) and [ acceptance record ](docs/en/v3.0.2-acceptance.md). |
| v3.1.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.1.0)) | SQLBot v2 ordinary logged-in user bindings, PostgreSQL business integration, read approval continuation and bilingual mapping management; see [design](docs/en/v3.1.0-design.md), [acceptance](docs/en/v3.1.0-acceptance.md) and [release evidence](docs/en/v3.1.0-release-evidence.md). Read approvals still fail closed with B2 enabled. |
| v3.2.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.2.0)) | PostgreSQL B2 read approvals with live column authorization, SQLBot MySQL model-generated queries, policy impact preview, and derived-result protection; see [acceptance](docs/en/v3.2.0-acceptance.md) and [release evidence](docs/en/v3.2.0-release-evidence.md). |
| v3.3.0 | Released ([GitHub Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.3.0)) | Verified TLS, query subset, scan cost, bounded load, and recovery for a pinned Dameng build; see the [design](docs/en/v3.3.0-design.md), [acceptance](docs/en/v3.3.0-acceptance.md), and [release evidence](docs/en/v3.3.0-release-evidence.md). |
| v3.4.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.4.0)) | Restricted single-table SELECT column authorization on Kingbase with writes closed; pinned Vastbase types, physical scans, verified TLS, revocation and recovery, with B2 columns still closed. See [acceptance](docs/en/v3.4.0-acceptance.md) and [release evidence](docs/en/v3.4.0-release-evidence.md). |
| v3.4.1 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.4.1)) | Historical and live management audit SSE events are filtered by authenticated tenant; no database schema or support-scope change. See the [fix notes](docs/en/release-notes-v3.4.1.md) and [release evidence](docs/en/v3.4.1-release-evidence.md). |
| v3.5.0 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.5.0)) | Three stateless gateways, cross-gateway audit replay, single-node and database fail-closed behavior, paired-backup rollback, and bounded capacity checks. The official example disables B5 sessions; mixed-version B2 rolling upgrades are unsupported. See the [design](docs/en/v3.5.0-design.md), [acceptance](docs/en/v3.5.0-acceptance.md), and [release evidence](docs/en/v3.5.0-release-evidence.md). |
| v3.6.0 | Released ([GitHub Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.6.0)) | Signed transfer of simple table policies, reliable Webhooks from committed audit events, and audit archive checkpoint-chain verification; see the [design](docs/en/v3.6.0-design.md), [acceptance](docs/en/v3.6.0-acceptance.md), and [release evidence](docs/en/v3.6.0-release-evidence.md). |
| v3.7.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.7.0)) | Bounded MongoDB reads and replica sets; Redis/Valkey Hash field authorization and Sentinel validation. See [acceptance](docs/en/v3.7.0-acceptance.md) and [release evidence](docs/en/v3.7.0-release-evidence.md). |
| v3.8.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.8.0)) | Specified ClickHouse analysis query budgets and Milvus scalar filters with row-level tenant scope; see [design](docs/en/v3.8.0-design.md), [acceptance](docs/en/v3.8.0-acceptance.md), and [release evidence](docs/en/v3.8.0-release-evidence.md). |
| v3.9.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.9.0)) | Certificates, plan budgets, queries and failure recovery on specified Oracle and SQL Server single instances; see [acceptance](docs/en/v3.9.0-acceptance.md) and [release evidence](docs/en/v3.9.0-release-evidence.md). |
| v4.0.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.0.0)) | The original ten-release plan is complete: local verification of 15 assets, offline transport, minimal diagnostics, six upgrade/restore paths and bilingual maintenance guidance; see [acceptance](docs/en/v4.0.0-acceptance.md) and [release evidence](docs/en/v4.0.0-release-evidence.md). No expansion of database support tiers or fixed LTS/SLA commitment. |
| v4.4.0 | Released | Accepted independent ChatBI workspace, account, datasource table selection, and remarks capabilities; see the [release notes](docs/en/release-notes-v4.4.0.md). |
| v4.5.0 | Released ([GitHub Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.5.0)) | Independent controlled Q&A and MCP Server gateway, pinned local embedding model, accepted original MCP/basic-assistant/page-embed paths, and signed offline delivery. See the [release notes](docs/en/release-notes-v4.5.0.md) for boundaries; this does not claim full SQLBot Community parity. |
| v4.6.0 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.6.0)) | Bounded Type 1 advanced assistant and third-party catalog integration with operator registration, certificate and origin binding, mapping to currently authorized gateway aliases, and an isolated assistant service. See the [release notes](https://github.com/cuipengdba/agentsql/releases/tag/v4.6.0) and [design contract](docs/en/v4.6.0-design.md) for the verified scope. |
| v4.7.0 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.7.0)) | Verified bounded built-in role qualifiers over explicit workspace user sets and nonempty allowlist metadata; the allowlist never exempts row or column restrictions. See the [release notes](https://github.com/cuipengdba/agentsql/releases/tag/v4.7.0) and [design contract](docs/en/v4.7.0-design.md) for tested limits. |
| v4.8.0 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.8.0)) | Operator-only private datasource binding rotation and bounded original-client paths. Read-only management-page loading is not complete operation parity; real cloud inference and production-scale p95 remain unverified. See the Release and [design contract](docs/en/v4.8.0-design.md). |
| v4.8.1 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.8.1)) | Fixes concurrent index-budget fallback for 128 authorized tables while denying access after authorization changes. It retains the bounded v4.8.0 support scope; the originally planned broad coverage remains incomplete. |
| v4.9.0 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.9.0)) | Fixes a reproducible short SQLite writer-lock identity-audit timeout and adds safe prewarm failure classes. The signed package passed bounded cold/warm Q&A, history revocation, failure closure, and dual-architecture offline acceptance with 128 synthetic tables, a real model, and PostgreSQL. Strict fixed 25-scenario baseline: 2/25. A 6-way identity probe hit a 15-second client timeout and is not claimed as high-concurrency acceptance. |
| v4.10.0 | Released ([official Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.10.0)) | Bounded real paths for authorized single-table filtering, grouping, ordering, and limiting; same-table follow-up; the unchanged original Q&A page, MCP SDK, basic assistant, and Type 4 embedding. The frozen 25-scenario contract passes Q1, I1, and H1: 3/25. Positive slices do not replace complete positive and negative acceptance. |
| v4.11.0 | Released ([formal Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.11.0)) | Fixed conversation-deletion and history-export races; rechecked signed-package real-model queries, restarted history and basic/page embedding slices. The strict fixed matrix remains 3/25. See release notes for evidence and limits. |
| v4.12.0 | Released ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.12.0)) | Post-receipt authorization checks, native history/download fencing, and same-package history/export/lifecycle acceptance; frozen matrix 6/25. [Evidence](docs/en/v4.12.0-acceptance.md). |

</details>

## v3.1.0 design and acceptance scope

The user's 2026-10-23 instruction authorizes sequential delivery of ten releases from v3.1.0 through v4.0.0; v3.1.0 has now been formally delivered. The original plan numbered the tenth release v3.10.0; its enterprise delivery and long-term maintenance scope now belongs to v4.0.0. The table below retains this release's design and acceptance targets; actual delivery is documented in the [release evidence](docs/en/v3.1.0-release-evidence.md). See also the [design](docs/en/v3.1.0-design.md), [acceptance](docs/en/v3.1.0-acceptance.md) and [upgrade guide](docs/en/v3.1.0-upgrade.md).

| Feature | v3.1.0 scope | Required release evidence |
| --- | --- | --- |
| SQLBot business integration | Official v1.10.2, ordinary logged-in users, PostgreSQL and real model questions; installer checks version and source hashes | Real SQLBot, model and database complete natural-language queries, tables and selected charts; embedded assistant / ask-token and unvalidated charts are excluded |
| Workspace and human mappings | Bilingual tenant-scoped console maps workspaces, datasources and SQLBot users to existing humans and dedicated readonly Agents | Cross-tenant, cross-user and cross-workspace negative tests; exact large integer IDs; permission requirements and auditing |
| Credentials and revocation | Separate connector credential shown once and stored only as a hash; independent Agent Key; two-minute purpose-restricted human token | Rotation, disablement, deletion, revision changes and human revocation reject subsequent calls; no secret disclosure |
| Schema and query governance | Permission-filtered metadata reaches the model; readonly queries for the selected datasource pass existing authorization, masking and audit | Unauthorized fields never reach the model; denials trigger no automatic SQL rewrite; failures never fall back to direct database access |
| Readonly approval continuation | Explicit user request; original human and Agent resume the sealed SQL once after approval | Identity substitution, SQL changes, expiration, revocation and replay are denied; persistent audit is correlated |
| Configuration and diagnostics | v2 export contains only the endpoint, mappings and environment variable names; configuration checks are distinguished from live query validation | No Key or connector credential in export; conflicting environment names rejected; real browser operations with multiple user mappings |
| Upgrade and delivery | Combined schema 23→24, separate metadata 22→23, audit remains 6; official builds use Go 1.26.10 | Fresh databases, both upgrade topologies and complete backup restoration; Go/Web/Python/docs and CI, signed dual-architecture assets, GHCR, website and public Demo all pass |

## v3.1.0 release gates

1. Automated and real integration evidence covers management permissions, tenant and human isolation, credential lifecycle, expired and stale tokens, and audit fail-closed behavior.
2. Ordinary SQLBot requests, model threads, schema discovery and approvals use the same authenticated human. Missing context is rejected; model or browser self-declared identity is not accepted.
3. Fixed-version real model business scenarios pass. Successful configuration diagnostics or simulated SQL responses do not replace business acceptance. Legacy v1 configuration retains only its previous workspace-level compatibility boundary.
4. Migration and restoration separately cover combined and split storage. Old binaries must not open the new schema; rollback restores the complete matching backup set.
5. Mark the version released only after sealed-commit CI, official signatures, public images, website, Live Demo and public smoke tests pass. Existing database support tiers are unchanged.
## Development plan for v5.1.0 through v5.10.0

v5.0.0 shipped the workspace access ceiling, temporary grants, revocation, and audit. The next releases help administrators inspect grants and the effect of policy changes, then extend identity, Q&A, audit evidence, and delivery. Planned entries describe development targets. Each release's verification defines its published support.

| Version | Main work | Dependencies and release checks |
| --- | --- | --- |
| v5.1.0 | **Temporary grant inventory and diagnostics**. The server distinguishes revoked, expired, exhausted and paused grants, and reports unavailable identities or data sources. The console can filter by status. | Builds on v5.0.0 grants and audit. Verify denials for regular members and cross-tenant reads, changes after pause or resumption, and compatibility with older grants. |
| v5.2.0 | **Permission change preview**. Compare proposed and current policy, show affected Agents, data sources, and objects, and record the revision used for approval. | Depends on the v5.1.0 inventory boundaries. Verify confirmation for broader access, invalidation after revision drift, and failure without a policy write. |
| v5.3.0 | **Enterprise identity and offboarding**. Build on OAuth/OIDC with organizational mapping, account suspension, and credential revocation workflows. | Depends on scoped and versioned permissions. Verify identity reassignment, cross-workspace isolation, denial for old sessions, and behavior during a directory outage. |
| v5.4.0 | **Governed Q&A metrics**. Add reusable metric definitions with release and rollback controls. Q&A and dashboards can show the definition in use. | Depends on authorized SQL and model execution. Check metric consistency, reader grants, revocation, and historical changes with a real local model and PostgreSQL. |
| v5.5.0 | **Tiered approvals and time-bound exceptions**. Add configurable approval stages with a separate approver, limited activation, and an event timeline for high-risk access. | Depends on policy revisions and identity governance. Verify duplicate submission, self-approval, timeouts, revocation, and replay rejection after a change. |
| v5.6.0 | **Verifiable audit delivery**. Export evidence by workspace and time range, support independent signature verification, and reconcile external archives. | Depends on stable grant and approval IDs. Verify export isolation, secret filtering, gaps and reordering, and recovery after an archive failure. |
| v5.7.0 | **Database capability verification**. Extend evidence for column permissions and two-table queries within the supported MySQL 8.4 scope, and report boundaries in the capability matrix. | Verify object identity changes, revocation, masking, and audit with the specified version and driver. Publish support for scenarios that pass. |
| v5.8.0 | **Multi-instance operation and failure isolation**. Improve shared quotas, topology health, control-plane recovery, and repeatable load measurements. | Depends on audit reconciliation and verified database paths. Retest cross-node revocation, workspace isolation, and fail-closed behavior under pressure. |
| v5.9.0 | **Offline delivery and recovery rehearsal**. Improve independent signature verification, preflight, two-architecture upgrade and rollback guidance, and multi-instance recovery instructions. | Depends on the v5.8.0 topology. Test offline install, upgrade from the prior formal release, recovery after failure, and backup restore. |
| v5.10.0 | **Production delivery baseline**. Exercise identity, grants, approval, Q&A, MCP, audit, and recovery together, with repeatable operational checks. | Depends on evidence from the preceding nine releases. Publish a support matrix based on coverage. Live customer pilots require separate authorization. |

After the [release checks](docs/en/RELEASE_ROUTINE.md) pass, update the official website, publish the GitHub release, and update Gitee as the mirror for mainland China. Compare commits, tags, and release notes across both repositories and check the public website and demo. Verify mirrored downloads and link to the original GitHub downloads for assets exceeding Gitee's quota.

## v5.11.0 to v5.20.0 development plan

v5.10.0 shipped production deployment checks for configuration, database migrations, and the version and status of selected Gateway and Q&A services. The next cycle extends repeatable checks to multi-instance operation, authorization changes, and recovery. The table records development targets. Supported database, client, and topology scopes follow the evidence for each release.

| Release | Deliverable | Acceptance |
| --- | --- | --- |
| v5.11.0 | **Multi-instance deployment verification**. Check several explicitly listed Gateway and Q&A instances in one run, report each target's checks, and compute a single deployment result. | Verify two gateways and Q&A together. A stale, unready, or misconfigured target blocks the command while other targets retain individual results. Single-instance reports stay compatible. |
| v5.12.0 | **Canary comparison**. Save sanitized deployment reports and compare version, readiness, and quota settings before and after a canary. Produce a JSON diff for delivery pipelines. | Verify identical runs, unexpected target changes, missing checks, and invalid report files. Archive and reread the output. |
| v5.13.0 | **Cross-node revocation verification**. Give operators repeatable workspace tests for Agent grant changes, existing sessions, and temporary authorization on multiple nodes. | Use real PostgreSQL and two gateways to verify allowed requests before revocation, denials afterward, durable audit ownership, and recovery. |
| v5.14.0 | **Agent credential rotation**. Add replacement, disablement, expiration, and an audit timeline for dedicated Agent credentials, with inspectable rollout state. | Verify old and new keys follow the configured window, disabled credentials are denied, listing and logging hide credentials, and cross-workspace rotation is denied. |
| v5.15.0 | **Governed Q&A regression cases**. Save synthetic questions, metric revisions, grants, and expected outcomes for batch replay in isolation. | With PostgreSQL and a real local model, verify allow, deny, masking, revisions, and revocation. Distinguish model failures from authorization outcomes. |
| v5.16.0 | **Audit archive reconciliation**. Reconcile signed v5.6.0 evidence bundles across workspace archive windows and report gaps, duplicates, and signature status. | Verify signatures independently. Detect missing, overlapping, and reordered evidence. Reject invalid signatures and mixed workspaces. Keep raw results and credentials out of the archive. |
| v5.17.0 | **Shared quota operations**. Summarize usage, waiting, and denials by workspace, Agent, and instance, with authorized audit references. | Verify counts, isolation, lease expiry, and dependency interruption with concurrent gateways. Summaries expose only the selected workspace and contain no query results. |
| v5.18.0 | **Real-database coverage for governed SQL**. Prioritize a defined group of PostgreSQL multi-table aggregates and metric queries. Report uncertain column lineage explicitly. | With a fixed PostgreSQL version and driver, verify column grants, masking, revocation, audit, and fail-closed behavior for each query shape before updating the support matrix. |
| v5.19.0 | **Offline recovery rehearsal tooling**. Provide repeatable isolated restore preflight, reconciliation, and evidence for matched metadata and audit backups. | Run against selected isolated targets. Test matching and mismatched backups, missing signatures, restored authorization, audit, and rollback. |
| v5.20.0 | **Delivery baseline for three deployment modes**. Document and verify standalone MCP Gateway, standalone Q&A, and combined deployments. | Verify pinned clients and databases, signed dual-architecture offline installation, upgrade and rollback, and anonymous distribution. Keep public Q&A examples static and synthetic. |

Follow the [release procedure](docs/en/RELEASE_ROUTINE.md) for each version and synchronize GitHub, Gitee, and the website after release. Public Q&A uses static examples. Verify real databases, local models, and permissions in isolated self-hosted environments.

## Follow-up direction

| direction | Start condition |
| --- | --- |
| Real customer pilot | The user can schedule the test after obtaining target customers who are willing to participate, clear data boundaries and written test authorization. |
| Database deeper production support | Complete permissions, execution, auditing, fault closure, upgrade, license, TLS, load and recovery evidence for specific product versions one by one; upgrade the support level one by one. |
| Compatible with competing products | Compare the capabilities, deployment costs, and security boundaries of Bytebase and other products based on actual user tasks to form traceable functional trade-offs; avoid using the number of databases as the only goal. |
| enterprise delivery | Determine verifiable scope for high availability, centralized operations, compliance archiving, privatization support, and SLAs based on pilot feedback. |
| Internationalization and ecology | Extended language, documentation, and integrations based on real client versions and community feedback, with no pre-commitment to certification or vendor partnerships. |

## Participation and Disclosure

Please submit functionality and compatibility feedback via [Issues](https://github.com/cuipengdba/agentsql/issues). For development and testing, please see the [ contribution guide ](CONTRIBUTING.en.md). For unfixed vulnerabilities and real secrets, please follow [ Security Disclosure Instructions ](SECURITY.en.md) to use private channels and do not put them into public issues or discussions.
