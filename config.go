package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config mirrors the subset of the infisical-agent config file this provider
// understands. Unknown keys (sinks, cache, retry-strategy, ...) are ignored so
// an existing agent config can be reused as-is.
type Config struct {
	Infisical struct {
		Address string `yaml:"address"`
	} `yaml:"infisical"`
	Auth struct {
		Type   string `yaml:"type"`
		Config struct {
			ClientID                 string `yaml:"client-id"`
			ClientSecret             string `yaml:"client-secret"`
			RemoveClientSecretOnRead bool   `yaml:"remove_client_secret_on_read"`
		} `yaml:"config"`
	} `yaml:"auth"`
	Templates []Template `yaml:"templates"`

	dir string // directory of the config file; relative paths resolve here
}

// Template is one agent template plus two provider-specific extensions:
// compose-env and mode.
type Template struct {
	SourcePath      string `yaml:"source-path"`
	TemplateContent string `yaml:"template-content"`
	DestinationPath string `yaml:"destination-path"`

	// ComposeEnv parses the rendered output as KEY=VALUE lines and hands the
	// variables to dependent services: "setenv" (prefixed with the provider
	// service name) or "rawsetenv" (names as-is).
	ComposeEnv string `yaml:"compose-env"`

	// Mode is the octal file mode for destination-path, default "0600".
	Mode string `yaml:"mode"`

	// Config holds agent options (polling-interval, execute). A provider
	// renders once per `up`, so they are accepted and ignored.
	Config map[string]any `yaml:"config"`
}

func loadConfig(path string) (*Config, error) {
	if path == "" {
		return nil, fmt.Errorf("option 'config' is required (provider.options.config)")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	c.dir = filepath.Dir(abs)

	if len(c.Templates) == 0 {
		return nil, fmt.Errorf("%s defines no templates", path)
	}
	for i, t := range c.Templates {
		name := t.label(i)
		if (t.SourcePath == "") == (t.TemplateContent == "") {
			return nil, fmt.Errorf("%s: set exactly one of source-path or template-content", name)
		}
		if t.DestinationPath == "" && t.ComposeEnv == "" {
			return nil, fmt.Errorf("%s: needs destination-path and/or compose-env", name)
		}
		switch t.ComposeEnv {
		case "", "setenv", "rawsetenv":
		default:
			return nil, fmt.Errorf("%s: compose-env must be setenv or rawsetenv, got %q", name, t.ComposeEnv)
		}
		if _, err := t.fileMode(); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return &c, nil
}

func (c *Config) resolve(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return filepath.Join(c.dir, p)
}

func (t Template) label(i int) string {
	switch {
	case t.SourcePath != "":
		return fmt.Sprintf("templates[%d] (%s)", i, t.SourcePath)
	case t.DestinationPath != "":
		return fmt.Sprintf("templates[%d] (-> %s)", i, t.DestinationPath)
	}
	return fmt.Sprintf("templates[%d]", i)
}

func (t Template) fileMode() (os.FileMode, error) {
	if t.Mode == "" {
		return 0o600, nil
	}
	m, err := strconv.ParseUint(t.Mode, 8, 32)
	if err != nil || m > 0o777 {
		return 0, fmt.Errorf("invalid mode %q (use octal like \"0640\")", t.Mode)
	}
	return os.FileMode(m), nil
}
