package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patiabhishek123/Custom-Load-Balancer/internal/balancer"
	"github.com/patiabhishek123/Custom-Load-Balancer/internal/circuit"
	"github.com/patiabhishek123/Custom-Load-Balancer/internal/metrics"
)

const (
	testThreshold = 3
	testCooldown  = time.Hour
)

var strategies = map[string]func(*balancer.BackendPool) balancer.Strategy{
	"roundrobin":      func(p *balancer.BackendPool) balancer.Strategy { return balancer.NewRoundRobin(p) },
	"leastconnection": func(p *balancer.BackendPool) balancer.Strategy { return balancer.NewLeastCount(p) },
}

// newTestLB returns a load balancer with one backend server per handler.
func newTestLB(t *testing.T, newStrategy func(*balancer.BackendPool) balancer.Strategy, handlers ...http.HandlerFunc) (*LoadBalancer, []*balancer.Backend) {
	t.Helper()
	pool := balancer.NewBackendPool()
	metrics.RegisterPool(pool)
	for _, h := range handlers {
		server := httptest.NewServer(h)
		t.Cleanup(server.Close)
		pool.AddBackend(balancer.NewBackend(server.URL))
	}
	return NewLoadBalancer(newStrategy(pool), circuit.NewBreaker(testThreshold, testCooldown)), pool.GetAllBackends()
}

// send calls the load balancer directly rather than through a server, so that
// the outcome has been recorded by the time it returns.
func send(lb *LoadBalancer) int {
	w := httptest.NewRecorder()
	lb.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w.Code
}

func expectStatus(t *testing.T, lb *LoadBalancer, want int) {
	t.Helper()
	if got := send(lb); got != want {
		t.Fatalf("status = %d, want %d", got, want)
	}
}

func expectState(t *testing.T, b *balancer.Backend, want balancer.CircuitState) {
	t.Helper()
	if b.CircuitState != want {
		t.Fatalf("circuit state = %d, want %d", b.CircuitState, want)
	}
}

func expectMetrics(t *testing.T, lb *LoadBalancer, want metrics.PoolMetrics) {
	t.Helper()
	w := httptest.NewRecorder()
	metrics.Handler(w, nil)
	var all map[string]metrics.PoolMetrics
	if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if got := all[fmt.Sprintf("%p", lb.strategy.Pool())]; got != want {
		t.Errorf("metrics = %+v, want %+v", got, want)
	}
}

func openCircuit(b *balancer.Backend, lastFailure time.Time) {
	b.SetCircuitState(balancer.Open)
	b.SetLastFailureTime(lastFailure)
}

func ok(http.ResponseWriter, *http.Request) {}

// dropConnection closes the connection without sending a response.
func dropConnection(http.ResponseWriter, *http.Request) {
	panic(http.ErrAbortHandler)
}

// truncateBody sends less than it promised, then closes the connection.
func truncateBody(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "100")
	w.Write([]byte("partial"))
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

func TestNoHealthyBackends(t *testing.T) {
	lb, backends := newTestLB(t, strategies["roundrobin"], ok)
	backends[0].SetHealthy(false)

	expectStatus(t, lb, http.StatusServiceUnavailable)
	expectMetrics(t, lb, metrics.PoolMetrics{TotalRequests: 1, FailedRequests: 1})
}

func TestBackendErrorsOpenCircuit(t *testing.T) {
	lb, backends := newTestLB(t, strategies["roundrobin"], dropConnection)

	for i := 0; i < testThreshold; i++ {
		expectStatus(t, lb, http.StatusBadGateway)
	}
	expectState(t, backends[0], balancer.Open)
	expectStatus(t, lb, http.StatusServiceUnavailable)
	expectMetrics(t, lb, metrics.PoolMetrics{TotalRequests: testThreshold + 1, FailedRequests: testThreshold + 1})
}

func TestTruncatedResponsesOpenCircuit(t *testing.T) {
	lb, backends := newTestLB(t, strategies["roundrobin"], truncateBody)

	for i := 0; i < testThreshold; i++ {
		func() {
			// ReverseProxy panics on a truncated body, but only when it is
			// running under an http.Server, which this context value signals.
			defer func() {
				if got := recover(); got != http.ErrAbortHandler {
					t.Errorf("recovered %v, want http.ErrAbortHandler", got)
				}
			}()
			ctx := context.WithValue(context.Background(), http.ServerContextKey, &http.Server{})
			lb.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		}()
	}
	expectState(t, backends[0], balancer.Open)
	expectMetrics(t, lb, metrics.PoolMetrics{TotalRequests: testThreshold, FailedRequests: testThreshold})
}

func TestClientDisconnectsDoNotCountAsFailures(t *testing.T) {
	var cancel context.CancelFunc
	lb, backends := newTestLB(t, strategies["roundrobin"], func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})

	for i := 0; i < testThreshold; i++ {
		ctx, cancelRequest := context.WithCancel(context.Background())
		cancel = cancelRequest
		lb.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		cancelRequest()
	}
	expectState(t, backends[0], balancer.Closed)
	expectMetrics(t, lb, metrics.PoolMetrics{TotalRequests: testThreshold})
}

func TestOpenCircuitIsSkipped(t *testing.T) {
	for name, newStrategy := range strategies {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			lb, backends := newTestLB(t, newStrategy, func(http.ResponseWriter, *http.Request) { hits.Add(1) }, ok)
			openCircuit(backends[0], time.Now())

			for i := 0; i < 10; i++ {
				expectStatus(t, lb, http.StatusOK)
			}
			if got := hits.Load(); got != 0 {
				t.Errorf("backend with an open circuit got %d requests, want 0", got)
			}

			openCircuit(backends[1], time.Now())
			expectStatus(t, lb, http.StatusServiceUnavailable)
		})
	}
}

// While one request probes a recovering backend, all others must be served by
// the healthy one instead of failing or joining the probe.
func TestRecoveringBackendGetsOneProbe(t *testing.T) {
	const requests = 20

	for name, newStrategy := range strategies {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			release := make(chan struct{})
			releaseProbe := sync.OnceFunc(func() { close(release) })

			lb, backends := newTestLB(t, newStrategy, func(http.ResponseWriter, *http.Request) {
				if hits.Add(1) == 1 {
					<-release
				}
			}, ok)
			t.Cleanup(releaseProbe) // runs before the servers close
			openCircuit(backends[0], time.Now().Add(-2*testCooldown))

			codes := make(chan int, requests)
			for i := 0; i < requests; i++ {
				go func() { codes <- send(lb) }()
			}
			expectOK := func() {
				t.Helper()
				select {
				case code := <-codes:
					if code != http.StatusOK {
						t.Errorf("status = %d, want 200", code)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("timed out waiting for a response")
				}
			}

			for i := 0; i < requests-1; i++ {
				expectOK()
			}
			// The probe is the only request still running.
			releaseProbe()
			expectOK()

			if got := hits.Load(); got != 1 {
				t.Errorf("recovering backend got %d requests, want 1", got)
			}
			expectState(t, backends[0], balancer.Closed)
		})
	}
}
