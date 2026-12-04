// Package config loads and saves the user settings (~/.config/testnet-gateway/config.yaml).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"testnet-gateway/internal/chains"
)

// Listen modes.
const (
	ListenLocal  = "local"  // 127.0.0.1 only
	ListenDocker = "docker" // 127.0.0.1 + docker bridge addresses (reachable from containers, not from the LAN)
	ListenAll    = "all"    // 0.0.0.0
)

// Themes.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

const defaultPollSeconds = 30

// ChainConfig is the user configuration of one chain.
type ChainConfig struct {
	Enabled bool   `yaml:"enabled"`
	Port    int    `yaml:"port"`
	Variant string `yaml:"variant"`
	// APIKey is sent to the upstream in the variant's KeyHeader.
	APIKey string `yaml:"apiKey,omitempty"`
	// Upstreams overrides the variant's default upstream list when not empty.
	Upstreams []string `yaml:"upstreams,omitempty"`
	// RPS overrides the variant's per-upstream request rate when > 0.
	RPS float64 `yaml:"rps,omitempty"`
}

// Config is the whole application configuration.
type Config struct {
	// Listen is a listen mode (local, docker, all) or a comma separated list of addresses.
	Listen string `yaml:"listen"`
	// StartHidden starts the GUI straight into the tray.
	StartHidden bool `yaml:"startHidden"`
	// Theme is system, light or dark.
	Theme string `yaml:"theme"`
	// Language is the interface language code ("en", "ru").
	Language string `yaml:"language"`
	// MuteNotifications disables desktop notifications about chains going down / up.
	MuteNotifications bool `yaml:"muteNotifications"`
	// PollSeconds is how often chain heights are checked.
	PollSeconds int `yaml:"pollSeconds"`
	// UpdateRepo is the GitHub repository ("owner/name") checked for new releases (empty: built-in default).
	UpdateRepo string `yaml:"updateRepo,omitempty"`
	// NoAutoUpdateCheck disables the daily check for new releases.
	NoAutoUpdateCheck bool                    `yaml:"noAutoUpdateCheck,omitempty"`
	Chains      map[string]*ChainConfig `yaml:"chains"`

	path string
	mu   sync.Mutex
}

// DefaultPath returns ~/.config/testnet-gateway/config.yaml (respecting XDG_CONFIG_HOME).
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "testnet-gateway", "config.yaml")
}

// Load reads the config file, creating it with defaults when it does not exist.
func Load(path string) (*Config, error) {
	cfg := &Config{path: path}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		cfg.fillDefaults()
		return cfg, cfg.Save()
	case err != nil:
		return nil, err
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.fillDefaults()
	return cfg, nil
}

// DefaultChain returns the factory settings of a chain.
func DefaultChain(ch chains.Chain) ChainConfig {
	return ChainConfig{Enabled: true, Port: ch.DefaultPort, Variant: ch.DefaultVariant}
}

func (c *Config) fillDefaults() {
	switch c.Listen {
	case "":
		c.Listen = ListenDocker
	case "127.0.0.1", "localhost":
		c.Listen = ListenLocal
	case "0.0.0.0":
		c.Listen = ListenAll
	}
	switch c.Theme {
	case ThemeSystem, ThemeLight, ThemeDark:
	default:
		c.Theme = ThemeSystem
	}
	if c.Language == "" {
		c.Language = "en"
	}
	if c.PollSeconds <= 0 {
		c.PollSeconds = defaultPollSeconds
	}
	if c.Chains == nil {
		c.Chains = map[string]*ChainConfig{}
	}
	for _, ch := range chains.All() {
		cc, ok := c.Chains[ch.ID]
		if !ok || cc == nil {
			def := DefaultChain(ch)
			cc = &def
			c.Chains[ch.ID] = cc
		}
		if cc.Port == 0 {
			cc.Port = ch.DefaultPort
		}
		if cc.Variant == "" || ch.Variant(cc.Variant).ID != cc.Variant {
			cc.Variant = ch.DefaultVariant
		}
	}
}

// Path returns the file the config is stored in.
func (c *Config) Path() string { return c.path }

// Chain returns a copy of the chain configuration.
func (c *Config) Chain(id string) ChainConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cc, ok := c.Chains[id]; ok {
		cp := *cc
		cp.Upstreams = append([]string(nil), cc.Upstreams...)
		return cp
	}
	return ChainConfig{}
}

// SetChain replaces the chain configuration and saves the file.
func (c *Config) SetChain(id string, cc ChainConfig) error {
	c.mu.Lock()
	c.Chains[id] = &cc
	c.mu.Unlock()
	return c.Save()
}

// General is the non-chain part of the configuration.
type General struct {
	Listen            string
	StartHidden       bool
	Theme             string
	MuteNotifications bool
	PollSeconds       int
	Language          string
	UpdateRepo        string
	NoAutoUpdateCheck bool
}

// General returns a copy of the general settings.
func (c *Config) General() General {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.general()
}

func (c *Config) general() General {
	return General{
		Listen:            c.Listen,
		StartHidden:       c.StartHidden,
		Theme:             c.Theme,
		MuteNotifications: c.MuteNotifications,
		PollSeconds:       c.PollSeconds,
		Language:          c.Language,
		UpdateRepo:        c.UpdateRepo,
		NoAutoUpdateCheck: c.NoAutoUpdateCheck,
	}
}

// UpdateGeneral changes the general settings and saves the file.
func (c *Config) UpdateGeneral(fn func(g *General)) error {
	c.mu.Lock()
	g := c.general()
	fn(&g)
	c.Listen, c.StartHidden, c.Theme, c.MuteNotifications, c.PollSeconds = g.Listen, g.StartHidden, g.Theme, g.MuteNotifications, g.PollSeconds
	c.UpdateRepo, c.NoAutoUpdateCheck, c.Language = g.UpdateRepo, g.NoAutoUpdateCheck, g.Language
	c.mu.Unlock()
	c.fillDefaultsLocked()
	return c.Save()
}

func (c *Config) fillDefaultsLocked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fillDefaults()
}

// PollInterval returns the configured status poll interval.
func (c *Config) PollInterval() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Duration(c.PollSeconds) * time.Second
}

// ListenMode returns the listen setting.
func (c *Config) ListenMode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Listen
}

// ResetChains restores factory settings of every chain (API keys are dropped too).
func (c *Config) ResetChains() error {
	c.mu.Lock()
	for _, ch := range chains.All() {
		def := DefaultChain(ch)
		c.Chains[ch.ID] = &def
	}
	c.mu.Unlock()
	return c.Save()
}

// SetAllEnabled switches every chain on or off.
func (c *Config) SetAllEnabled(on bool) error {
	c.mu.Lock()
	for _, cc := range c.Chains {
		cc.Enabled = on
	}
	c.mu.Unlock()
	return c.Save()
}

// Save writes the config to disk atomically. The file may contain API keys, so it is 0600.
func (c *Config) Save() error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	c.mu.Lock()
	err := enc.Encode(c)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	data := buf.Bytes()
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}
