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

func (lb *LoadBalancer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	pool := lb.strategy.Pool()
	metrics.IncTotalRequests(pool)

	backend := lb.strategy.NextBackend()
	if backend == nil {
		metrics.IncFailedRequests(pool)
		http.Error(w, "No healthy backends", http.StatusServiceUnavailable)
		return
	}

	if !lb.breaker.AllowRequest(backend) {
		metrics.IncFailedRequests(pool)
		http.Error(w, "Backend temporarily unavailable", http.StatusServiceUnavailable)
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
