package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/scomans/compose-infisical-provider/internal/mockinfisical"
)

func mockServer(t *testing.T) *httptest.Server {
	s := &mockinfisical.Server{
		ClientID: "id", ClientSecret: "sec", Token: "tok",
		Secrets: map[string][]mockinfisical.Secret{
			"p1|dev": {
				{Key: "A", Value: "1", Path: "/"},
				{Key: "B", Value: "two words", Path: "/"},
				{Key: "C", Value: "nested", Path: "/sub"},
			},
		},
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRenderAgentTemplates(t *testing.T) {
	srv := mockServer(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "id"), "id\n")
	writeFile(t, filepath.Join(dir, "secret"), "sec\n")
	writeFile(t, filepath.Join(dir, "app.tmpl"),
		`{{- with listSecrets "p1" "dev" "/" }}{{ range . }}{{ .Key }}={{ .Value }}
{{ end }}{{ end }}`)
	writeFile(t, filepath.Join(dir, "agent.yaml"), `
infisical:
  address: `+srv.URL+`
auth:
  type: universal-auth
  config:
    client-id: ./id
    client-secret: ./secret
templates:
  - source-path: app.tmpl
    destination-path: out/app.env
    config:
      polling-interval: 60s
  - template-content: |
      {{ with getSecretByName "p1" "dev" "/" "B" }}B_QUOTED={{ printf "%q" .Value }}{{ end }}
      {{- with listSecrets "p1" "dev" "/" `+"`"+`{"recursive": true}`+"`"+` }}{{ range . }}{{ if eq .SecretPath "/sub" }}
      SUB_{{ .Key }}={{ .Value }}{{ end }}{{ end }}{{ end }}
    compose-env: rawsetenv
`)

	cfg, err := loadConfig(filepath.Join(dir, "agent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newClient(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	outs, err := renderAll(cfg, c)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(outs[0].data), "A=1\nB=two words\n"; got != want {
		t.Errorf("file template = %q, want %q", got, want)
	}
	wantEnv := []envVar{{"B_QUOTED", "two words"}, {"SUB_C", "nested"}}
	if !reflect.DeepEqual(outs[1].env, wantEnv) {
		t.Errorf("env = %+v, want %+v", outs[1].env, wantEnv)
	}
}

func TestUpDownWritesAndRemovesFiles(t *testing.T) {
	srv := mockServer(t)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("INFISICAL_TOKEN", "tok")
	writeFile(t, filepath.Join(dir, "agent.yaml"), `
templates:
  - template-content: '{{ with getSecretByName "p1" "dev" "/" "A" }}{{ .Value }}{{ end }}'
    destination-path: secrets/a
    mode: "0640"
`)
	inv := invocation{project: "proj", service: "secrets", command: "up",
		options: map[string]string{"config": filepath.Join(dir, "agent.yaml"), "address": srv.URL}}

	// Silence emitted JSON lines during the test.
	stdout := os.Stdout
	os.Stdout, _ = os.Open(os.DevNull)
	defer func() { os.Stdout = stdout }()

	if err := up(inv); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "secrets", "a")
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", fi.Mode().Perm())
	}
	if b, _ := os.ReadFile(dst); string(b) != "1" {
		t.Errorf("content = %q", b)
	}
	if err := down(inv); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("file still exists after down: %v", err)
	}
}

func TestParseComposeArgs(t *testing.T) {
	inv, err := parseComposeArgs([]string{"--project-name", "demo", "up", "--config=./a.yaml", "--address=http://x", "secrets"})
	if err != nil {
		t.Fatal(err)
	}
	if inv.project != "demo" || inv.command != "up" || inv.service != "secrets" ||
		inv.options["config"] != "./a.yaml" || inv.options["address"] != "http://x" {
		t.Errorf("unexpected parse: %+v", inv)
	}
}

func TestParseDotenv(t *testing.T) {
	got, err := parseDotenv([]byte("# c\nexport A=1\nB=\"x\\ny\"\nC='z z'\n\nD=\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []envVar{{"A", "1"}, {"B", "x\ny"}, {"C", "z z"}, {"D", ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v want %+v", got, want)
	}
	if _, err := parseDotenv([]byte("not a pair")); err == nil {
		t.Error("expected error")
	}
}
