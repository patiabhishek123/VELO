package circuit

import (
	"testing"
	"time"

	"github.com/patiabhishek123/Custom-Load-Balancer/internal/balancer"
)

const (
	testThreshold = 3
	testCooldown  = time.Hour
)

// openCircuit returns a breaker and a backend whose circuit has just opened.
func openCircuit(t *testing.T) (*Breaker, *balancer.Backend) {
	t.Helper()
	br := NewBreaker(testThreshold, testCooldown)
	b := balancer.NewBackend("http://backend")
	for i := 0; i < testThreshold; i++ {
		br.RecordFailures(b)
	}
	expectState(t, b, balancer.Open)
	return br, b
}

// halfOpenCircuit returns a breaker and a backend with a probe in progress.
func halfOpenCircuit(t *testing.T) (*Breaker, *balancer.Backend) {
	t.Helper()
	br, b := openCircuit(t)
	expireCooldown(b)
	if !br.AllowRequest(b) {
		t.Fatal("probe rejected after the cooldown")
	}
	expectState(t, b, balancer.HalfOpen)
	return br, b
}

// expireCooldown backdates the last failure so that tests need not sleep.
func expireCooldown(b *balancer.Backend) {
	b.SetLastFailureTime(time.Now().Add(-2 * testCooldown))
}

func expectState(t *testing.T, b *balancer.Backend, want balancer.CircuitState) {
	t.Helper()
	if b.CircuitState != want {
		t.Fatalf("circuit state = %d, want %d", b.CircuitState, want)
	}
}

func expectRejected(t *testing.T, br *Breaker, b *balancer.Backend) {
	t.Helper()
	if br.IsAvailable(b) {
		t.Error("IsAvailable = true, want false")
	}
	if br.AllowRequest(b) {
		t.Error("AllowRequest = true, want false")
	}
}

func TestOpensAtThreshold(t *testing.T) {
	br := NewBreaker(testThreshold, testCooldown)
	b := balancer.NewBackend("http://backend")

	for i := 0; i < testThreshold-1; i++ {
		br.RecordFailures(b)
	}
	if !br.IsAvailable(b) || !br.AllowRequest(b) {
		t.Fatal("rejected a request below the failure threshold")
	}

	br.RecordFailures(b)
	expectState(t, b, balancer.Open)
	expectRejected(t, br, b)
}

func TestSuccessResetsFailureCount(t *testing.T) {
	br := NewBreaker(testThreshold, testCooldown)
	b := balancer.NewBackend("http://backend")

	for i := 0; i < testThreshold-1; i++ {
		br.RecordFailures(b)
	}
	br.RecordSuccess(b)
	br.RecordFailures(b)
	expectState(t, b, balancer.Closed)
}

func TestIsAvailableDoesNotClaimProbe(t *testing.T) {
	br, b := openCircuit(t)
	expireCooldown(b)

	for i := 0; i < 2; i++ {
		if !br.IsAvailable(b) {
			t.Fatal("not available after the cooldown")
		}
	}
	expectState(t, b, balancer.Open)
}

func TestHalfOpenAllowsOneProbe(t *testing.T) {
	br, b := halfOpenCircuit(t)
	expectRejected(t, br, b)
}

func TestProbeSuccessClosesCircuit(t *testing.T) {
	br, b := halfOpenCircuit(t)
	br.RecordSuccess(b)
	expectState(t, b, balancer.Closed)
}

func TestProbeFailureRestartsCooldown(t *testing.T) {
	br, b := halfOpenCircuit(t)
	br.RecordFailures(b)
	expectState(t, b, balancer.Open)
	expectRejected(t, br, b)
}

func TestCanceledProbeLetsNextRequestProbe(t *testing.T) {
	br, b := halfOpenCircuit(t)
	br.RecordCanceled(b)
	if !br.AllowRequest(b) {
		t.Error("next probe rejected after a canceled one")
	}
}

func TestCanceledRequestLeavesClosedCircuitAlone(t *testing.T) {
	br := NewBreaker(testThreshold, testCooldown)
	b := balancer.NewBackend("http://backend")
	for i := 0; i < testThreshold; i++ {
		br.RecordCanceled(b)
	}
	expectState(t, b, balancer.Closed)
}
