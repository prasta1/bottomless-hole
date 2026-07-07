// Package config loads and validates the daemon configuration.
package config

import (
	"fmt"
	"net"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level daemon configuration.
type Config struct {
	DNS        DNSConfig        `yaml:"dns"`
	Upstream   UpstreamConfig   `yaml:"upstream"`
	API        APIConfig        `yaml:"api"`
	Blocklists BlocklistsConfig `yaml:"blocklists"`
	Storage    StorageConfig    `yaml:"storage"`
	Geo        GeoConfig        `yaml:"geo"`
}

// GeoConfig configures IP→country geolocation of blocked domains. Optional: if
// the database is absent, geolocation is silently disabled.
type GeoConfig struct {
	DBPath string `yaml:"db_path"`
}

type DNSConfig struct {
	Listen    string `yaml:"listen"`
	BlockMode string `yaml:"block_mode"` // "zeroip" | "nxdomain"
}

type UpstreamConfig struct {
	DoH          []string      `yaml:"doh"`
	CacheSize    int           `yaml:"cache_size"`
	ForwardZones []ForwardZone `yaml:"forward_zones"`
}

// ForwardZone sends queries under Zone to plain-DNS Servers instead of DoH.
// Needed for private zones (Tailscale MagicDNS, corp VPN domains) that
// public resolvers answer NXDOMAIN for.
type ForwardZone struct {
	Zone    string   `yaml:"zone"`    // domain suffix, e.g. "ts.net"
	Servers []string `yaml:"servers"` // "host" or "host:port"; port defaults to 53
}

type APIConfig struct {
	Listen string `yaml:"listen"`
}

type BlocklistsConfig struct {
	UpdateInterval time.Duration     `yaml:"update_interval"`
	CacheDir       string            `yaml:"cache_dir"`
	Sources        []BlocklistSource `yaml:"sources"`
}

// BlocklistSource is a single remote blocklist.
type BlocklistSource struct {
	Name    string `yaml:"name"`
	URL     string `yaml:"url"`
	Format  string `yaml:"format"` // "hosts" | "abp" | "domains"
	Enabled bool   `yaml:"enabled"`
}

type StorageConfig struct {
	DBPath           string        `yaml:"db_path"`
	QueryRetention   time.Duration `yaml:"query_retention"`   // raw query log
	HistoryRetention time.Duration `yaml:"history_retention"` // daily rollups (long-range trends)
}

// Load reads and validates a YAML config file, applying defaults.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.DNS.Listen == "" {
		c.DNS.Listen = "127.0.0.1:53"
	}
	if c.DNS.BlockMode == "" {
		c.DNS.BlockMode = "zeroip"
	}
	if len(c.Upstream.DoH) == 0 {
		c.Upstream.DoH = []string{"https://dns.cloudflare.com/dns-query"}
	}
	if c.Upstream.CacheSize == 0 {
		c.Upstream.CacheSize = 4096
	}
	if c.API.Listen == "" {
		c.API.Listen = "127.0.0.1:8353"
	}
	if c.Blocklists.UpdateInterval == 0 {
		c.Blocklists.UpdateInterval = 24 * time.Hour
	}
	if c.Blocklists.CacheDir == "" {
		c.Blocklists.CacheDir = "./data/blocklists-cache"
	}
	if c.Storage.DBPath == "" {
		c.Storage.DBPath = "./data/bottomlesshole.db"
	}
	if c.Storage.QueryRetention == 0 {
		c.Storage.QueryRetention = 7 * 24 * time.Hour
	}
	if c.Storage.HistoryRetention == 0 {
		c.Storage.HistoryRetention = 90 * 24 * time.Hour
	}
	if c.Geo.DBPath == "" {
		c.Geo.DBPath = "./data/geoip/dbip-country-lite.mmdb"
	}
	for _, z := range c.Upstream.ForwardZones {
		for i, s := range z.Servers {
			// JoinHostPort also brackets bare IPv6 literals correctly.
			if _, _, err := net.SplitHostPort(s); err != nil {
				z.Servers[i] = net.JoinHostPort(s, "53")
			}
		}
	}
}

func (c *Config) validate() error {
	switch c.DNS.BlockMode {
	case "zeroip", "nxdomain":
	default:
		return fmt.Errorf("dns.block_mode must be 'zeroip' or 'nxdomain', got %q", c.DNS.BlockMode)
	}
	for _, s := range c.Blocklists.Sources {
		switch s.Format {
		case "hosts", "abp", "domains":
		default:
			return fmt.Errorf("blocklist %q: unknown format %q", s.Name, s.Format)
		}
	}
	for _, z := range c.Upstream.ForwardZones {
		if z.Zone == "" {
			return fmt.Errorf("upstream.forward_zones: zone must not be empty")
		}
		if len(z.Servers) == 0 {
			return fmt.Errorf("upstream.forward_zones: zone %q has no servers", z.Zone)
		}
	}
	return nil
}
