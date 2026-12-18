package chatbi

import "testing"

func TestAnnualMetricRequiresYearDimension(t *testing.T) {
	if annualMetric(MetricDefinition{}) {
		t.Fatal("unscoped total treated as year")
	}
	for name, want := range map[string]bool{"calendar_year": true, "YEAR": true, "年度": true, "年份": true, "month": false, "customer_id": false, "financial_year": false} {
		if annualMetric(MetricDefinition{Dimension: &MetricColumn{Name: name}}) != want {
			t.Fatal(name)
		}
	}
}
