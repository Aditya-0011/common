package grpcx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestMetricsInterceptorRecordsCodes(t *testing.T) {
	m := newServerMetrics()
	intercept := m.interceptor()

	ok := func(context.Context, any) (any, error) { return "done", nil }
	notFound := func(context.Context, any) (any, error) { return nil, status.Error(codes.NotFound, "missing") }

	info := &grpc.UnaryServerInfo{FullMethod: "/auth.AuthService/Login"}
	for range 2 {
		if _, err := intercept(context.Background(), nil, info, ok); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := intercept(context.Background(), nil, info, notFound); status.Code(err) != codes.NotFound {
		t.Fatalf("error = %v, want NotFound passed through", err)
	}

	if got := testutil.ToFloat64(m.handled.WithLabelValues("auth.AuthService", "Login", "OK")); got != 2 {
		t.Fatalf("OK count = %v, want 2", got)
	}
	if got := testutil.ToFloat64(m.handled.WithLabelValues("auth.AuthService", "Login", "NotFound")); got != 1 {
		t.Fatalf("NotFound count = %v, want 1", got)
	}

	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var count uint64
	for _, f := range families {
		if f.GetName() != "grpc_server_handling_seconds" {
			continue
		}
		for _, metric := range f.GetMetric() {
			count += metric.GetHistogram().GetSampleCount()
		}
	}
	if count != 3 {
		t.Fatalf("histogram sample count = %d, want 3", count)
	}
}

func TestSplitMethod(t *testing.T) {
	for full, want := range map[string][2]string{
		"/manager.v1.PortfolioService/ListProjects": {"manager.v1.PortfolioService", "ListProjects"},
		"/grpc.health.v1.Health/Check":              {"grpc.health.v1.Health", "Check"},
		"bogus":                                     {"unknown", "unknown"},
	} {
		service, method := splitMethod(full)
		if service != want[0] || method != want[1] {
			t.Fatalf("splitMethod(%q) = %q, %q; want %q, %q", full, service, method, want[0], want[1])
		}
	}
}

func TestMetricsAddrFromEnv(t *testing.T) {
	t.Setenv("METRICS_ADDR", "")
	if got, err := MetricsAddrFromEnv("127.0.0.1:9298"); err != nil || got != "127.0.0.1:9298" {
		t.Fatalf("default = %q, %v", got, err)
	}
	t.Setenv("METRICS_ADDR", "127.0.0.1:9999")
	if got, err := MetricsAddrFromEnv("127.0.0.1:9298"); err != nil || got != "127.0.0.1:9999" {
		t.Fatalf("override = %q, %v", got, err)
	}
	t.Setenv("METRICS_ADDR", "9999")
	if _, err := MetricsAddrFromEnv("127.0.0.1:9298"); err == nil {
		t.Fatal("expected an error for an address without a port")
	}
}

func TestMetricsServerServesOnlyMetrics(t *testing.T) {
	m := newServerMetrics()
	m.handled.WithLabelValues("tools.ToolsService", "Ping", "OK").Inc()
	handler := newMetricsServer("127.0.0.1:0", m.registry).Handler

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, name := range []string{"grpc_server_handled_total", "go_goroutines", "process_cpu_seconds_total"} {
		if !strings.Contains(body, name) {
			t.Fatalf("metrics output is missing %s", name)
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/ status = %d, want 404", rec.Code)
	}
}
