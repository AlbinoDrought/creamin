package internal

import "sync"

type route struct {
	ContainerID string
	Host        string
	Port        string
	ScaleToZero bool
	IPAddress   string
	Running     bool
}

type routeTable struct {
	mu     sync.RWMutex
	routes map[string]*route
	ready bool
	readyChan chan bool
}

func newRouteTable() *routeTable {
	return &routeTable{routes: make(map[string]*route), readyChan: make(chan bool)}
}

func (rt *routeTable) Lookup(hostname string) (route, bool) {
	<-rt.readyChan // block until first SetAll

	rt.mu.RLock()
	defer rt.mu.RUnlock()
	r, ok := rt.routes[hostname]
	if !ok {
		return route{}, false
	}
	return *r, true
}

func (rt *routeTable) Set(hostname string, r *route) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.routes[hostname] = r
}

func (rt *routeTable) Remove(hostname string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	delete(rt.routes, hostname)
}

func (rt *routeTable) SetAll(routes []*route) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.ready {
		rt.ready = true
		close(rt.readyChan) // free any blocked Lookups
	}
	rt.routes = make(map[string]*route, len(routes))
	for _, r := range routes {
		rt.routes[r.Host] = r
	}
}

func (rt *routeTable) FindByContainerID(id string) (route, bool) {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	for _, r := range rt.routes {
		if r.ContainerID == id {
			return *r, true
		}
	}
	return route{}, false
}

func (rt *routeTable) All() []route {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	result := make([]route, 0, len(rt.routes))
	for _, r := range rt.routes {
		result = append(result, *r)
	}
	return result
}
