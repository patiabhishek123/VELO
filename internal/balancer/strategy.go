package balancer

type Strategy interface {
	// NextBackend picks a healthy backend for which available returns true,
	// or returns nil if there is none.
	NextBackend(available func(*Backend) bool) *Backend
	Pool() *BackendPool
}
