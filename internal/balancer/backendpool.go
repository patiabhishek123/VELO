package balancer

// pool responsible for storing backends ,thread-safe acess ans routing selection
import (
	"log"
	"sync"
	"sync/atomic"
	"time"
)

type BackendPool struct {
	mu       sync.RWMutex // Added a RWMutex as allows Multiple readers and single writer
	backends []*Backend
	counter  uint64
	
}

func NewBackendPool() *BackendPool {
	return &BackendPool{
		backends: make([]*Backend, 0),
	}
}

func (p *BackendPool) AddBackend(b *Backend) {
	p.mu.Lock()
	p.backends = append(p.backends, b)
	p.mu.Unlock()
}




func (p *BackendPool) GetHealthyBackends() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()

	healthy := make([]*Backend, 0)
	for _, b := range p.backends {
		if b.IsHealthy() {
			healthy = append(healthy, b)
		}
	}
	return healthy

}

// GetAvailableBackends returns the healthy backends for which available returns true.
func (p *BackendPool) GetAvailableBackends(available func(*Backend) bool) []*Backend {
	result := make([]*Backend, 0)
	for _, b := range p.GetHealthyBackends() {
		if available(b) {
			result = append(result, b)
		}
	}
	return result
}

// func (p *BackendPool) RemoveBackend(b *Backend)

func (p *BackendPool) GetNextBackendRR() *Backend {
	healthy := p.GetHealthyBackends()
	if len(healthy) == 0 {
		return nil
	}
	index := atomic.AddUint64(&p.counter, 1)
	return healthy[index%uint64(len(healthy))]
}

func (p *BackendPool) GetAllBackends() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()

	result := make([]*Backend, len(p.backends))
	copy(result, p.backends)
	return result
}

// HealthCheck probes every backend, then waits for interval before the next round.
// It never returns, so run it in its own goroutine.
func (p *BackendPool) HealthCheck(interval, timeout time.Duration) {
	for {
		x:=p.GetAllBackends()
		for _,b:=range x{
			alive := b.isBackendAlive(timeout)
			b.SetHealthy(alive)

			log.Printf("Backend %s alive: %v\n", b.URL, alive)
		}

		time.Sleep(interval)
	}
}
