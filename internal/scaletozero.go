package internal

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type genSyncMap[T any] struct {
	backing sync.Map
}

func (g *genSyncMap[T]) Load(key string) (T, bool) {
	v, ok := g.backing.Load(key)
	if ok {
		return v.(T), true
	}

	return *new(T), false
}

func (g *genSyncMap[T]) Store(key string, val T) {
	g.backing.Store(key, val)
}

type wakeOp struct {
	done chan struct{}
	err  error
}

type scaleTracker struct {
	lastSeen genSyncMap[*atomic.Int64]

	wakeMu sync.Mutex
	waking map[string]*wakeOp

	docker *dockerWatcher
	routes *routeTable
}

func newScaleTracker(docker *dockerWatcher, routes *routeTable) *scaleTracker {
	return &scaleTracker{
		waking: make(map[string]*wakeOp),
		docker: docker,
		routes: routes,
	}
}

func (st *scaleTracker) Touch(hostname string) {
	now := time.Now().Unix()

	ts, ok := st.lastSeen.Load(hostname)
	if ok {
		if now-ts.Load() < 60 {
			return
		}
		ts.Store(now)
		return
	}

	ts = &atomic.Int64{}
	ts.Store(now)
	st.lastSeen.Store(hostname, ts)
}

func (st *scaleTracker) WakeAndWait(ctx context.Context, r *route) error {
	st.wakeMu.Lock()
	if op, ok := st.waking[r.Host]; ok {
		st.wakeMu.Unlock()
		select {
		case <-op.done:
			return op.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	op := &wakeOp{done: make(chan struct{})}
	st.waking[r.Host] = op
	st.wakeMu.Unlock()

	op.err = st.doWake(ctx, r)

	st.wakeMu.Lock()
	delete(st.waking, r.Host)
	st.wakeMu.Unlock()
	close(op.done)

	return op.err
}

func (st *scaleTracker) doWake(ctx context.Context, r *route) error {
	short := r.ContainerID
	if len(short) > 12 {
		short = short[:12]
	}

	slog.Info("waking container", "host", r.Host, "id", short)

	if err := st.docker.startContainer(ctx, r.ContainerID); err != nil {
		return fmt.Errorf("failed to start container: %w", err)
	}

	deadline := time.After(5 * time.Minute)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return fmt.Errorf("container did not become ready within 5 minutes")
		case <-ticker.C:
			updated, err := st.docker.inspectRoute(ctx, r.ContainerID)
			if err != nil {
				continue
			}
			if updated == nil || !updated.Running || updated.IPAddress == "" {
				continue
			}

			conn, err := net.DialTimeout("tcp", net.JoinHostPort(updated.IPAddress, updated.Port), 2*time.Second)
			if err != nil {
				continue
			}
			conn.Close()

			st.routes.Set(updated.Host, updated)
			slog.Info("container ready", "host", r.Host, "id", short)
			return nil
		}
	}
}

const scaleToZeroTimeout = 30 * time.Minute

func (st *scaleTracker) runStopLoop(ctx context.Context) {
	ticker := time.NewTicker(scaleToZeroTimeout)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			st.checkIdleContainers(ctx)
		}
	}
}

func (st *scaleTracker) checkIdleContainers(ctx context.Context) {
	now := time.Now().Unix()
	threshold := int64(scaleToZeroTimeout.Seconds())

	for _, r := range st.routes.All() {
		if !r.ScaleToZero || !r.Running {
			continue
		}

		ts, ok := st.lastSeen.Load(r.Host)
		if ok && now-ts.Load() < threshold {
			continue
		}

		short := r.ContainerID
		if len(short) > 12 {
			short = short[:12]
		}

		slog.Info("stopping idle container", "host", r.Host, "id", short)
		if err := st.docker.stopContainer(ctx, r.ContainerID); err != nil {
			slog.Error("failed to stop container", "host", r.Host, "error", err)
			continue
		}

		stopped := &route{
			ContainerID: r.ContainerID,
			Host:        r.Host,
			Port:        r.Port,
			ScaleToZero: r.ScaleToZero,
		}
		st.routes.Set(r.Host, stopped)
	}
}
