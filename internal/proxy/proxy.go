package proxy

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/patiabhishek123/Custom-Load-Balancer/internal/balancer"
	"github.com/patiabhishek123/Custom-Load-Balancer/internal/circuit"
	"github.com/patiabhishek123/Custom-Load-Balancer/internal/metrics"
)

type LoadBalancer struct {
	strategy balancer.Strategy
	breaker  *circuit.Breaker
}

func NewLoadBalancer(strategy balancer.Strategy, breaker *circuit.Breaker) *LoadBalancer {
	return &LoadBalancer{
		strategy: strategy,
		breaker:  breaker,
	}
}

// pickBackend returns a backend that is healthy and accepted by the breaker, or
// nil if there is none. It retries because another request can claim a
// recovering backend's single probe between selection and AllowRequest.
func (lb *LoadBalancer) pickBackend() *balancer.Backend {
	for {
		backend := lb.strategy.NextBackend(lb.breaker.IsAvailable)
		if backend == nil || lb.breaker.AllowRequest(backend) {
			return backend
		}
	}
}

func (lb *LoadBalancer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	pool := lb.strategy.Pool()
	metrics.IncTotalRequests(pool)

	backend := lb.pickBackend()
	if backend == nil {
		metrics.IncFailedRequests(pool)
		http.Error(w, "No available backends", http.StatusServiceUnavailable)
		return
	}

	fmt.Println("Forwarding to:", backend.URL)

	target, _ := url.Parse(backend.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)

	// succeeded stays false if the backend errors, or if ServeHTTP panics
	// because the response was cut off partway through.
	succeeded := false
	upstreamError := false

	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		upstreamError = true
		http.Error(w, "Upstream error", http.StatusBadGateway)
	}

	backend.IncrementConnections()
	metrics.IncActiveConnections(pool)
	defer func() {
		backend.DecrementConnections()
		metrics.DecActiveConnections(pool)

		switch {
		case succeeded:
			lb.breaker.RecordSuccess(backend)
		case r.Context().Err() != nil:
			// The client went away, which says nothing about the backend.
			lb.breaker.RecordCanceled(backend)
		default:
			lb.breaker.RecordFailures(backend)
			metrics.IncFailedRequests(pool)
		}
	}()

	proxy.ServeHTTP(w, r)
	succeeded = !upstreamError
}
