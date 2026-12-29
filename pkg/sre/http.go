package sre

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var (
	responseTimeBuckets = []float64{2, 5, 10, 50, 100, 250, 500, 1000, 2500, 5000}
)

const (
	reqsName    = "http_requests_total"
	latencyName = "http_request_duration_milliseconds"
	// unmatched is the path label for a request that matched no chi route.
	unmatched = "unmatched"
)

// sreMiddleware is a handler that exposes prometheus metrics and otel traces for the number of requests, the latency
// and the response size, partitioned by status code, method and HTTP path.
type sreMiddleware struct {
	reqs    *prometheus.CounterVec
	latency *prometheus.HistogramVec
}

// HttpMiddleware returns a new Middleware handler with prometheus metrics, and tracing. It expects a chi router: the
// path label holds the matched chi route pattern, such as /users/{id}, or "unmatched" when no route matched.
//
// Install it with the router's Use, as r.Use(HttpMiddleware(name)). Wrapping a whole router, as in
// HttpMiddleware(name)(router), runs it before routing, so every request is labeled "unmatched".
func HttpMiddleware(appName string) func(next http.Handler) http.Handler {
	var m sreMiddleware

	m.reqs = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        reqsName,
			Help:        "How many HTTP requests processed, partitioned by status code, method and HTTP path.",
			ConstLabels: prometheus.Labels{"service": appName},
		},
		[]string{"code", "method", "path"},
	)
	prometheus.MustRegister(m.reqs)

	m.latency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:        latencyName,
		Help:        "How long it took to process the request, partitioned by status code, method and HTTP path.",
		ConstLabels: prometheus.Labels{"service": appName},
		Buckets:     responseTimeBuckets,
	},
		[]string{"code", "method", "path"},
	)
	prometheus.MustRegister(m.latency)
	return m.handler
}

func (m sreMiddleware) handler(next http.Handler) http.Handler {
	fn := func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// otelhttp starts the server span, continuing any incoming trace, and the only span for the request.
		operation := r.Method + " " + r.URL.Path
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		otelhttp.NewHandler(next, operation).ServeHTTP(ww, r)

		// chi fills in the route pattern while routing, so read it after the handler returns.
		path := unmatched
		if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePattern() != "" {
			path = rctx.RoutePattern()
		}
		// A handler that never writes gets the 200 net/http sends.
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		code := http.StatusText(status)
		m.reqs.WithLabelValues(code, r.Method, path).Inc()
		m.latency.WithLabelValues(code, r.Method, path).Observe(float64(time.Since(start).Nanoseconds()) / 1000000)
	}
	return http.HandlerFunc(fn)
}
