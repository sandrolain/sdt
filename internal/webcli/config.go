package webcli

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/websearch"
)

type config struct {
	Providers      []providerConfig `yaml:"providers"`
	TimeoutSeconds int              `yaml:"timeout_seconds"`
	ResultLimit    int              `yaml:"result_limit"`
	Language       string           `yaml:"language,omitempty"`
	Categories     []string         `yaml:"categories,omitempty"`
	Engines        []string         `yaml:"engines,omitempty"`
	TimeRange      string           `yaml:"time_range,omitempty"`
}

type providerConfig struct {
	Name      string `yaml:"name"`
	Endpoint  string `yaml:"endpoint,omitempty"`
	APIKeyEnv string `yaml:"api_key_env,omitempty"`
}

func loadConfig(path string) (config, error) {
	var cfg config
	if path == "" {
		return cfg, nil
	}
	// #nosec G304 -- path comes from an explicit local CLI flag or environment variable.
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.UnmarshalWithOptions(data, &cfg, yaml.Strict()); err != nil {
		return cfg, fmt.Errorf("parse config: %w", err)
	}
	for i, p := range cfg.Providers {
		if strings.TrimSpace(p.Name) == "" {
			return cfg, fmt.Errorf("providers[%d].name is required", i)
		}
		if strings.ContainsAny(p.APIKeyEnv, "=\x00\n\r") {
			return cfg, errors.New("api_key_env must name an environment variable")
		}
		if err := validateEndpoint(p.Endpoint); err != nil {
			return cfg, fmt.Errorf("providers[%d].endpoint: %w", i, err)
		}
	}
	return cfg, nil
}

func validateEndpoint(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must be an HTTP(S) base URL without userinfo, query, or fragment")
	}
	return nil
}

func (c config) providerConfigs(names []string, endpoint string) ([]websearch.ProviderConfig, error) {
	if len(names) == 0 {
		for _, p := range c.Providers {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("no providers configured: use --provider or configure providers in the explicit config file")
	}
	byName := make(map[string]providerConfig, len(c.Providers))
	for _, p := range c.Providers {
		byName[strings.ToLower(strings.TrimSpace(p.Name))] = p
	}
	providers := make([]websearch.ProviderConfig, 0, len(names))
	for i, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		p := byName[name]
		if i == 0 && endpoint != "" {
			p.Endpoint = endpoint
		}
		providers = append(providers, websearch.ProviderConfig{Provider: name, Endpoint: p.Endpoint, KeyEnv: p.APIKeyEnv})
	}
	return providers, nil
}
