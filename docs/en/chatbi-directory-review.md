# v8.18.0 Review Q&A identity links and suspensions

Q&A administrators can review existing gateway identities one person at a time and confirm a link or suspension on the same page. The `agentsql chatbi sync-users` command remains available for batch work. Each interface requires its own preview and confirmation.

## Check personal bindings first

Configure an HTTPS gateway for Q&A and create personal source bindings for each employee. Check that the gateway returns the identity and status. The action is unavailable for administrators, externally sourced accounts and suspended accounts.

## Link an employee

1. Sign in as a Q&A administrator, open Users, locate the account and select Review identity.
2. Select Preview link. Check the account ID, identity reference, workspace and source IDs against the gateway configuration. The reference helps with review. The system never links accounts by display name.
3. Select Confirm identity link within five minutes. The service rechecks bindings and directory status, records the actor and change, and requires the employee to sign in again. This does not add data privileges.

## Suspend a linked account

Select Check suspension. Only a unanimous disabled status across all linked sources exposes Suspend this account. Confirmation affects every workspace for that account and invalidates current sessions. Reactivation upstream does not automatically restore the Q&A account.

## When to review manually

- Check mappings before proceeding if names coincide, several accounts identify the same person, bindings change or the directory is unavailable. Other unlinked personal bindings must also return status to rule out duplicate ownership.
- Preview again if the review expires or the person changes. If no receipt arrives, refresh Users and check account status and the management audit before deciding whether to retry.

[Chinese](../chatbi-directory-review.md) · [Batch operations and recovery](CHATBI-DIRECTORY.md)
