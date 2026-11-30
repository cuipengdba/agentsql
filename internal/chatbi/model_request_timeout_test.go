package chatbi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadConfigModelRequestTimeout(t *testing.T) {
	for _, test := range []struct {
		millis int
		valid  bool
	}{
		{0, true}, {1000, true}, {150000, true}, {180000, true},
		{-1, false}, {999, false}, {180001, false},
	} {
		t.Run(fmt.Sprint(test.millis), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "chatbi.yaml")
			config := fmt.Sprintf("store_path: /fixture/chatbi.db\ngateway: https://example.invalid/mcp\nmodel_request_timeout_ms: %d\n", test.millis)
			if err := os.WriteFile(file, []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadConfig(file)
			if test.valid && (err != nil || loaded.ModelRequestTimeoutMS != test.millis) {
				t.Fatalf("valid model wait %d rejected: %v", test.millis, err)
			}
			if !test.valid && err == nil {
				t.Fatal("invalid model request wait accepted")
			}
		})
	}
}

type modelBudgetTransport struct {
	remaining time.Duration
}

func (transport *modelBudgetTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	deadline, _ := request.Context().Deadline()
	transport.remaining = time.Until(deadline)
	return nil, errors.New("fixture model unavailable")
}

func TestBoundedModelRequestKeepsCallerDeadline(t *testing.T) {
	model := OpenAIModel{}
	if model.requestTimeout() != 3*time.Minute {
		t.Fatal("model request default changed")
	}

	const budget = 12 * time.Second
	clock := &modelBudgetTransport{}
	model.Transport = clock
	model.RequestTimeout = budget

	modelConfig := ModelConfig{Model: "test", Endpoint: "https://example.invalid/v1"}
	columns := []Column{{Schema: "public", Table: "orders", Name: "amount", DataType: "numeric"}}
	if _, err := model.Generate(context.Background(), modelConfig, "pg", "total amount", columns); !errors.Is(err, ErrModel) {
		t.Fatalf("transport failure did not close the model request: %v", err)
	}
	if clock.remaining < budget-time.Second || clock.remaining > budget {
		t.Fatalf("model request deadline = %s, want %s", clock.remaining, budget)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := model.Generate(ctx, modelConfig, "pg", "total amount", columns); !errors.Is(err, ErrModel) {
		t.Fatalf("transport failure did not close the model request: %v", err)
	}
	if clock.remaining <= 0 || clock.remaining > 2*time.Second {
		t.Fatalf("model request extended shorter caller deadline: %s", clock.remaining)
	}
}
