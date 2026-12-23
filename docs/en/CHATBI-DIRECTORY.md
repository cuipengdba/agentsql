# Control Q&A accounts with AgentSQL gateway user status

[Simplified Chinese](../CHATBI-DIRECTORY.md) · [Q&A deployment and personal connections](CHATBI.md)

Starting with v8.10.6, teams with personal Q&A connections can maintain employment status in the gateway. Once an operator confirms a link, Q&A checks gateway status at sign-in, session verification and data access rechecks. After the gateway disables a person, the next check blocks access even before a batch sync. There is no second roster to maintain.

Q&A keeps its own accounts, sign-in methods, workspaces, roles and data permissions. Sync never creates accounts, copies passwords, renames people, adds members, grants data access or automatically reactivates users. Configure CAS sign-in and application assertions separately. Accounts without confirmed links retain their existing behavior.

## Before enabling

1. Upgrade the gateway and every Q&A node to a version supporting these checks. Older nodes cannot enforce them. Back up the encrypted Q&A store and its keys. Run the commands on the Q&A host using the service configuration and protected secret environment.
2. Use an HTTPS gateway in the Q&A configuration. Set `gateway_ca_file` for a private certificate authority. Permit the Q&A host to reach `POST /api/v1/integrations/sqlbot/identity-status` and the existing personal connection endpoints on the gateway. No new roster configuration is required.
3. Follow the [personal connection instructions](CHATBI.md) to verify each mapping between a Q&A user, workspace, datasource and gateway person. Use personal PostgreSQL or MySQL database mappings. Personal files and derived import bindings cannot establish identity. The gateway bootstrap administrator, Q&A administrators, Q&A user 1 and nonlocal Q&A accounts are ineligible. Avoid enrolling shared accounts and public guests.
4. Pilot one ordinary user. Enrollment invalidates previous Q&A sign-in tokens. In workspaces using enterprise access policies, a change to the user record invalidates the previous identity fingerprint. Arrange for an administrator to preview and confirm the affected policy again. Sync leaves history and existing grants in place.

## Preview and confirm enrollment

This example uses Q&A user ID 42. Omit `--user 42` in both commands to review all candidates. Repeat `--user` to select several people.

```sh
cfg=/etc/agentsql/chatbi.yaml
agentsql chatbi sync-users --config "$cfg" --enroll --user 42
```

The following example row identifies local workspace 1 and Q&A datasource 27. A preview with pending changes also includes a 64-character hexadecimal `digest`.

```json
{"user_id":"42","action":"enroll","subject_ref":"08e740e6832c82fe","sources":[{"workspace_id":"1","datasource_id":"27"}]}
```

Check the Q&A user ID, sources and action in each row of `users`. The gateway authenticates the personal connector and verifies the binding ID, Q&A user ID, workspace and datasource name. It returns a fingerprint derived from stable tenant and person IDs. The preview shows the first 16 characters for comparison. Once confirmed, the encrypted Q&A user record stores the full fingerprint and reviewed mappings. Names, email addresses and login names never determine a match.

```sh
agentsql chatbi sync-users --config "$cfg" --enroll --user 42 --apply REVIEWED_ENROLLMENT_DIGEST
```

Replace the placeholder with the digest from the reviewed preview. Confirmation checks the mappings again using the same selection. A successful response has `applied` set to `true`. Ask the user to sign in again. After adding or changing personal mappings, run `--enroll` again to review the new sources. The gateway person must remain the same.

## Routine suspensions

Disable the person in the gateway or through its configured SCIM directory. Online checks take effect immediately. To persist the suspension locally, preview the plan, review the changes and confirm.

```sh
agentsql chatbi sync-users --config "$cfg"
agentsql chatbi sync-users --config "$cfg" --apply REVIEWED_SUSPENSION_DIGEST
```

| Action | Meaning |
| --- | --- |
| `enroll` | A new link or a change of sources for the same person awaits approval. |
| `linked`, `active` | The link is unchanged or the person is active. |
| `disable` | Every confirmed source reports the same person as disabled. Confirmation suspends Q&A sign-in and updates the authentication revision. |
| `local_disabled`, `unlinked` | The account is already disabled locally or has no eligible personal connection. |
| `review` | Check for duplicate links, a different person, changed connections, withdrawn query roles, unavailable tenant or network failure. This row is skipped. |

`changes` counts eligible changes. `review` counts people needing investigation. No digest is returned if there are no changes. A network error, HTTP 401 or 403, invalid response or revocation of a single connection cannot cause a global suspension. Another confirmed working connection can establish the same person's active status. Workspace and datasource permissions are checked independently. If every proof is unavailable, online access is denied and local status remains unchanged.

## Review and recovery

- Check the `reason` on each `review` row. For `source_unavailable`, check the connector credentials, query permission, certificates and network. For `sources_changed`, review the personal connections again. Investigate ownership before acting on `subject_mismatch` or `ambiguous_owner`. For `status_changed`, preview again after gateway status stabilizes. Only active people can enroll.
- If a gateway status, mapping revision, local user or connection changed before confirmation, preview again. Q&A commits approved changes, authentication revision increments, legacy token invalidation and `user.directory.enroll` or `user.directory.disable` audit events in one local transaction. If a commit result is uncertain, preview again before retrying.
- Suspension preserves workspaces, datasources, history and personal files. Restoring gateway status does not undo a committed local suspension. A Q&A administrator must approve and restore access manually. If only online checks blocked access, still-valid credentials can work again after gateway recovery.
- After connector rotation or revocation, verify and repair the [personal connection](CHATBI.md). Re-enrollment cannot assign the Q&A account to another person. Mobile OIDC proof remains mandatory where configured. API keys, embedded pages and assistants also check the linked person's status.
- Each person can have up to 32 reviewed personal connections. The combined local user and binding scan is limited to 50,000 encrypted records and 64 MiB. Exceeding either limit aborts the operation. Keep previews within the trusted operator team to protect user IDs and fingerprints.
