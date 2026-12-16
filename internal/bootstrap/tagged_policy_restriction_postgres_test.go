package bootstrap

import (
	"fmt"
	"path/filepath"
	"testing"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	postgrescontainer "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestTaggedPolicyRestrictionWithPostgresCatalog(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a disposable PostgreSQL container")
	}
	ctx := bootstrapDockerTestContext(t)
	const database, user, password = "agentsql", "agentsql", "test-data-tag-instance"
	container, err := postgrescontainer.Run(ctx, "postgres:18",
		postgrescontainer.WithDatabase(database), postgrescontainer.WithUsername(user),
		postgrescontainer.WithPassword(password), postgrescontainer.BasicWaitStrategies())
	if container != nil {
		testcontainers.CleanupContainer(t, container)
	}
	require.NoError(t, err)
	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	connection, err := pgx.Connect(ctx, fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable",
		user, password, host, port.Port(), database))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close(ctx) })
	_, err = connection.Exec(ctx, "CREATE TABLE public.tag_fixture(id int PRIMARY KEY, contact text)")
	require.NoError(t, err)
	_, err = connection.Exec(ctx, "INSERT INTO public.tag_fixture VALUES (1, 'example')")
	require.NoError(t, err)

	control, err := store.OpenWithSecret(ctx, filepath.Join(t.TempDir(), "control.db"), bootstrapTestSecret)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, control.Close()) })
	business := executor.NewGateway(false)
	t.Cleanup(func() { require.NoError(t, business.CloseAll()) })
	runtime := &Runtime{Store: control, business: business, secret: bootstrapTestSecret}
	datasource, err := control.Datasources().Create(ctx, model.Datasource{
		ID: "tag-datasource", Name: "Tagged fixture", DBType: "postgres", Host: host, Port: port.Int(),
		Database: database, Username: user, TLSMode: "disable", ConnLimit: 4, StmtTimeoutMS: 5000, RowLimit: 100,
	}, password)
	require.NoError(t, err)
	_, hash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	agent, err := control.Agents().Create(ctx, model.Agent{
		ID: "tag-agent", Name: "tag-agent", Status: "active", Level: "readonly", APIKeyHash: hash,
	})
	require.NoError(t, err)
	columns := "id,contact"
	policy, err := control.Policies().Create(ctx, model.Policy{
		ID: "tagged-catalog-policy", DatasourceID: datasource.ID, AgentID: agent.ID,
		ObjectType: "column", ObjectName: "public.tag_fixture", Action: "allow", Columns: &columns,
	})
	require.NoError(t, err)
	// Exercise the quoted catalog proof produced by the policy console.
	const proof = `SELECT "id", "contact" FROM "public"."tag_fixture"`
	initialRevision := policy.Revision
	policy, err = runtime.BindPostgresColumnPolicy(ctx, policy.ID, policy.Revision, proof)
	require.NoError(t, err)
	require.Len(t, policy.ColumnPermissions, 4)
	require.Equal(t, initialRevision+1, policy.Revision)
	require.NotNil(t, policy.RelationBindingID)
	_, err = runtime.BindPostgresColumnPolicy(ctx, policy.ID, initialRevision, proof)
	require.ErrorIs(t, err, store.ErrRevisionMismatch)
	confirmed, err := control.Policies().Get(ctx, policy.ID)
	require.NoError(t, err)
	require.Equal(t, policy.Revision, confirmed.Revision)
	require.Equal(t, policy.RelationBindingID, confirmed.RelationBindingID)
	require.ElementsMatch(t, policy.ColumnPermissions, confirmed.ColumnPermissions)
	const tag, actor = "contact", "directory-operator"
	_, err = control.CreateDataTag(ctx, actor, tag, "Contact")
	require.NoError(t, err)
	_, err = control.AttachDataTagColumn(ctx, actor, tag, policy.ID, 2, policy.Revision)
	require.NoError(t, err)
	old, err := control.PreviewTaggedPolicyRestriction(ctx, tag, policy.ID)
	require.NoError(t, err)

	_, err = connection.Exec(ctx, "ALTER TABLE public.tag_fixture ALTER COLUMN contact TYPE varchar(64)")
	require.NoError(t, err)
	_, err = runtime.RestrictTaggedPolicy(ctx, actor, tag, policy.ID, old.Digest)
	require.ErrorIs(t, err, store.ErrTaggedColumnRevision)
	current, err := control.Policies().Get(ctx, policy.ID)
	require.NoError(t, err)
	require.Equal(t, policy.Revision, current.Revision)
	require.Len(t, current.ColumnPermissions, 4)

	current, err = runtime.BindPostgresColumnPolicy(ctx, current.ID, current.Revision, proof)
	require.NoError(t, err)
	_, err = control.AttachDataTagColumn(ctx, actor, tag, current.ID, 2, current.Revision)
	require.NoError(t, err)
	fresh, err := control.PreviewTaggedPolicyRestriction(ctx, tag, current.ID)
	require.NoError(t, err)
	require.NotEqual(t, old.Digest, fresh.Digest)
	applied, err := runtime.RestrictTaggedPolicy(ctx, actor, tag, current.ID, fresh.Digest)
	require.NoError(t, err)
	require.Equal(t, current.Revision+1, applied.AppliedRevision)
	current, err = control.Policies().Get(ctx, current.ID)
	require.NoError(t, err)
	require.Len(t, current.ColumnPermissions, 2)
	for _, permission := range current.ColumnPermissions {
		require.Equal(t, "id", permission.ColumnName)
	}
}
