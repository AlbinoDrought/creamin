package internal

import (
	"context"
	"log/slog"
	"strings"
	"time"

	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/events"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
)

type dockerWatcher struct {
	cli    *client.Client
	routes *routeTable
}

func newDockerWatcher(cli *client.Client, routes *routeTable) *dockerWatcher {
	return &dockerWatcher{cli: cli, routes: routes}
}

func (dw *dockerWatcher) watch(ctx context.Context) {
	dw.fullRefresh(ctx)

	refreshTicker := time.NewTicker(5 * time.Hour)
	defer refreshTicker.Stop()

	go dw.watchEvents(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-refreshTicker.C:
			dw.fullRefresh(ctx)
		}
	}
}

func (dw *dockerWatcher) fullRefresh(ctx context.Context) {
	containers, err := dw.cli.ContainerList(ctx, containertypes.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", "creamin.enable=true")),
	})
	if err != nil {
		slog.Error("failed to list containers", "error", err)
		return
	}

	routes := make([]*route, 0, len(containers))
	for _, c := range containers {
		r, err := dw.inspectRoute(ctx, c.ID)
		if err != nil {
			slog.Error("failed to inspect container", "id", c.ID[:12], "error", err)
			continue
		}
		if r != nil {
			routes = append(routes, r)
		}
	}

	dw.routes.SetAll(routes)
	slog.Info("refreshed container routes", "count", len(routes))
}

func (dw *dockerWatcher) inspectRoute(ctx context.Context, id string) (*route, error) {
	info, err := dw.cli.ContainerInspect(ctx, id)
	if err != nil {
		return nil, err
	}

	if info.Config == nil {
		return nil, nil
	}

	host := info.Config.Labels["creamin.host"]
	if host == "" {
		return nil, nil
	}

	port := info.Config.Labels["creamin.port"]
	if port == "" {
		port = "80"
	}

	scaleToZero := info.Config.Labels["creamin.scale-to-zero"] == "true"
	ip := containerIP(info)

	if ip == "127.0.0.1" && (port == "80" || port == "443") {
		slog.Warn("skipping host-mode container: port conflicts with creamin", "host", host, "port", port, "id", id[:12])
		return nil, nil
	}

	running := info.State != nil && info.State.Running
	if running && info.State.Health != nil {
		running = info.State.Health.Status == "healthy"
	}

	return &route{
		ContainerID: id,
		Host:        host,
		Port:        port,
		ScaleToZero: scaleToZero,
		IPAddress:   ip,
		Running:     running,
	}, nil
}

func containerIP(info containertypes.InspectResponse) string {
	if info.HostConfig != nil && info.HostConfig.NetworkMode == "host" {
		return "127.0.0.1"
	}
	if info.NetworkSettings == nil {
		return ""
	}
	for _, network := range info.NetworkSettings.Networks {
		if network.IPAddress != "" {
			return network.IPAddress
		}
	}
	return ""
}

func (dw *dockerWatcher) watchEvents(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		dw.listenEvents(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
			slog.Info("reconnecting to Docker events")
		}
	}
}

func (dw *dockerWatcher) listenEvents(ctx context.Context) {
	f := filters.NewArgs(
		filters.Arg("type", "container"),
		filters.Arg("label", "creamin.enable=true"),
	)

	msgs, errs := dw.cli.Events(ctx, events.ListOptions{Filters: f})

	for {
		select {
		case <-ctx.Done():
			return
		case err := <-errs:
			if err != nil {
				slog.Error("docker events error", "error", err)
			}
			return
		case msg := <-msgs:
			dw.handleEvent(ctx, msg)
		}
	}
}

func (dw *dockerWatcher) handleEvent(ctx context.Context, msg events.Message) {
	action := string(msg.Action)
	if i := strings.IndexByte(action, ':'); i >= 0 {
		action = action[:i]
	}

	id := msg.Actor.ID
	short := id
	if len(short) > 12 {
		short = short[:12]
	}

	switch action {
	case "start":
		r, err := dw.inspectRoute(ctx, id)
		if err != nil {
			slog.Error("failed to inspect started container", "id", short, "error", err)
			return
		}
		if r != nil {
			dw.routes.Set(r.Host, r)
			slog.Info("container started", "host", r.Host, "id", short)
		}
	case "health_status":
		r, err := dw.inspectRoute(ctx, id)
		if err != nil {
			slog.Error("failed to inspect container after health check", "id", short, "error", err)
			return
		}
		if r != nil {
			dw.routes.Set(r.Host, r)
			slog.Info("container health changed", "host", r.Host, "id", short, "running", r.Running)
		}
	case "stop", "die", "kill":
		r, ok := dw.routes.FindByContainerID(id)
		if ok && (r.Running || r.IPAddress != "") {
			stopped := &route{
				ContainerID: r.ContainerID,
				Host:        r.Host,
				Port:        r.Port,
				ScaleToZero: r.ScaleToZero,
			}
			dw.routes.Set(r.Host, stopped)
			slog.Info("container stopped", "host", r.Host, "id", short)
		}
	case "destroy":
		r, ok := dw.routes.FindByContainerID(id)
		if ok {
			dw.routes.Remove(r.Host)
			slog.Info("container removed", "host", r.Host, "id", short)
		}
	}
}

func (dw *dockerWatcher) startContainer(ctx context.Context, id string) error {
	return dw.cli.ContainerStart(ctx, id, containertypes.StartOptions{})
}

func (dw *dockerWatcher) stopContainer(ctx context.Context, id string) error {
	return dw.cli.ContainerStop(ctx, id, containertypes.StopOptions{})
}
