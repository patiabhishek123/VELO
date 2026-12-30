package circuit

import (
	
	"sync"
	"time"

	"github.com/patiabhishek123/Custom-Load-Balancer/internal/balancer"
)

type Breaker struct {
	failureThreashold int 
	cooldown          time.Duration
	mu                sync.Mutex
}
//
func  NewBreaker(failureThreashold int,cooldown time.Duration) *Breaker{
	return &Breaker{
		failureThreashold: failureThreashold,
		cooldown: cooldown,
	}
}

// IsAvailable reports whether AllowRequest would currently accept b, without
// changing its state. Strategies use it to skip backends with an open circuit.
func (br *Breaker) IsAvailable(b *balancer.Backend) bool {
    br.mu.Lock()
    defer br.mu.Unlock()

    switch b.CircuitState {
    case balancer.Open:
        return time.Since(b.LastFailureTime) > br.cooldown
    case balancer.HalfOpen:
        return false
    }
    return true
}

func (br *Breaker) AllowRequest(b *balancer.Backend) bool {
    br.mu.Lock()
    defer br.mu.Unlock()

    switch b.CircuitState {

    case balancer.Open:
        if time.Since(b.LastFailureTime) > br.cooldown {
            b.SetCircuitState(balancer.HalfOpen)
            return true // allow ONE request
        }
        return false

    case balancer.HalfOpen:
        // allow only one probe request
        return false

    case balancer.Closed:
        return true
    }

    return true
}

func (br *Breaker) RecordFailures(b *balancer.Backend) {
    br.mu.Lock()
    defer br.mu.Unlock()

    if b.CircuitState == balancer.HalfOpen {
        b.SetCircuitState(balancer.Open)
        b.SetLastFailureTime(time.Now())
        return
    }

    b.IncrementFailures()

    if b.FailureCount >= br.failureThreashold {
        b.SetCircuitState(balancer.Open)
        b.SetLastFailureTime(time.Now())
    }
}

// RecordCanceled handles a request abandoned by the client. It is neither a
// success nor a failure, but a canceled half-open probe must release its slot
// so that the next request can probe the backend instead.
func (br *Breaker) RecordCanceled(b *balancer.Backend) {
    br.mu.Lock()
    defer br.mu.Unlock()

    if b.CircuitState == balancer.HalfOpen {
        b.SetCircuitState(balancer.Open)
    }
}

func (br *Breaker) RecordSuccess(b *balancer.Backend) {
    br.mu.Lock()
    defer br.mu.Unlock()

    b.ResetFailure()
    b.SetCircuitState(balancer.Closed)
}