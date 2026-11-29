package chatbi

import "testing"

func TestSharedDashboardProjectionAcceptsBoundedPostgreSQLColumns(t *testing.T) {
	actual, err := sharedDashboardProjection(`SELECT order_no, amount, units FROM public.orders LIMIT 20`)
	want := `SELECT "order_no", "amount", "units" FROM "public"."orders" LIMIT 20`
	if err != nil || actual != want {
		t.Fatalf("SQL = %s, want %s, err = %v", actual, want, err)
	}
}

func TestSharedDashboardProjectionRefusesPrivateFiltersAndAmbiguousShape(t *testing.T) {
	cases := map[string]string{
		"filter":       "SELECT order_no, amount FROM public.orders WHERE id = 10",
		"duplicate":    "SELECT order_no, amount, amount FROM public.orders",
		"unqualified":  "SELECT order_no, amount FROM orders",
		"table alias":  "SELECT order_no, amount FROM public.orders o",
		"column alias": "SELECT order_no, amount AS renamed FROM public.orders",
		"large limit":  "SELECT order_no, amount FROM public.orders LIMIT 101",
		"aggregate":    "SELECT region, SUM(amount) FROM public.orders GROUP BY region",
		"expression":   "SELECT order_no, amount + 1 FROM public.orders",
		"wildcard":     "SELECT * FROM public.orders",
		"sort":         "SELECT order_no, amount FROM public.orders ORDER BY order_no",
		"nested query": "SELECT order_no, (SELECT amount FROM public.orders LIMIT 1) FROM public.orders",
	}
	for name, sql := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := sharedDashboardProjection(sql); err == nil {
				t.Fatal("unexpected shared chart acceptance")
			}
		})
	}
}
