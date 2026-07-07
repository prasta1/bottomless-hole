package config

import (
	"os"
	"path/filepath"
	"testing"
)

func load(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return Load(path)
}

func TestForwardZonesParsed(t *testing.T) {
	c, err := load(t, `
upstream:
  forward_zones:
    - zone: "ts.net"
      servers: ["100.100.100.100:53"]
`)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	zones := c.Upstream.ForwardZones
	if len(zones) != 1 {
		t.Fatalf("want 1 forward zone, got %d", len(zones))
	}
	if zones[0].Zone != "ts.net" {
		t.Fatalf("want zone ts.net, got %q", zones[0].Zone)
	}
	if len(zones[0].Servers) != 1 || zones[0].Servers[0] != "100.100.100.100:53" {
		t.Fatalf("unexpected servers: %v", zones[0].Servers)
	}
}

func TestForwardZoneServerDefaultsToPort53(t *testing.T) {
	c, err := load(t, `
upstream:
  forward_zones:
    - zone: "ts.net"
      servers: ["100.100.100.100"]
`)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := c.Upstream.ForwardZones[0].Servers[0]; got != "100.100.100.100:53" {
		t.Fatalf("want port :53 appended, got %q", got)
	}
}

func TestForwardZoneRequiresZoneAndServers(t *testing.T) {
	if _, err := load(t, `
upstream:
  forward_zones:
    - zone: ""
      servers: ["100.100.100.100"]
`); err == nil {
		t.Fatal("empty zone must be rejected")
	}

	if _, err := load(t, `
upstream:
  forward_zones:
    - zone: "ts.net"
      servers: []
`); err == nil {
		t.Fatal("forward zone without servers must be rejected")
	}
}
