package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/cuipengdba/agentsql/internal/repair"
	"github.com/stretchr/testify/require"
)

func TestRepairCommand(t *testing.T) {
	args := []string{"repair", "plan-customer-tier", "--datasource", "ds-allowed", "--id", "15", "--revision", "8", "--from", "0", "--to", "2"}
	run := func(args []string) (string, error) {
		var out bytes.Buffer
		cmd := newRootCommand()
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
	body, err := run(args)
	require.NoError(t, err)
	var p repair.Plan
	require.NoError(t, json.Unmarshal([]byte(body), &p))
	require.Equal(t, "SELECT id, support_tier, revision FROM public.customers WHERE id = 15 AND support_tier = 0 AND revision = 8", p.Preview)
	require.Equal(t, "UPDATE public.customers SET support_tier = 2, revision = 9 WHERE id = 15 AND support_tier = 0 AND revision = 8", p.Apply.SQL)
	require.Equal(t, "SELECT id, support_tier, revision FROM public.customers WHERE id = 15 AND support_tier = 2 AND revision = 9", p.Verify)
	require.Equal(t, "UPDATE public.customers SET support_tier = 0, revision = 10 WHERE id = 15 AND support_tier = 2 AND revision = 9", p.Compensate.SQL)
	require.Equal(t, "ds-allowed", p.Apply.DatasourceID)
	require.Equal(t, p.Apply.DatasourceID, p.Compensate.DatasourceID)
	for _, pair := range []struct {
		idx   int
		value string
	}{{3, "bad ds"}, {5, "0"}, {7, "0"}, {7, "9223372036854775806"}, {9, "-1"}, {11, "4"}, {11, "0"}} {
		a := append([]string{}, args...)
		a[pair.idx] = pair.value
		body, err = run(a)
		require.Error(t, err)
		require.Empty(t, body)
	}
}
