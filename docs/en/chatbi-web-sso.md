# v8.19.0 Open Q&A from an enterprise portal

Add a regular **Ask about data** link to your portal pointing to your own `https://qa.example.org/sso/start`. Employees follow the link to your identity provider (IdP). The IdP decides whether an existing corporate session is sufficient. After sign-in, employees enter their default Q&A workspace, select an authorized source and ask a question.

This entry point is off by default. Complete the steps below first. Replace all sample domains, tenant names, roles and IDs. The static website demo does not offer enterprise sign-in.

## 1. Identify the three URLs

| URL | Where to use it |
| --- | --- |
| `https://qa.example.org/sso/start` | Link here from the portal. Open it directly in the browser, without username, role or redirect parameters. |
| `https://gw.example.org/api/v1/auth/oidc/callback` | Register this gateway callback with the IdP. It must exactly match the gateway’s `redirect_url`. |
| `https://qa.example.org/sso/callback` | Set this fixed return address in both services. The gateway redirects the browser here after authentication. |

These instructions use v8.19.0 for both services. A CAS-only installation needs an OIDC identity provider first. Back up configuration and storage, then verify that a local administrator can still sign in from the Q&A home page. Serve both sites over HTTPS. Preserve the original Host and port at the reverse proxy, allow secure cookies and exclude authentication parameters, request bodies and credentials from logs. Q&A must also trust the certificate presented by the same gateway.

## 2. Configure the gateway and existing employees

Merge the example into the gateway’s `/etc/agentsql/config.yaml`. If the console already uses OIDC, review the current settings, keep them and add just the three `web_qa` fields to the existing `auth.oidc` section. In a container deployment, edit the mounted configuration file.

```yaml
auth:
  oidc:
    enabled: true
    issuer_url: https://id.example.org/realms/staff
    client_id: agentsql-gateway
    client_secret_env: AGENTSQL_OIDC_CLIENT_SECRET
    redirect_url: https://gw.example.org/api/v1/auth/oidc/callback
    tenant_id: tenant_default
    username_claim: preferred_username
    groups_claim: groups
    scopes: [openid, profile, groups]
    auto_provision: false
    group_role_map:
      reporting-staff: [REPLACE_WITH_EXISTING_ROLE_ID]
    web_qa: true
    web_qa_client_id: staff-qa
    web_qa_callback: https://qa.example.org/sso/callback
```

- The IdP assigns the gateway’s `client_id`. Supply its client secret through the service environment. Store only the variable name in YAML. Choose `web_qa_client_id` for the Q&A application, using 1 to 64 ASCII letters, numbers, dots, underscores or hyphens.
- The IdP must support the authorization code flow, PKCE S256, HTTPS discovery and RS256 signatures. Its ID token must include a stable `sub`, a username and a nonempty group claim. Authorization, token and public key endpoints require HTTPS. Omit query strings and fragments from issuer and callback URLs. Review every mapping before changing the provider or issuer. Adapt the claims and scopes to your IdP. Shared OIDC configuration requires a nonempty `group_role_map` using existing role IDs in this tenant. Check existing console group mappings before making changes. See the [authentication reference](AUTHENTICATION-REFERENCE.md).
- Confirm that each employee has an active gateway OIDC account in the specified tenant with `query.execute`. If necessary, an authorized administrator can use `POST /api/v1/users`. Set `auth_provider` to `oidc` and `external_subject` to the actual `sub` received by this client. Supply `username`, `display_name` and least-privilege `role_ids`. Omit the password. Q&A single sign-on never provisions accounts, merges by name or email, or turns group claims from this sign-in into database grants.

## 3. Configure Q&A

Merge these top-level fields into `/etc/agentsql/chatbi.yaml`. Preserve storage paths, secret environment settings, models and the remaining configuration. The application ID and Q&A callback must match exactly on both sides.

```yaml
gateway: https://gw.example.org/mcp
web_oidc_client_id: staff-qa
web_oidc_callback: https://qa.example.org/sso/callback
```

Use exactly `/mcp` for the gateway and `/sso/callback` for the Q&A return path. Omit path prefixes, query strings and fragments. Configure `gateway_ca_file` for private certificates as appropriate. Check the gateway with `agentsqlctl check-config --config /etc/agentsql/config.yaml`. Restart the gateway, then Q&A, using your deployment procedure. The default systemd units are `agentsql.service` and `agentsql-chatbi.service`.

## 4. Check personal bindings and confirm the link

1. Choose an active, ordinary local Q&A account with current membership in its default workspace. Q&A administrators, externally sourced accounts and mobile-only accounts listed in `mobile_oidc_anchors` do not use this entry point.
2. In the gateway console, open **Settings and integrations → Q&A and security gateway → Add mapping**. Select the same employee, a dedicated read-only Agent, the source and schema. Enter the Q&A user ID, workspace ID and mapping name. Review table and column rules, row filters and masking before confirming and enabling the mapping. Use qualified table grants such as `app.orders` on MySQL or `sales.orders` on PostgreSQL. If sign-in succeeds but the first question fails, check the mapped database or schema and confirm that the approved table and columns appear in the preview.
3. Follow the [personal connection guide](CHATBI.md) and inject the connector credential and Agent key through `AGENTSQL_CHATBI_CONNECTOR_TOKEN` and `AGENTSQL_CHATBI_AGENT_KEY` for this invocation only. This example connects Q&A user 42 in workspace 1 to MySQL. Choose an unused Q&A data source ID in place of 27. Match the registered source name. For PostgreSQL, use `--dialect pg`. Check existing bindings before creating new ones.

```sh
agentsql chatbi connect --config /etc/agentsql/chatbi.yaml --workspace 1 --user 42 --datasource 27 --name 'Sales' --dialect mysql --binding-id REPLACE_WITH_GATEWAY_BINDING_ID
```

4. In Q&A, open **Users → Review identity → Preview link**. Check the account, identity reference, workspace and source, then select **Confirm identity link**. Each person may link to only one Q&A account. Review the link again after adding a connection. See [identity links and suspensions](chatbi-directory-review.md).

Each account can have up to 32 reviewed personal connections. Sign-in requires at least one active, confirmed personal database connection in the default workspace. The chosen connection remains the identity anchor for this session. Employees can use other confirmed personal database connections they are authorized to access in the same workspace. Imported files are excluded from this list. Sign-in grants no extra table, column or row access.

## 5. Test, sign out and troubleshoot

- Open the portal link as a test employee and finish signing in within five minutes. Choose an authorized source and ask about a test table, for example “How many rows are in the orders table?” Check the visible count and gateway audit against the expected scope. Separately try an unlinked account, suspend the test employee or remove default workspace membership. Confirm sign-in or further access is denied.
- For a missing entry point, check the Q&A host, `/sso/start`, versions and settings on both sides. For a failed callback, check certificates, Host, cookies, both callbacks and the client IDs. Start again from the portal in the same browser. The sign-in code and backend ticket are each single-use and valid for up to 90 seconds. Do not forward callback URLs or copy tokens.
- If authentication succeeds but Q&A denies access, check the tenant, `sub`, gateway permissions, workspace membership and personal connections. Sign-in requires a unique match. The current directory read limit is 10,000 accounts and 64 MiB of encrypted records. Restore unavailable gateway or directory services before retrying.
- A Q&A web session lasts at most 30 minutes. The browser retains only a Q&A session reference. The server encrypts the identity proof and rechecks the person, membership and personal connection on subsequent requests. Sign in again after the original binding is revoked or replaced. This session cannot switch workspaces, manage API keys, change passwords, manage mobile devices, review identity links or act as an MCP credential.
- Signing out ends only the current Q&A session. Sign out of the portal, IdP, other devices and gateway console separately. When suspending an employee, check the actual status in both the gateway and Q&A. To disable this entry point, remove the portal link, set gateway `web_qa` to `false`, remove both `web_oidc_` fields in Q&A, restart both services and check that old sessions no longer work. Keep local administrator access available.

[Chinese](../chatbi-web-sso.md) · [Batch operations and recovery](CHATBI-DIRECTORY.md)
