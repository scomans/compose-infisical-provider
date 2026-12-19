package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultAddress = "https://app.infisical.com"

// Secret has the fields infisical-agent templates expose.
type Secret struct {
	ID          string
	Key         string
	Value       string
	WorkspaceId string
	SecretPath  string
	Type        string
	Comment     string
}

type apiSecret struct {
	ID            string `json:"id"`
	LegacyID      string `json:"_id"`
	Workspace     string `json:"workspace"`
	SecretKey     string `json:"secretKey"`
	SecretValue   string `json:"secretValue"`
	SecretComment string `json:"secretComment"`
	Type          string `json:"type"`
	SecretPath    string `json:"secretPath"`
}

func (s apiSecret) toSecret(fallbackPath string) Secret {
	id := s.ID
	if id == "" {
		id = s.LegacyID
	}
	path := s.SecretPath
	if path == "" {
		path = fallbackPath
	}
	return Secret{ID: id, Key: s.SecretKey, Value: s.SecretValue, WorkspaceId: s.Workspace,
		SecretPath: path, Type: s.Type, Comment: s.SecretComment}
}

type client struct {
	base  string
	token string
	http  *http.Client
}

// newClient authenticates in this order: universal-auth from the agent config
// (paths to files holding id/secret), the INFISICAL_UNIVERSAL_AUTH_CLIENT_ID /
// _SECRET env vars, then a ready-made INFISICAL_TOKEN.
func newClient(cfg *Config, addressOverride string) (*client, error) {
	addr := firstNonEmpty(addressOverride, cfg.Infisical.Address, os.Getenv("INFISICAL_ADDRESS"), defaultAddress)
	addr = strings.TrimSuffix(strings.TrimSuffix(addr, "/"), "/api")
	c := &client{base: addr, http: &http.Client{Timeout: 30 * time.Second}}

	switch cfg.Auth.Type {
	case "universal-auth":
		id, err := readTrimmed(cfg.resolve(cfg.Auth.Config.ClientID))
		if err != nil {
			return nil, fmt.Errorf("auth.config.client-id: %w", err)
		}
		secretPath := cfg.resolve(cfg.Auth.Config.ClientSecret)
		secret, err := readTrimmed(secretPath)
		if err != nil {
			return nil, fmt.Errorf("auth.config.client-secret: %w", err)
		}
		if err := c.universalLogin(id, secret); err != nil {
			return nil, err
		}
		if cfg.Auth.Config.RemoveClientSecretOnRead {
			_ = os.Remove(secretPath)
		}
		return c, nil
	case "":
	default:
		return nil, fmt.Errorf("auth.type %q is not supported by this prototype (only universal-auth)", cfg.Auth.Type)
	}

	if id, sec := os.Getenv("INFISICAL_UNIVERSAL_AUTH_CLIENT_ID"), os.Getenv("INFISICAL_UNIVERSAL_AUTH_CLIENT_SECRET"); id != "" && sec != "" {
		return c, c.universalLogin(id, sec)
	}
	if tok := os.Getenv("INFISICAL_TOKEN"); tok != "" {
		c.token = tok
		return c, nil
	}
	return nil, fmt.Errorf("no credentials: set auth in the config, INFISICAL_UNIVERSAL_AUTH_CLIENT_ID/_SECRET, or INFISICAL_TOKEN")
}

func (c *client) universalLogin(id, secret string) error {
	body, _ := json.Marshal(map[string]string{"clientId": id, "clientSecret": secret})
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := c.do(http.MethodPost, "/api/v1/auth/universal-auth/login", nil, body, &out); err != nil {
		return fmt.Errorf("universal-auth login: %w", err)
	}
	if out.AccessToken == "" {
		return fmt.Errorf("universal-auth login: empty access token")
	}
	c.token = out.AccessToken
	return nil
}

type listOptions struct {
	Recursive              bool `json:"recursive"`
	ExpandSecretReferences bool `json:"expandSecretReferences"`
}

// listSecrets returns the secrets at a path, with imported secrets merged in
// at lower priority, like the agent does. projectKey is "workspaceId" or
// "workspaceSlug".
func (c *client) listSecrets(projectKey, project, env, path string, o listOptions) ([]Secret, error) {
	q := url.Values{
		projectKey:               {project},
		"environment":            {env},
		"secretPath":             {path},
		"recursive":              {strconv.FormatBool(o.Recursive)},
		"expandSecretReferences": {strconv.FormatBool(o.ExpandSecretReferences)},
		"include_imports":        {"true"},
	}
	var out struct {
		Secrets []apiSecret `json:"secrets"`
		Imports []struct {
			SecretPath string      `json:"secretPath"`
			Secrets    []apiSecret `json:"secrets"`
		} `json:"imports"`
	}
	if err := c.do(http.MethodGet, "/api/v3/secrets/raw", q, nil, &out); err != nil {
		return nil, fmt.Errorf("list secrets %s/%s%s: %w", project, env, path, err)
	}

	seen := map[string]bool{}
	var res []Secret
	for _, s := range out.Secrets {
		seen[s.SecretPath+"\x00"+s.SecretKey] = true
		res = append(res, s.toSecret(path))
	}
	for _, imp := range out.Imports {
		for _, s := range imp.Secrets {
			k := path + "\x00" + s.SecretKey
			if seen[k] {
				continue
			}
			seen[k] = true
			sec := s.toSecret(path)
			sec.SecretPath = path // imported secrets appear under the importing path
			res = append(res, sec)
		}
	}
	return res, nil
}

func (c *client) getSecretByName(project, env, path, name string) (Secret, error) {
	q := url.Values{
		"workspaceId":            {project},
		"environment":            {env},
		"secretPath":             {path},
		"type":                   {"shared"},
		"expandSecretReferences": {"true"},
		"include_imports":        {"true"},
	}
	var out struct {
		Secret apiSecret `json:"secret"`
	}
	if err := c.do(http.MethodGet, "/api/v3/secrets/raw/"+url.PathEscape(name), q, nil, &out); err != nil {
		return Secret{}, fmt.Errorf("get secret %s at %s/%s%s: %w", name, project, env, path, err)
	}
	return out.Secret.toSecret(path), nil
}

func (c *client) do(method, path string, q url.Values, body []byte, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("User-Agent", "infisical-compose/"+version)

	var resp *http.Response
	for attempt := 0; ; attempt++ {
		resp, err = c.http.Do(req)
		retry := err != nil || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if !retry || attempt == 2 {
			break
		}
		if resp != nil {
			resp.Body.Close()
		}
		time.Sleep(time.Duration(200<<attempt) * time.Millisecond)
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(data))
		}
		return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, e.Message)
	}
	return json.Unmarshal(data, out)
}

func readTrimmed(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path not set")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
