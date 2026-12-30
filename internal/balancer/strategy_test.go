package balancer

import (
	"sync"
	"testing"
)

func newTestPool(urls ...string) (*BackendPool, []*Backend) {
	pool := NewBackendPool()
	for _, url := range urls {
		pool.AddBackend(NewBackend(url))
	}
	return pool, pool.GetAllBackends()
}

func allAvailable(*Backend) bool { return true }

func strategies(pool *BackendPool) map[string]Strategy {
	return map[string]Strategy{
		"roundrobin":      NewRoundRobin(pool),
		"leastconnection": NewLeastCount(pool),
	}
}

func TestStrategiesSkipUnusableBackends(t *testing.T) {
	pool, backends := newTestPool("a", "b", "c")
	backends[0].SetHealthy(false)
	notB := func(b *Backend) bool { return b != backends[1] }

	for name, strategy := range strategies(pool) {
		t.Run(name, func(t *testing.T) {
			for i := 0; i < 6; i++ {
				if got := strategy.NextBackend(notB); got != backends[2] {
					t.Fatalf("pick %d: got %v, want backend c", i, got)
				}
			}
		})
	}
}

func TestStrategiesReturnNilWhenNothingIsUsable(t *testing.T) {
	pool, backends := newTestPool("a", "b")
	noneAvailable := func(*Backend) bool { return false }

	for name, strategy := range strategies(pool) {
		if got := strategy.NextBackend(noneAvailable); got != nil {
			t.Errorf("%s, none available: got %s, want nil", name, got.URL)
		}
	}

	for _, b := range backends {
		b.SetHealthy(false)
	}
	for name, strategy := range strategies(pool) {
		if got := strategy.NextBackend(allAvailable); got != nil {
			t.Errorf("%s, none healthy: got %s, want nil", name, got.URL)
		}
	}
}

func TestRoundRobinDistributesEvenly(t *testing.T) {
	pool, backends := newTestPool("a", "b", "c")
	strategy := NewRoundRobin(pool)

	picks := make(map[*Backend]int)
	for i := 0; i < 30; i++ {
		picks[strategy.NextBackend(allAvailable)]++
	}
	for _, b := range backends {
		if picks[b] != 10 {
			t.Errorf("backend %s picked %d times, want 10", b.URL, picks[b])
		}
	}
}

func TestLeastConnectionPicksLeastLoaded(t *testing.T) {
	pool, backends := newTestPool("a", "b", "c")
	backends[0].IncrementConnections()
	backends[0].IncrementConnections()
	backends[2].IncrementConnections()

	if got := NewLeastCount(pool).NextBackend(allAvailable); got != backends[1] {
		t.Errorf("got %s, want b", got.URL)
	}
}

// Run with -race: selection reads connection counts while requests change them.
func TestStrategiesConcurrentUse(t *testing.T) {
	pool, backends := newTestPool("a", "b", "c")

	for name, strategy := range strategies(pool) {
		t.Run(name, func(t *testing.T) {
			var wg sync.WaitGroup
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := 0; j < 100; j++ {
						b := strategy.NextBackend(allAvailable)
						b.IncrementConnections()
						b.DecrementConnections()
					}
				}()
			}
			wg.Wait()

			for _, b := range backends {
				if got := b.Connections(); got != 0 {
					t.Errorf("backend %s has %d connections left, want 0", b.URL, got)
				}
			}
		})
	}
}

func TestGetHealthyBackendsReleasesLock(t *testing.T) {
	pool, _ := newTestPool("a")
	pool.GetHealthyBackends()

	if !pool.mu.TryLock() {
		t.Fatal("pool is still locked, so AddBackend would deadlock")
	}
	pool.mu.Unlock()
}
