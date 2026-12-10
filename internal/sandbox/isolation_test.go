package sandbox

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDockerIsolation(t *testing.T) {
	if os.Getenv("STATEPROOF_DOCKER_TESTS") != "1" {
		t.Skip("run make isolation to exercise the local Docker daemon")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	first := testDatabase(t, ctx)
	second := testDatabase(t, ctx)
	readNetwork := func(lane *Lane, format string) string {
		output, err := exec.CommandContext(ctx, "docker", "network", "inspect",
			"--format", format, lane.project+"_lane").Output()
		if err != nil {
			t.Fatalf("inspect isolated network: %v", err)
		}
		return strings.TrimSpace(string(output))
	}
	for _, lane := range []*Lane{first, second} {
		got := readNetwork(lane, "{{.Internal}} {{.EnableIPv6}} {{index .Options \"com.docker.network.bridge.gateway_mode_ipv4\"}}")
		if got != "true false isolated" {
			t.Fatalf("incorrect network settings: %s", got)
		}
	}
	getIP := func(lane *Lane) string {
		address := readNetwork(lane, "{{range .Containers}}{{.IPv4Address}}{{end}}")
		ip, _, ok := strings.Cut(address, "/")
		if !ok || ip == "" {
			t.Fatalf("could not find live PostgreSQL network endpoint: %q", address)
		}
		return ip
	}
	same := getIP(first)
	other := getIP(second)
	connect := func(lane *Lane, ip string) error {
		return lane.Postgres(ctx, nil, nil, "probe TCP connection", "timeout", "3",
			"bash", "-c", "echo > /dev/tcp/$1/5432", "probe", ip)
	}
	if err := connect(first, same); err != nil {
		t.Fatalf("local network control failed: %v", err)
	}
	if err := connect(second, other); err != nil {
		t.Fatalf("target network control failed: %v", err)
	}
	if err := connect(first, other); err == nil {
		t.Fatal("PostgreSQL was reachable from an independent lane")
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("cross-lane probe was inconclusive: %v", err)
	}
}

func testDatabase(t *testing.T, ctx context.Context) *Lane {
	t.Helper()
	lane, err := New("", 8080)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lane.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := lane.PrepareDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	return lane
}
