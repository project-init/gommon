package sre

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// isolate gives the test its own Prometheus registry, so each test can register its middleware, and restores the
// defaults when it ends.
func isolate(t *testing.T) {
	t.Helper()
	reg := prometheus.NewRegistry()
	oldRegisterer, oldGatherer := prometheus.DefaultRegisterer, prometheus.DefaultGatherer
	prometheus.DefaultRegisterer, prometheus.DefaultGatherer = reg, reg
	t.Cleanup(func() {
		prometheus.DefaultRegisterer, prometheus.DefaultGatherer = oldRegisterer, oldGatherer
	})
}

// requestCount returns the http_requests_total value for one series of service, or 0 when it does not exist.
func requestCount(t *testing.T, service, code, path string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != reqsName {
			continue
		}
		for _, metric := range family.GetMetric() {
			if labelsMatch(metric, map[string]string{"service": service, "code": code, "path": path}) {
				return metric.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func labelsMatch(metric *dto.Metric, want map[string]string) bool {
	found := 0
	for _, label := range metric.GetLabel() {
		if v, ok := want[label.GetName()]; ok {
			if v != label.GetValue() {
				return false
			}
			found++
		}
	}
	return found == len(want)
}

func serve(t *testing.T, router http.Handler, req *http.Request) {
	t.Helper()
	router.ServeHTTP(httptest.NewRecorder(), req)
}

func TestRouteLabelUsesPattern(t *testing.T) {
	isolate(t)
	const service = "route-label"
	r := chi.NewRouter()
	r.Use(HttpMiddleware(service))
	r.Get("/users/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	serve(t, r, httptest.NewRequest(http.MethodGet, "/users/1", nil))
	serve(t, r, httptest.NewRequest(http.MethodGet, "/users/2", nil))

	require.Equal(t, 2.0, requestCount(t, service, "OK", "/users/{id}"))
	require.Equal(t, 0.0, requestCount(t, service, "OK", "/users/1"))
}

func TestMountedSubrouterUsesFullPattern(t *testing.T) {
	isolate(t)
	const service = "mounted-route"
	sub := chi.NewRouter()
	sub.Get("/users/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r := chi.NewRouter()
	r.Use(HttpMiddleware(service))
	r.Mount("/api", sub)

	serve(t, r, httptest.NewRequest(http.MethodGet, "/api/users/1", nil))

	require.Equal(t, 1.0, requestCount(t, service, "OK", "/api/users/{id}"))
}

func TestUnmatchedRoute(t *testing.T) {
	isolate(t)
	const service = "unmatched-route"
	r := chi.NewRouter()
	r.Use(HttpMiddleware(service))
	r.Get("/users/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	serve(t, r, httptest.NewRequest(http.MethodGet, "/nothing/here", nil))

	require.Equal(t, 1.0, requestCount(t, service, "Not Found", "unmatched"))
}

func TestHandlerThatWritesNothingIsOK(t *testing.T) {
	isolate(t)
	const service = "no-write"
	r := chi.NewRouter()
	r.Use(HttpMiddleware(service))
	r.Get("/silent", func(http.ResponseWriter, *http.Request) {})

	serve(t, r, httptest.NewRequest(http.MethodGet, "/silent", nil))

	require.Equal(t, 1.0, requestCount(t, service, "OK", "/silent"))
}

func TestTraceparentContinuesOneServerSpan(t *testing.T) {
	isolate(t)
	prevProvider, prevPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevPropagator)
	})
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})

	const service = "trace"
	r := chi.NewRouter()
	r.Use(HttpMiddleware(service))
	r.Get("/traced", func(w http.ResponseWriter, req *http.Request) {
		_, child := otel.Tracer(service).Start(req.Context(), "child")
		child.End()
		w.WriteHeader(http.StatusOK)
	})

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	const parentID = "00f067aa0ba902b7"
	req := httptest.NewRequest(http.MethodGet, "/traced", nil)
	req.Header.Set("traceparent", "00-"+traceID+"-"+parentID+"-01")
	serve(t, r, req)

	require.Len(t, recorder.Ended(), 2)

	var server, child sdktrace.ReadOnlySpan
	servers := 0
	for _, span := range recorder.Ended() {
		switch {
		case span.SpanKind() == trace.SpanKindServer:
			servers++
			server = span
		case span.Name() == "child":
			child = span
		}
	}
	require.Equal(t, 1, servers)
	require.Equal(t, traceID, server.SpanContext().TraceID().String())
	require.Equal(t, parentID, server.Parent().SpanID().String())
	require.NotNil(t, child)
	require.Equal(t, server.SpanContext().SpanID(), child.Parent().SpanID())
}
