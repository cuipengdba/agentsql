-- A prior release has no directory authority. Retire its managed users
-- and delegated authority before removing the directory binding.
UPDATE agents SET credential_revoked_at=CURRENT_TIMESTAMP, credential_revision=credential_revision+1,
  previous_api_key_hash=NULL, previous_api_key_expires_at=NULL
WHERE credential_owner_user_id IS NOT NULL AND credential_revoked_at IS NULL;
DROP INDEX agents_directory_credential_owner;
ALTER TABLE agents DROP COLUMN credential_owner_user_id;

UPDATE users SET status='disabled', updated_at=CURRENT_TIMESTAMP
WHERE EXISTS (SELECT 1 FROM scim_directory_users d WHERE d.tenant_id=users.tenant_id AND d.user_id=users.id);

UPDATE admin_refresh_families SET revoked_at=CURRENT_TIMESTAMP
WHERE revoked_at IS NULL AND EXISTS (
  SELECT 1 FROM scim_directory_users d WHERE d.tenant_id=admin_refresh_families.tenant_id AND d.user_id=admin_refresh_families.user_id
);

UPDATE task_read_grant_requests SET status='rejected', reviewer_user_id=NULL, reviewed_at=CURRENT_TIMESTAMP
WHERE status IN ('pending','approved') AND EXISTS (
  SELECT 1 FROM scim_directory_users d WHERE d.tenant_id=task_read_grant_requests.tenant_id AND d.user_id=task_read_grant_requests.requester_user_id
);

UPDATE task_read_grants SET revoked_at=CURRENT_TIMESTAMP
WHERE revoked_at IS NULL AND EXISTS (
  SELECT 1 FROM scim_directory_users d WHERE d.tenant_id=task_read_grants.tenant_id AND d.user_id=task_read_grants.issuer_user_id
);

DELETE FROM user_roles WHERE EXISTS (
  SELECT 1 FROM scim_directory_users d WHERE d.tenant_id=user_roles.tenant_id AND d.user_id=user_roles.user_id
);

DROP TABLE scim_group_members;
DROP TABLE scim_groups;
DROP TABLE scim_directory_users;
DROP TABLE scim_directories;
