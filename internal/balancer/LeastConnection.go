package balancer

// import "time"

type leastConn struct {
	pool *BackendPool
}

func NewLeastCount(pool *BackendPool) *leastConn {
	return &leastConn{
		pool: pool,
	}
}

func (lc *leastConn) NextBackend(available func(*Backend) bool) *Backend {

	candidates := lc.pool.GetAvailableBackends(available)

	if len(candidates) == 0 {
		return nil
	}

	var selected *Backend
	minConn := int64(-1)
	for _, b := range candidates {
		conn := b.ActiveConnections

		if minConn == -1 || conn < minConn {
			minConn = conn
			selected = b
		}
	}
	return selected
}

func (lc *leastConn) Pool() *BackendPool {
	return lc.pool
}
