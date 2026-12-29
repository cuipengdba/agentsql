# Native Go data Q&A service

[Simplified Chinese](../CHATBI.md) | [English](CHATBI.md)

AgentSQL provides its own Q&A workspace, Go service, and model orchestration. The Q&A service selects schema under current grants and generates candidate SQL. The gateway checks permissions, executes the query, masks results, and records the decision. Install AgentSQL and configure a model and data source using this guide to run native Q&A. [Three usage modes](PRODUCT_MODES.md) · [v4.26.0 acceptance scope](v4.26.0-acceptance.md)

[MCP identity checks and bulk row permission migration](mcp-row-access.md) · v8.10.4 supports single-table MySQL and PostgreSQL queries via a dedicated read-only HTTP MCP Agent. Native Q&A uses its workspace and gateway bindings.

[Link gateway and Q&A account status](CHATBI-DIRECTORY.md) · AgentSQL v8.10.6 can link existing personal database connectors to gateway identities, check their status online, and preview bulk suspensions before applying them. Q&A workspace membership and data grants remain separate.

[Configure keys, group mappings and headers](mcp-cas-bridge.md) · Employees keep their existing sign-in. The application backend signs a short-lived assertion. AgentSQL verifies it with a public key and filters single-table MySQL or PostgreSQL reads by employee ID and mapped groups. This path needs no individual gateway or Q&A accounts.

[Configure signing, verification and rotation](mcp-delegation-jwt.md) · Applications can verify the issuer, target resource and expiry of a short-lived token locally using a public key. The gateway checks current sessions and access on every request for MySQL and PostgreSQL.

[v8.20.2 · Guided Q&A, metric comparisons and access retests](qa-and-retests.md) · Start with Excel or an authorized database. Choose the date and metric before asking. After a job transfer, combine Q&A, MCP and BI receipts, verify audit IDs and see what still needs testing.

[v8.20.0 · Generate and read an access report](access-report.md) · Use synthetic orders to record initial Q&A queries, restricted requests and revocation. When the plan allows the first query, also reopen history before and after revocation. Match these observations to the same case number in MCP and BI.

## Installation and startup

Verify release signatures through a trusted channel, extract the Linux package for your architecture, and run from the package directory:

```sh
sudo sh install.sh install --with-chatbi
```

Native offline installation uses a verified local package and requires Linux, glibc, systemd, and the installer's base commands. `--no-start` only preinstalls files. For personal file calculations, start with [Ask about a spreadsheet](#ask-about-a-spreadsheet). For database Q&A, configure a text model to generate SQL and grant data access as described below.

| Component | Default location |
| --- | --- |
| Gateway console | `http://127.0.0.1:7780` |
| Q&A page and compatibility API | `http://127.0.0.1:8000` |
| Service | `agentsql-chatbi.service` |
| Q&A configuration | `/etc/agentsql/chatbi.yaml` |
| Encryption key and initial administrator password | `/etc/agentsql/chatbi.env`, readable only by root |
| Encrypted store | `/var/lib/agentsql/chatbi.db` |
| Separate Q&A binary | `/usr/local/lib/agentsql/chatbi/agentsql` |
| Upgrade backups | `/var/backups/agentsql/chatbi-upgrade.*` |

The initial account is `admin`; both workspace and user IDs are the string `"1"`. The password is randomly generated and is not printed in noninteractive installation logs. Remote access should use an HTTPS reverse proxy or SSH tunnel; never put management or database connection credentials in browser code. Gateway accounts and Q&A accounts are separate identity namespaces.

A dedicated demonstration instance can initialize a standard account with `agentsql chatbi init --config chatbi.yaml --admin-user demo --standard-user`. This removes the administrator flag and workspace management weight and only applies to a fresh store. Database access still requires a separate personal binding.

## Ask about a spreadsheet

Starting in v8.10.2, start the gateway and Q&A service, sign in to the Q&A page as an administrator and select **Ask about a spreadsheet** or **Datasources → Import CSV/XLSX**. The panel checks the gateway, account, personal files, managed PostgreSQL and default model. If import is missing, check the workspace and your Q&A administrator status. Enterprise access policies block both personal file imports and managed publishing. In that case, ask your administrator which data sources are available.

### Try a single sheet first

Personal mode requires a ready gateway and a workspace without enterprise access policies. Only the current user can view these files in this workspace. Each user can save up to five files per workspace. Built-in calculations require no model, business database or managed PostgreSQL. If the service already specifies managed storage, follow the next section.

1. Select **Personal files · built-in Q&A** under **Destination**, then select **Initialize**. Alternatively, preview a file first and select **Initialize and import**.
2. Enter a file name and choose an `.xlsx` or `.csv` file up to 4 MiB. Select **Preview sheets**, review the headers, selected sheets and column types, then select **Save and ask**.
3. Under **My file**, choose a file and a sheet. Select a suggested question or enter “How many rows are there?” Check the result and audit ID. With a Region column and a numeric Amount column, try “sum Amount by Region”. To inspect sample rows, ask for “first 5 rows”.

Built-in Q&A works on one sheet at a time. It supports counts, sums, averages, minimums, maximums, grouping by one column and previews of the first few rows. Use the actual column names. For more complex questions, use an authorized data source and a workspace model.

### Use an existing managed PostgreSQL database

1. Have the gateway administrator prepare a dedicated PostgreSQL database. Use a separate low-privilege provisioning account to own the `agentsql_files` schema. Grant `USAGE` on that schema to a dedicated reader and register the reader as a gateway data source. Keep the reader from inheriting the provisioning role.
2. Enable the gateway console and column authorization. Under `managed_files`, set `enabled`, `tenant_id`, `read_datasource_id`, `provisioner_username` and `provisioner_password_env`. Supply the tenant ID, gateway reader data source ID, provisioning username and the name of the environment variable that holds its password. Inject that password only into the gateway service.
3. Map the Q&A member, a dedicated read-only Agent and the reader data source to the `agentsql_files` schema in the gateway. Enable that mapping, then create the Q&A personal binding as described below with dialect `pg`. Select **Recheck**, choose the matching PostgreSQL binding under **Destination**, then initialize. If the service already sets `managed_file_datasource_id` in `/etc/agentsql/chatbi.yaml`, that setting takes precedence. It identifies the bound Q&A data source. Configure the gateway's `read_datasource_id` separately.
4. Preview the workbook and select **Import and create datasource**. For model-based Q&A, set a default model in Model settings, start a conversation and select the new data source. If asked to check the binding, verify your account, gateway mapping, reader data source and provisioning role, then select **Recheck**.

**Back up your original files before switching.** To move from personal to managed mode, confirm the managed binding, delete all personal files, recheck, choose the authorized PostgreSQL binding and select **Switch to managed**. Deletion does not migrate files. Once a managed destination is set by the server or selected on the page, the page offers no way to switch back to personal mode.

## First connection and troubleshooting

| Symptom | Next step |
| --- | --- |
| Cannot save a model | Ask a workspace administrator to configure the model. In the web form, use `0` for the default output limit or an integer from `128–16384`. A value of `100` triggers a local validation message. Check the temperature range for the selected provider. |
| Connection test fails after saving | Saving stores the settings. A connection test calls the provider and may incur charges. Follow the message to check the API URL, model name, key permissions, quota or network. Keep keys out of screenshots and support tickets. |
| Only file import is visible | CSV/XLSX import accepts files. Ask the gateway administrator to register the database and finish the mapping and personal binding below. Members only need to provide their workspace, Q&A account and requested data source name. |
| Phone cannot find the service | Use the enterprise HTTPS Q&A address from your administrator. On a phone, `127.0.0.1` refers to the phone itself. Check the domain, certificate and VPN. |

In the Android pilot, enter or scan the HTTPS Q&A address from your administrator. The QR code contains only the address. Check the full address before signing in with your Q&A account. Choose a granted data source, ask a question, check the result and audit ID, then sign out. If the request times out, check history on the web before retrying. Keep gateway administration URLs, database passwords and Agent Keys out of the mobile sign-in flow.

### Check a mobile question after a network interruption

Use the v7.2 pilot with a matching server. Check the receipt in the same session after a lost connection or timeout. This reads status only, without running SQL or returning historical rows.

- If processing is under way, check again later. A manual retry is offered only for a missing receipt. It reuses the chat, question and request ID. The server records the ID before inference and rejects duplicate submissions in that chat.
- For completed questions, check web history. Loading historical data reauthorizes and queries the source. For failed or interrupted questions, inspect the record first. There is no automatic resend.
- Dismissing a receipt does not cancel server work. The pending ticket stays in memory. After locking, signing out or closing the process, check web history. A new question receives a new ID.

### Connect a business database for Q&A

In the gateway admin console open Data sources → Connect a database for Q&A. Select a PostgreSQL or MySQL source from the current page or create one. Enter the host, port, database, read-only account, password and applicable TLS settings in the gateway only. After saving, find the source on its page, select it and test it. For a failed test check network access, port, certificate and credentials. Success only confirms connectivity. Grant least privilege to the Agent, bind the member and check access from the Q&A web console.

### Continue a web conversation on the phone

In the Android pilot, select a granted source, tap Continue an existing conversation, select one of the 20 most recent personal chats and ask a follow-up. Listing conversations never reruns a question or sends historical results to the phone. The server checks identity, source and usable context again before answering. Reselect the chat after switching sources or locking the app. Physical devices have not been tested.

### Review a new personal mapping in the gateway

An operator with strategy, user and data source management can open Settings & integrations → Q&A and Gateway → Add mapping. Choose the member, dedicated read-only Agent, data source and schema. Verify the Q&A workspace and member IDs. Enable the new mapping and submit to preview the table and column policies, row filter indicators and mask rule count. Check the scope before confirming. The preview describes configuration. The gateway decides access again at execution. Configure grants first if none apply.

The confirmation is valid once for three minutes for the same operator and tenant. Preview again on failover, restart or policy changes. If the outcome is unclear, refresh the list before retrying. The web review covers new active mappings. Existing mappings use revision-checked edits. Protect the one-time connector credential and finish the Q&A-side binding below.

### First connection without a private JSON file

An operator with access to the configured Q&A service can inject `AGENTSQL_CHATBI_CONNECTOR_TOKEN` and `AGENTSQL_CHATBI_AGENT_KEY` into a short-lived local process using the deployment's secret manager. Never paste secrets into arguments, shell history, browser forms or support tickets. Replace all example IDs and the exact mapping name. Use an unused Q&A datasource ID and choose `pg` or `mysql`.

```sh
agentsql chatbi connect --config /etc/agentsql/chatbi.yaml --workspace 1 --user 2 --datasource 27 --name 'Sales PostgreSQL' --dialect pg --binding-id REPLACE_WITH_GATEWAY_BINDING_ID
```

This checks membership and visible columns, then creates an encrypted binding with its management audit. A failed check or existing binding stops creation. No business query runs. Remove the temporary environment after use. Keep the normal service configuration and model settings in place.

1. In the browser, sign in as the mapped member and open **Datasources → Connect a database → Check access**. Click **Ask using this datasource**, send a small question and check the audit ID in the result.
2. Check with a second member without that mapping. The source should be absent. A different existing grant needs a separate review.
3. Disable the matching mapping in the gateway console. Verify that subsequent access checks and questions fail before removing the local binding with `revoke-binding` if needed.

On the Android pilot, select a published metric, confirm its name, version and full authorized time range, then run it. There is no additional date filter. Canceling only closes the selection. If the definition changes, check the receipt and select the current version again.

On Android, tap a plotted column or date for its original value and field label. No unit conversion is applied. Use Details for a pinned first column. Tap a cell to read its full text. Two-column charts require one confirmed numeric measure and 2 to 12 distinct labels. Only regular, ascending ISO dates produce a trend. Missing values stay empty. Large decimals, mixed formats and partial results use the original table. The client displays at most 100 rows and marks partial results.

Choose My BI screens on Android. The list shows only private boards for the current account and workspace with one to six simple data cards. Use the desktop for tabs, text or custom chart fields. Opening reruns all cards with current access and shows their titles, original values and audit IDs. Landscape mode gives wide tables more room. A refresh clears the previous view first. Reopen the list after any audit, authorization or revision failure. Switching to the background closes the board.

**Create a private screen on Android.** Choose a source, resume a recent conversation and choose the screen builder. Select one to six complete, nonempty results with valid access and audit records. Rename the cards, use the arrows to reorder them, name the screen and save. Open it in your personal screens or on desktop with the same account. The layout retains only configuration and record references. Viewing it checks permissions and runs the queries again. Retry a lost response in the same editor. If there is a conflict, check your list and refresh the conversation first.

### Android enterprise installation and upgrades

1. Select a release on [GitHub](https://github.com/cuipengdba/agentsql/releases) or [Gitee](https://gitee.com/dbaer/agentsql/releases). Download the matching `agentsql-v7.8.0-android.apk` and `.apk.sig.json`, substituting the selected version. Follow the GitHub originals when mirror quotas apply. The public Q&A demo uses static examples and cannot accept enterprise logins.
2. Verify the detached Ed25519 signature using the independently trusted release key and verification tool. Run `apksigner verify --verbose --print-certs agentsql-v7.8.0-android.apk`. Require v2 and v3 signatures and the single certificate SHA-256 `82e2f120c9c5417b84d257e710784e7bba5eaa5bad487dd5d2d2db9e609c9f6d`. This continues the Android pilot signing identity. The APK ships separately from the Linux archive. Its SHA-256 appears in the signature file as `artifactSHA256`. Stop if verification fails.
3. Start with a pilot group. Use the system update flow for an earlier package with the same signer. Keep the previous app and contact your administrator if a signing conflict appears. Sign in at the corporate HTTPS endpoint and verify a source, a question, its audit ID and a private screen before expanding deployment.
4. Prefer matching client and server versions. The v7.8 client checks for a 7.x server at least v7.7.0 before login and rejects unrecognized versions. This check does not guarantee every combination works. Check history and pending operations after reconnecting. Pause distribution before server rollback, restore the matching backup and select a compatible client.

Android enterprise distribution is available. Installation, in-place updates, camera scanning and network changes remain untested on physical devices. No iOS package is available yet. Send OS, client and server versions with redacted errors only. Omit credentials, tokens and business data.

**Open a shared board on Android.** Use matching client and service versions from v7.9. The owner saves an eligible dashboard in the web UI, invites named workspace members and copies its link. Sign in to the same enterprise, paste the link in My BI screens and open the shared board. Each open and refresh uses the viewer's permissions. Only eligible single-table PostgreSQL charts are supported. Personal result cards do not become shared charts automatically. If a card fails, the entire board stays hidden. Check the invitation with the owner and your source binding and table and column permissions with an administrator. Do not send session tokens.

**Enterprise sign-in for Android pilots**

1. Configure one HTTPS OIDC provider in the gateway and set `mobile_qa: true` under `auth.oidc`. Check the tenant, issuer and stable subject. Provision the gateway person and a personal binding to the Q&A user, workspace and source in advance. This flow never provisions accounts or merges users by name or email.
2. Use HTTPS from Q&A to the gateway. Add the top-level Q&A setting `mobile_oidc_anchors: {"42": "10"}`. Here 42 is an ordinary Q&A user ID and 10 is the bound Q&A source ID in the default workspace. Keep a separate administrator account. Restart both services as appropriate. Enrolled accounts cannot use password login or previous password sessions, including in the web console. Do not enroll administrators.
3. Give members the gateway URL `https://gateway.example.com/api/v1/auth/oidc/start?return_to=/mobile/qa`. Sign in in the browser, confirm the enterprise Q&A address in the app, turn on enterprise sign-in, enter the Q&A account and paste the single-use code within two minutes. Never forward the code. The Q&A session lasts up to 30 minutes and cannot sign in to the gateway console.
4. If sign-in fails, check the account, default workspace, personal binding and gateway user status before requesting a new code. Offboard the gateway person, revoke bindings and disable the Q&A account when employees leave. Directory changes must reach the gateway to take effect. Disable affected accounts and revoke old sessions before reverting login settings.

**Read the gateway review inbox on Android**

1. From the first screen choose the separate gateway login. Enter the HTTPS management base URL supplied by the administrator and check it. Do not enter a Q&A or MCP endpoint, database address or API key. The public static example does not accept logins.
2. Check the domain and tenant. Use a local gateway account and the authenticator code when required. This session is independent of Q&A and does not use its sign-in code. Grant least privilege. The gateway account retains its existing permissions while this screen only lists requests.
3. Reviewers need both query execution and strategy management. The server filters by tenant, current reviewer role, prior votes, expiry and policy, excluding the user's own requests. The inbox shows up to 100 rows and time left at retrieval. Reload an expired list. In v7.11 use the web console to review decisions. The mobile inbox does not display SQL or issue keys. Leaving the app clears local access and attempts logout. Confirm revocation in the gateway after a network outage.

### v7.12 · iOS build and mobile compatibility

| Client | Q&A service | Installation |
| --- | --- | --- |
| Android v7.12 | 7.x starting with 7.9. Enterprise login requires 7.10+ and gateway reviews require 7.11+. | Verify the release signature before installing the APK. |
| iOS v7.12 | 7.x starting with 7.12 | Source and an iPhone simulator workflow. No signed IPA or physical iPhone validation. |

On macOS install Xcode with an iOS simulator, CocoaPods and Flutter 3.50.3. From the source root run `python3 mobile/prepare_ios.py "$TMPDIR/agentsql712"` with a new output directory. Change into that directory, run `open -a Simulator` and `flutter devices`, then `flutter run -d <simulator-id>`. Enter the trusted HTTPS Q&A endpoint. Upgrade an incompatible server first. Camera access for scanning the endpoint is optional. Revoke a lost session by ID in the web Q&A client. Client-reported platform labels never grant access.

For enterprise deployment open the generated `ios/Runner.xcworkspace` in Xcode. Set your managed app ID, signing team and distribution profile. Archive and verify under your organization's entitlements. Pilot installation, upgrades, identity login, lock screen and network changes on real devices before rollout. Do not distribute simulator builds.

### v7.13 · Request a one-time presence check on a phone

Set the top-level `mobile_presence_templates` key in gateway configuration. Restart the gateway and check the settings. Replace each example ID with an actual record in the tenant. The feature is off by default. Up to 32 templates each specify a requester with `query.execute`, one agent and a PostgreSQL table. Use simple lowercase schema and table identifiers.

```yaml
mobile_presence_templates:
  - id: daily_orders
    tenant_id: tenant-1
    user_id: user-1
    agent_id: agent-1
    datasource_id: ds-1
    schema: public
    table: orders
```

Sign in to the gateway desk and load allowed templates. Choose a purpose and a 5, 15 or 30 minute duration. Enter a ticket such as OPS-101. Preview the check scope, expiry and review requirements. Confirmation rechecks the template, agent ceiling and table policies. Preview expires after 60 seconds. Grant duration includes the time spent reviewing. A pending receipt grants no access. If the response is lost, check by ticket before trying again. The template checks for a visible row. It returns at most one constant 1, no column values or total. The phone cannot supply SQL. Execution remains subject to gateway policy, column controls, row filters and result budgets.

### v7.14 · Review a standard-risk presence check

Enable MFA and enroll an authenticator on the gateway. Reviewers need both `query.execute` and `strategy.manage` in the current tenant. In the mobile gateway desk check the requester, ticket, purpose, agent, source, table and expiry. Verify the stated purpose against the original ticket. On mobile only a standard-risk, single-approval, one-use presence check matching a current template can be decided in this version. Handle other requests on the web.

Choose approval or rejection and confirm with a new six-digit authenticator code. Wait for a fresh code if the current one was used for login. The list stays visible for up to one minute. On a lost response check the review receipt or look up the ticket on the web after the card closes. Self-review and stale permissions block the operation. An approved request still needs separate issuance in a controlled environment. No grant secret reaches the phone.

### v7.15 · Review a high-risk task

Set high risk, two reviewers, a required role, a validity limit and a usage budget for the source on the gateway. The mobile template still permits one execution and at most a single constant result with no business fields. Provide a real ticket. Each reviewer signs in separately, holds the designated role directly and confirms with a new authenticator code. Each inbox is limited to eligible requests.

The first approval waits for another reviewer. Changing phones cannot change reviewer identity. The second reviewer must load the latest step. Under a request lock the gateway checks the step and the first reviewer's current identity and role again. A changed request or revoked role blocks completion. Approved tasks still await separate issuance in a controlled environment. Approval cannot raise the agent ceiling.

### v7.16 · Revoke one temporary grant

Sign in to the gateway desk with policy management, query execution and audit viewing permissions and a paired authenticator. Enter the grant ID. Check the agent, source, issuer, expiry and usage against the task. Confirm with a fresh code within a minute. A change to usage or status requires a new inspection.

Revocation affects future requests using this grant. Check other candidates and policies for effective access. A missing inventory does not block a revocation. Follow the audit reference in the gateway. If the latest 50 revocations contain no match, the gateway times out or the response is lost, inspect the same ID again and verify the audit before retrying.

### v7.17 · Watch a published scalar

Choose a published scalar under Q&A. Set a strict upper threshold, 5, 15 or 30 minutes between checks, a window of one to three consecutive readings and local quiet hours. The first check runs immediately as the current viewer. Each subsequent interval starts after the previous answer. Each round has at most six separate audited questions. The metric covers all authorized time. The window counts consecutive observations.

An incident alerts once until recovery. Quiet checks continue and alert after quiet hours only if still above threshold. A change of version or access, missing value or unverified result stops monitoring. Stop, leave the screen or switch out of the app to end scheduling. A submitted query may still appear in history. Settings stay on this screen without background services or push delivery.

### v7.18 · Open a business brief

Select a source and a published metric and open a single-metric brief. A new conversation queries as the viewer and shows the name, version, aggregation, raw values and audit number. Select another metric for a separate brief. The gateway computes the values independently of the model. Ask follow-ups in the new conversation.

Scalars cover all authorized time. For published groups by `year`, `calendar_year` or the two supported Chinese year column names the app compares the two previous full calendar years using the device year. The publisher is responsible for period completeness. Divide the difference by the base and round half up to two percentage decimals. Nonpositive bases display values only. Duplicate years, missing periods, null values, truncation and authorization failures block display.

### v7.19 · Inspect agent security events

After configuring gateway MFA, responders with audit viewing, policy management and query execution permissions enter an agent and source in the current tenant. The 15-minute window counts allow, deny and error audit events. Three denials or 100 events trigger a warning. One SQL request may have multiple audit events. Use the latest audit IDs for investigation.

Inspect up to 30 unrevoked grants expiring within an hour either side of the check. Opening an item fetches the current grant under the active gateway identity. Revocation still requires a new authenticator code. Results clear after 60 seconds. Events are foreground only and on demand, without lock-screen or external delivery.

### v7.20 · Managed rollout

Verify the server and earlier clients in isolation. Use Android application restrictions or iOS managed app configuration on pilot devices. Keys are case-sensitive. Without configuration the client allows manual entry. Managed addresses are locked. A policy read error or unsupported group blocks entry until the policy is reloaded. The app reads policy at launch and on foreground resume. The gateway requires separate authentication.

| Key | Example | Purpose |
| --- | --- | --- |
| `agentsql_ask` | `https://ask.example.invalid` | Required Q&A service |
| `agentsql_gateway` | `https://admin.example.invalid` | Separate gateway. Omit to hide |
| `agentsql_floor` | Integer 72000 | Minimum managed build |
| `agentsql_ring` | `pilot`, `wave`, `stable` | Rollout group. Use `hold` to pause managed access |

Send endpoints and policy only. Earlier builds ignore these keys. Enforce the minimum separately through device management and enterprise network access. Removing configuration restores manual entry. Use the enterprise inventory export. The planner collects no hardware IDs. A web device session represents a login and cannot replace asset inventory.

#### Rollout and pause

Use Python 3.10 or newer. Create a UTF-8 CSV with these columns and pseudonyms only. Exclude personal identifiers and secrets.

```csv
device_alias,platform,build,group
lab01,android,71900,pilot
lab02,android,71900,wave
lab03,android,71900,stable
```

1. From the repository root run `python mobile/tool/fleet.py devices.csv`. This creates a local plan. Verify signatures and distribute to the pilot in your MDM. Check the Android APK signature and build. Your iOS team must build from source with its team identity and profiles. Never distribute a simulator build.
2. Per platform test sign-in, refresh, lock, Q&A, dashboards, lost-device removal, approval and revocation. Recheck earlier clients and MCP. Keep the public demo static. On success export a fresh inventory and read the digest from the updated plan.
3. Run `python mobile/tool/fleet.py devices.csv --through wave --verified-inventory-sha256 DIGEST` using the reviewed digest. Each platform must have build 72000 throughout earlier cohorts. The digest detects inventory changes and requires separate human approval. Repeat for stable after checking wave.
4. On failure create a pause plan with `--halt` and stop distribution in the MDM. Set affected groups to hold and revoke affected sessions. Retain the previous supported server and client combination. Restore the old service or matching backup following the deployment guide, then recheck the pilot. Keep platform signature and downgrade protections in place. Use managed removal and reinstallation if a downgrade is needed, then sign in again. Never use a newer database directly with an older service.

Delivery includes source, managed configuration reading and a local plan. Enterprise signing, live MDM delivery, physical pilots and device rollback require deployment-side verification.

### Check access and revoke an Android session

In **Data sources → Connect a database**, select a bound source and check access. A successful read of visible schema metadata does not grant access or run a business query. If nothing is listed, request a personal binding in this workspace. For denied access, ask the administrator to review the source mapping and table or column grants. If the check is inconclusive, retry later or ask operations to check gateway availability.

The Android v7.1 pilot requires the matching session registration API. The phone displays an eight-character session reference. In your default workspace on the web, open **Settings → Android sessions → Load devices**. Compare the reference and login time, confirm revocation, then reload the list to check. Each login has a separate session. Up to 16 active sessions per user in the default workspace can be registered. Locking clears the local session and requests logout. When offline, confirm revocation separately on the web.

Revocation prevents further requests with that session. It cannot erase a lost phone or retract displayed data. Earlier clients did not register sessions. If you cannot identify the session, change the account password to invalidate previous logins. Android installation and camera scanning on a physical device remain unverified.

## Configure a model and personal datasources

In the gateway console, configure a business data source, a read-only Agent in the same tenant, a person with `query.execute`, and the required table and column grants. Open **Q&A and Gateway → Add mapping**. Set the AgentSQL Q&A workspace, user, data-source name, and corresponding gateway person, Agent, and data source. Configure the personal binding below with the returned mapping ID, connector credential, and separate Agent Key. Workspace ID, user ID, and data-source name must match the Q&A configuration. The example uses `10` as the Q&A data-source ID. [Gateway grants](USER_GUIDE.md)

Save the following private JSON with mode `0600`, replacing placeholder credentials with actual values. The model must expose an OpenAI-compatible `/chat/completions` endpoint; `api_domain` ends at `/v1`, without `/chat/completions`. Remote HTTP model endpoints require explicit `allow_http`; use HTTPS for remote production connections.

```json
{
  "models": [{
    "workspace": "1",
    "model": {
      "id": "1",
      "name": "Local model",
      "base_model": "local-model",
      "api_domain": "http://127.0.0.1:8080/v1",
      "api_key": "",
      "allow_http": true,
      "max_tokens": 2048
    }
  }],
  "bindings": [{
    "datasource": "10",
    "workspace": "1",
    "user": "1",
    "name": "Sales PostgreSQL",
    "dialect": "pg",
    "binding_id": "REPLACE_WITH_GATEWAY_BINDING_ID",
    "connector_token": "REPLACE_WITH_CONNECTOR_SECRET",
    "agent_key": "REPLACE_WITH_AGENT_KEY"
  }]
}
```

Inject `AGENTSQL_CHATBI_SECRET` into the command environment using your controlled operations terminal, then run:

```sh
agentsql chatbi configure --config /etc/agentsql/chatbi.yaml --from connections.private.json
```

Configuration and local management audit are committed together. Credentials are encrypted at rest. The next question reads the new configuration. Test allowed and denied requests, masking, audit, and failures after configuring it. Maintain personal bindings through the command line. See the [model configuration guide](v4.25.0-query-guide.md) for model discovery, workspace assignment, and impact checks.

`configure` can add personal bindings and update models and other configuration. For an existing binding, only an identical replay is accepted without changing its revision. Any changed field is rejected: use the live gateway preflight in `rotate-binding` for a database target or private credential change, and the scoped authorized APIs for display metadata or table selection. This prevents an old configuration file from overwriting saved selection and permission state. Omitting a binding from the JSON file does not revoke it. Confirm the current Q&A workspace, user and datasource IDs and the gateway binding ID, then run:

```sh
agentsql chatbi revoke-binding --config /etc/agentsql/chatbi.yaml --workspace 1 --user 1 --datasource 10 --expected-binding-id REPLACE_WITH_GATEWAY_BINDING_ID
```

The command removes only this local Q&A mapping and commits the revocation and management audit atomically. Old conversations are denied when they access the datasource again. A stale command is rejected if the binding ID has rotated. Revoke the corresponding person binding, token or datasource grant separately in the gateway; `gateway_mapping_revoked: false` in the output makes that boundary explicit.

To replace a database connection or private credentials, first create and verify the new person binding and datasource grant in the controlled gateway. Prepare `rotation.private.json` readable only by the operations terminal:

```json
{
  "workspace": "1", "user": "1", "datasource": "10",
  "expected_binding_id": "CURRENT_GATEWAY_BINDING_ID",
  "binding_id": "NEW_GATEWAY_BINDING_ID",
  "connector_token": "NEW_CONNECTOR_SECRET",
  "agent_key": "NEW_AGENT_KEY",
  "resolve_name": "sales"
}
```

```sh
agentsql chatbi rotate-binding --config /etc/agentsql/chatbi.yaml --from rotation.private.json
```

The command preflights the new mapping's authorized schema and current row and column permissions, then compares the expected old binding ID and store revision before atomically writing the encrypted local mapping and management audit. An in-flight request rechecks the binding revision before returning data. After rotation, repeat live allowed, denied and audit checks, then revoke the old gateway binding and token in the gateway. This command does not create or rotate a gateway connection; `gateway_mapping_rotated: false` states that boundary. The original browser datasource form edits display metadata only and cannot submit database credentials.

## v4.7.0 active data permission rules

An administrator first grants each target member a current workspace membership and personal gateway binding, then obtains live table and field IDs from the datasource field API. `POST /api/v1/ds_permission/save` accepts the original shape with `users`, `permissions`, and optional `white_list_user`. Activation preflights every row and column rule against the current gateway schema. `user_list` may explicitly list multiple members; each listed member receives the rule. After saving, verify field discovery, controlled Q&A, and gateway audit under each member's identity. A successful management response alone is not proof of data access.

The built-in `auth_target_type=role` accepts only `auth_target_id=1` (workspace administrator) or `2` (ordinary member), with an explicit `users` list for that role. The role never automatically expands the list: a newly joined but unlisted role member is denied data requests, and a listed member's role change also closes until an administrator updates and preflights the rule. A nonempty group or item `white_list_user` must be a subset of `users` and **does not exempt** anyone from row or column filtering. History and export recheck current permissions after revocation or rule changes; stale SQL and results are withheld.

In AgentSQL, `enable=false` is an inert draft. SQLBot Community v1.10.3 preview behaved differently for disabled groups and items. Do not directly import an original permission database or treat its disabled rules as equivalent AgentSQL policy. See the [v4.7.0 design contract](v4.7.0-design.md) and official release notes for precise supported forms, verified entries, and fail-closed boundaries.

## Rehearse an identity migration

The `scripts/sqlbot-export-identities.py` exporter supports only the checked SQLBot Community v1.10.2 identity sources and `sqlbot-xpack 0.0.5.37`. It reads users, workspaces, password digests, the JWT secret and login RSA key inside the original instance environment. The export contains highly sensitive credentials: restrict permissions, encrypt transfers and retain it under your operational policy. Never add it to Git, tickets or Releases.

```sh
python scripts/sqlbot-export-identities.py --output identities.private.json
agentsql chatbi preflight --from identities.private.json
agentsql chatbi import --config chatbi.yaml --from identities.private.json
agentsql chatbi serve --config chatbi.yaml
```

`preflight` does not modify the source file; `import` only creates a new target. First provide a separate 32-byte `AGENTSQL_CHATBI_SECRET` in the environment and select isolated storage and listener paths in the configuration. The initial export contains no models or personal datasource mappings; add them with `configure` after import. Import preserves accounts, decimal large-integer IDs, login encryption keys and explicitly permitted legacy JWTs; weak password digests upgrade to bcrypt after successful login. Disabled users, removed memberships, revoked tokens and gateway bindings still deny access.

This tool does not export historical conversations, API keys, assistant secrets, files, dashboards or all permissions. `complete_migration` remains `false` and cannot substantiate a completed production replacement without business changes. Retain the original SQLBot service and validate in isolation first.

## Historical question metadata rehearsal

`scripts/sqlbot-export-history.py` reads chat IDs, owners, workspaces, datasources, titles, and question IDs/timestamps in a read-only transaction against the pinned SQLBot Community v1.10.2. It omits old SQL, result rows, charts, model prompts and credentials. Question text can contain sensitive business data; handle the export as private data. Import identities and configure personal datasource bindings first, then use an isolated AgentSQL installation:

```sh
python scripts/sqlbot-export-history.py --output history.private.json --limit 1000
agentsql chatbi history-preflight --from history.private.json
agentsql chatbi import-history --config chatbi.yaml --from history.private.json
```

The exporter creates a new file with `0600` permissions. A batch supports at most 1,000 chats and 200 question-bearing records per chat. Exceeding a limit, a missing target identity or binding, an ID conflict, or an audit failure rejects the batch and rolls back its transaction. Original record IDs remain available, but imported turns only display past questions: they never replay old SQL, return stale results or enter new model context. SQLBot's timestamps without a timezone are provisionally interpreted as UTC; verify this against the source system before migration. The export report lists skipped records and the next page cursor. `complete_migration` remains `false` and this is not full-history or zero-change replacement acceptance.

## v4.2.0 file data and Q&A boundaries

In managed mode, administrators can upload CSV/XLSX files on AgentSQL's Q&A page, preview sheets, select field types and publish into a preconfigured isolated PostgreSQL managed datasource. The original SQLBot v1.10.2 browser was also checked locally with synthetic CSV/XLSX import, sheet selection, controlled preview and deletion. Original file bytes are staged encrypted for the current user. The server reparses the original file and publishes through a separate child binding, exact table/column policies and durable audit. Browser-supplied connections, table names or SQL do not broaden authorization. When only some sheets are selected, unselected tables cannot be queried through that datasource.

With a workspace model configured and a single visible sheet selected in a managed CSV/XLSX source, start a new conversation and ask “How many rows are there?” For this exact first question, the gateway returns one constant per visible row under the current permissions and row filters. AgentSQL verifies completeness before counting and sends no prompt to the model. The audit retains the actual query. The maximum is 999 visible rows or the lower gateway row limit. A truncated result or a full 1,000-row probe produces a warning and no total. History and exports run a fresh query. Multiple sheets, follow-ups and questions with extra filters use the usual Q&A flow.

The three-turn Q&A context uses only successful questions and SQL, never historical result rows. Terms, examples and recommended questions are retrieved only for the currently authorized datasource; SQL examples are model references, while final queries still pass through the controlled gateway. Historical results and CSV/XLSX exports requery and audit under the current identity, binding and policies. PostgreSQL row rules admit only the verified narrow single-table predicates; queries that cannot be proved are rejected. See the [v4.2.0 release notes](release-notes-v4.2.0.md) for details and open items.

## Upgrade, recovery and boundaries

A managed installation with the Q&A component automatically includes it in subsequent `install.sh upgrade --from PATH` operations. The installer stops Q&A before backing up its database, WAL, configuration, key, binary and unit; a startup or version-health failure restores that component's prior data and service state. Gateway and Q&A have separate backups; two component installations are not a distributed database transaction.

Retain the backed-up database, encryption key and matching binary version as one recovery set. Stop the service before restoration; a copy of an active SQLite main file alone is not a complete backup. Instances with custom store paths, secret-variable names or listener addresses do not use default-path automatic upgrades and need a separately reviewed backup and recovery procedure. Uninstall preserves configuration and data by default; only `--purge` deletes default configuration and data directories.

Historical data requests reexecute read-only SQL under current authorization so cached results cannot bypass revoked access. Values may change when the underlying data changes. A conversation holds at most 200 questions. Expensive data requests share concurrency slots and a four-minute timeout. The `max_concurrent_data_requests` setting defaults to 16 and accepts 1–16. Use 1 on small servers. Oversized listings are rejected. Gateway denial or audit failure ends the current query.

The [v4.26.0 acceptance matrix](v4.26.0-matrix.md) documents verified chart, analysis, dashboard, data-permission, and client integration paths. Check the generated SQL and result against the intended business definition before using an answer.

## Live key metrics in the question workspace

This entry is unavailable in workspaces with enterprise access controls enabled. If the policy state cannot be confirmed, the service hides the metrics and refuses reads.

An administrator can assign one existing numeric Redis 8.2.9 or Valkey 8.1.10 metric to a user and workspace. The feature is off by default. When a user selects a metric, ChatBI calls the gateway's controlled `read_key` tool. The browser submits an alias only. No commands, database keys, SQL, or model prompts are accepted.

1. Configure an existing gateway datasource with strict server-verified TLS and a dedicated read-only Agent. For example, grant the exact key `db0:metrics:orders` for the synthetic key `metrics:orders` in database 0. Give the database account a corresponding read-only ACL. A prefix grant alone is insufficient and a deny rule takes precedence.
2. Add the following example to the private ChatBI YAML configuration. Replace the IDs and expiry for your installation. Use an HTTPS gateway, keep `allow_gateway_http` disabled, and supply a private CA through `gateway_ca_file` if needed.
3. Set the two environment variables to the approved exact key name and matching Agent credential, respectively. Inject them into ChatBI through your deployment's secret manager. Keep credentials out of browsers, documentation, and source control. Restart ChatBI to apply the mapping.

```yaml
key_metrics:
  - id: order-count
    name: "今日订单数"
    user_id: "2"
    workspace_id: "1"
    datasource_id: "approved-redis"
    key_env: AGENTSQL_METRIC_ORDERS_KEY
    agent_key_env: AGENTSQL_METRIC_ORDERS_AGENT
    expires_at: "2027-01-31T12:00:00Z"
```

Each alias must be unique per user and workspace. Up to 64 mappings are supported. Only regular ChatBI login sessions are eligible. Administrators need an explicit mapping too. Mobile federated login, guest and embedded sessions are excluded.

`GET /api/v1/agentsql/key-metrics` lists configured aliases available to the current identity. The gateway checks its own authorization when queried. Send `{}` to `POST /api/v1/agentsql/key-metrics/order-count/query`. The response's `value` is a decimal string to preserve precision, with up to 38 integral and 18 fractional digits. Missing, non-numeric, masked, expired or unauthorized values are withheld.

Each request reads the source afresh. ChatBI and the gateway do not reuse results. `read_at` is the UTC time when ChatBI initiated the read. It says nothing about when the producer last wrote the source key. `expires_at` bounds the approval independently of the source key's own TTL. Authorization is checked before reading and before returning the value. For urgent revocation, remove the gateway's exact key grant or disable the dedicated Agent, then update the mapping and restart ChatBI. The gateway audits the read. ChatBI management audit records associate the user, workspace and alias with the successful `audit_id` without recording the value.

## v8.8 Create or extend a personal BI screen

Select **Generate BI screen** below a completed personal answer with an audit ID and nonempty, untruncated results. Choose **New personal screen** for your first screen. To add cards to an existing screen, select **Append to existing screen**, choose a destination and select **Save and append**.

Each screen holds up to six cards. The picker lists up to 50 unshared, single-page personal screens with one to five standard tables, bar charts or line charts. Custom chart selections and duplicate records are ineligible. Saving sends record references, titles and layout settings. The server rechecks access. Opening or refreshing the screen runs and audits the queries again under current permissions. Reload the list and make a fresh selection after a revision conflict.

## v8.9 Share a screen with a private link or QR code

Open a saved personal screen in **Dashboards** and select **Private link and QR**. Enter one to eight other member IDs in the same workspace and a whole number of hours from 1 to 168. Select **Create link**. Copy the link or use the locally generated QR code.

Recipients must sign in and have their own datasource binding and read permission. Each view runs and audits a new query using the recipient's current permissions. Only standard single-page screens with direct PostgreSQL projections of two to eight columns from one table are supported. The limit is 100 rows. Queries with their own filters, aggregates and knowledge-library records are excluded. Editing the saved screen, rotating the link, revoking access or reaching expiry invalidates the previous link. Manage existing member shares separately.

## v8.10 Request publication, review and take a screen offline

Open a saved screen in **Dashboards** and create an active private link for its current revision. Open **Publication**, enter a reason and select **Request publication**. Another workspace administrator approves or rejects it under **Publication reviews**. Every action requires a reason of 1 to 200 characters. Administrators cannot approve their own requests.

Only the existing named recipients who still have access can see the entry under **Published screens**. Opening it executes the query with the viewer's current permissions. After editing a screen or rotating a link, withdraw the previous request and submit the new revision. Withdrawing a pending request keeps its link. Withdrawing a published screen or taking it offline revokes the matching link in the same transaction. A newly rotated link and separate member shares remain independent.

## Operations and troubleshooting notes

### v8.10.2 · Excel import and first query

Check the gateway and import permissions on the Data Sources page. Initialize personal file queries in one step or review the status of an existing managed PostgreSQL configuration.

As a Q&A administrator, open Ask about a spreadsheet. After the checks pass, select Initialize, upload and preview a file, then select Save and ask. Choose a sheet and ask “How many rows are there?” Personal mode requires no model. Managed PostgreSQL requires separate reader and provisioning accounts and a personal binding.

### v8.10.1 · MCP row access by user and role

HTTP MCP queries can restrict rows on one PostgreSQL table by current user and role. Missing trusted identities or conflicting scopes block execution.

Configure human delegation and a row scope for a dedicated read-only Agent. Compare two users, revoke a role and check the audit trail.

### v8.10.0 · Enterprise BI catalog

The enterprise BI catalog adds publication requests, independent review, recipient-scoped access and withdrawal. Taking a published screen offline revokes the named link bound to that publication.

Request publication for a screen with a named link. A different workspace administrator reviews the request. Only eligible recipients of the approved link can view it. Withdrawal leaves separately issued links and independent member shares intact.

### v8.9.0 · Share by link and QR code

Share a personal BI screen with named members through a time-limited link or a locally generated QR code. Each recipient must sign in. Every view runs and audits queries with the recipient’s current permissions.

Select one to eight members of the same workspace in Dashboards. Links support eligible PostgreSQL single-table detail queries, last up to seven days and can be revoked early.

### v8.8.0 · Personal BI from Q&A

Create a personal BI screen from a Q&A result or add a card to an eligible screen. A screen can hold up to six cards. Reopening it runs queries with current permissions.

Choose Generate BI screen on an audited personal answer with complete results. Only unshared standard single-page personal screens accept new cards. Duplicate records and stale revisions are rejected.

### v8.7.0 · Governed cache sources

Q&A users can read approved Redis or Valkey metrics mapped to their identity and workspace. The gateway authorizes and audits each read. The feature is off by default.

In a new chat, select an authorized live metric and choose Read metric. Only individually mapped interactive sessions are supported. Workspaces with enterprise data access controls enabled are excluded.

### v8.6.0 · Query result cache

Eligible CSV and XLSX file previews can use a short-lived cache. The preview shows the age at gateway review and the expiry interval. Each request rechecks access and records a separate audit event.

The gateway setting managed_files.preview_cache_ttl_seconds defaults to 0. Set 1 to 60 to enable. Only complete unmasked, unfiltered, read-only PostgreSQL managed file previews generated by the server and at most 128 KiB are eligible. Up to 32 entries are retained per process. Age is measured at gateway review. This cache excludes general Q&A, enterprise-managed workspaces and arbitrary SQL.

### v8.5.0 · Executed SQL details

SQL details distinguish the proposed query from the statement sent to the gateway. Supported queries with a gateway receipt show redacted structure and the original audit ID.

Enable SQL display in Q&A settings and open SQL details on a new answer. Coverage is limited to single-table PostgreSQL and MySQL projections of currently authorized fields. A history refresh retains the original audit ID. Revocation hides details. Later gateway rewrites, physical execution plans and isolation values are excluded.

### v8.4.0 · Query progress

With logging enabled and permissions current, expand a Q&A record to see recorded processing stages, durations and failures.

Enable logging in Q&A settings and ask again. Open Query progress for the new record. Recorded timings end at result review and exclude final storage and browser rendering. Unrecorded stages are not inferred. Revocation blocks access.

### v8.3.0 · Knowledge selection for Q&A

New Q&A conversations can select one authorized knowledge base for glossary terms and SQL examples. History access follows current knowledge permissions.

In Business semantics, administrators select an existing PostgreSQL or MySQL source, materials and members. Choose the source and then a knowledge base in a new personal conversation. Start a new conversation to switch. File sources, embeds, delegated keys, published metrics and cross-user sharing do not support this selection.

### v8.2.0 · Access templates and impact review

Reusable templates in the enterprise access center compare per-member and per-table changes before submission, including new, removed and changed scopes.

A template holds registered tables and one row scope. Assign it to recipients and review the impact list. Editing a template rechecks every reference. Reload and preview again after a revision conflict.

### v8.1.0 · Enterprise data access center

The Q&A enterprise access center assigns approved tables in a dedicated PostgreSQL workspace to users, roles, departments and their descendants. Preview personal, department or subtree row scopes before applying, revoking and auditing grants.

Start in a dedicated test workspace. Bind PostgreSQL for each member and grant the necessary read-only tables and columns at the gateway. In Enterprise access, create departments and roles, map members to employee identifiers, register tables and text isolation columns, then select recipients, row scopes and tables. Subtree recipients include descendant members. Row scopes use each member's own department as the root. Preview, confirm and check with ordinary accounts from two departments. To revoke, remove the grant, preview and apply. Enrollment sets the entire workspace to default deny, including administrators. Removing the final grant does not reopen access. This applies to bound Q&A users. Shared MCP keys do not identify employees.

### v7.20.10 · Report access and core regression

Dashboard switches and closure clear old cards. Failed reads clear prior content. Screen configuration exports recheck saved revisions and current permissions.

Save changes before export. If a grant or revision changes, reopen the dashboard for review. Exports contain screen settings and still require current access to reload.

### v7.20.9 · Grant updates and revocation

Policy edits and removals compare the policy identity, revision, column grants and server version tag before writing. A mismatch stops submission and prompts a fresh review.

For HTTP 428, check that the proxy preserves ETag responses and If-Match requests. For HTTP 412, reload and review the current policy before retrying. Check which entries already succeeded in a serial submission.

### v7.20.8 · Model diagnostics

Model settings now distinguish access, provider connectivity, parameters and save status. Bailian and Spark options are available, and late test responses no longer overwrite a new form.

Use a Q&A system administrator account with access to this workspace. Save before testing the connection. Reload on a conflict or an uncertain save. Model connection tests do not run a database query. See Data sources for database setup.

### v7.20.7 · Q&A error handling

Q&A distinguishes model, gateway, session, conversation and stream failures. Incomplete responses preserve the draft and do not appear as completed answers.

For gateway issues, check personal access, table and column grants, and auditing. For model issues, test connectivity and check the available fields. If the stream ends early or result loading fails after completion, reopen history before retrying.

### v7.20.6 · Single-sheet row counts

Start a new Q&A conversation on a managed file with one selected sheet to count visible rows. Counts require complete results under current grants. The limit is 999 visible rows or the lower gateway limit.

### v7.20.5 · File deletion status

Removal now shows the target name and blocks duplicate submissions. Confirmed removals clear stale choices and report list refresh failures separately.

Check the name before removal. If the operation was confirmed but the list could not be verified, reopen Data sources. If the outcome is unknown, check the list and gateway audit log before submitting again.

### v7.20.4 · Source selection and previews

Personal access checks remain available after selecting a source or table. The workspace discards stale lists and distinguishes access denial, missing resources and unavailable preview services.

Select a source and expand database setup. Check the source selected under Personal access and choose Check access. This check reports current visibility. Each question still needs a fresh authorization decision.

### v7.20.3 · Workbook import checks

CSV and XLSX source names and descriptions now use character limits. Import feedback distinguishes invalid sheets, unavailable managed storage, name conflicts and refresh failures after creation.

Preview a CSV or XLSX file up to 4 MiB and check the headers, column types and sheet selection before submitting. Use up to 50 characters for the name and 512 for the description. If creation was confirmed or the save result is uncertain, refresh the list before retrying.

### v7.20.2 · Q&A sign-in recovery

Q&A sign-in identifies initial password changes, invalid sessions, expired credentials, workspace loading failures and blocked storage. New conversations remain available when history fails to load.

If prompted to change an initial password, ask the administrator for a reset. For workspace errors, check membership and the data source service. Allow session storage for this site. Sign-in can proceed without persistent display preferences.

### v7.20.1 · Console session confirmation

The console confirms the user profile before saving a session after sign-in or MFA. The login page gives recovery steps for invalid or expired sessions, profile failures and browser storage errors.

If the console stays on the login page after HTTP 200, follow the prompt to check device and server clocks, site storage permissions and proxy forwarding for login and profile requests. Use a fresh verification code when signing in again. Report only the version, time and response status. Keep passwords, tokens, codes and request headers private.
