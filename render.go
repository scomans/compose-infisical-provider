package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"
)

// output is the result of rendering one template.
type output struct {
	tmpl Template
	data []byte
	env  []envVar
}

type envVar struct{ Key, Value string }

// renderAll fetches secrets and renders every template in memory. Nothing is
// written until all templates have rendered, so a failing template doesn't
// leave a half-updated set of files behind.
func renderAll(cfg *Config, c *client) ([]output, error) {
	funcs := templateFuncs(c)
	var outs []output
	for i, t := range cfg.Templates {
		name := t.label(i)
		src := t.TemplateContent
		if t.SourcePath != "" {
			b, err := os.ReadFile(cfg.resolve(t.SourcePath))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			src = string(b)
		}
		tp, err := template.New(name).Funcs(funcs).Option("missingkey=error").Parse(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		var buf bytes.Buffer
		if err := tp.Execute(&buf, nil); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		o := output{tmpl: t, data: buf.Bytes()}
		if t.ComposeEnv != "" {
			if o.env, err = parseDotenv(buf.Bytes()); err != nil {
				return nil, fmt.Errorf("%s: compose-env: %w", name, err)
			}
		}
		outs = append(outs, o)
	}
	return outs, nil
}

// templateFuncs provides the infisical-agent template functions. Results are
// cached for the run, so several templates reading the same path cost one
// API call.
func templateFuncs(c *client) template.FuncMap {
	cache := map[string][]Secret{}
	list := func(projectKey, project, env, path string, mods []string) ([]Secret, error) {
		opts := listOptions{ExpandSecretReferences: true}
		if len(mods) > 1 {
			return nil, fmt.Errorf("expected at most one modifier argument, got %d", len(mods))
		}
		if len(mods) == 1 && strings.TrimSpace(mods[0]) != "" {
			if err := json.Unmarshal([]byte(mods[0]), &opts); err != nil {
				return nil, fmt.Errorf("invalid modifier %q: %w", mods[0], err)
			}
		}
		k := fmt.Sprintf("%s|%s|%s|%s|%v|%v", projectKey, project, env, path, opts.Recursive, opts.ExpandSecretReferences)
		if s, ok := cache[k]; ok {
			return s, nil
		}
		s, err := c.listSecrets(projectKey, project, env, path, opts)
		if err != nil {
			return nil, err
		}
		cache[k] = s
		return s, nil
	}
	return template.FuncMap{
		"listSecrets": func(project, env, path string, mods ...string) ([]Secret, error) {
			return list("workspaceId", project, env, path, mods)
		},
		"listSecretsByProjectSlug": func(slug, env, path string, mods ...string) ([]Secret, error) {
			return list("workspaceSlug", slug, env, path, mods)
		},
		"getSecretByName": func(project, env, path, name string) (Secret, error) {
			return c.getSecretByName(project, env, path, name)
		},
		"dynamicSecret": func(args ...string) (map[string]any, error) {
			return nil, fmt.Errorf("dynamicSecret is not supported by this prototype")
		},
	}
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// parseDotenv reads KEY=VALUE lines. Blank lines, # comments and an "export "
// prefix are allowed. Double-quoted values are unquoted with Go escapes (so
// "a\nb" yields a newline); single quotes are stripped verbatim.
func parseDotenv(data []byte) ([]envVar, error) {
	var vars []envVar
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || !envKeyRe.MatchString(k) {
			// Don't echo the line: it may contain a secret.
			return nil, fmt.Errorf("line %d is not KEY=VALUE", n)
		}
		v = strings.TrimSpace(v)
		switch {
		case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
			u, err := strconv.Unquote(v)
			if err != nil {
				return nil, fmt.Errorf("line %d (%s): bad double-quoted value", n, k)
			}
			v = u
		case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
			v = v[1 : len(v)-1]
		}
		vars = append(vars, envVar{k, v})
	}
	return vars, sc.Err()
}

// writeAtomic writes data to path with the given mode via a temp file and
// rename, so containers never see a half-written secret file.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".infisical-compose-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func up(inv invocation) error {
	cfg, err := loadConfig(resolveConfigPath(inv.options["config"]))
	if err != nil {
		return err
	}
	emit("info", "authenticating with Infisical")
	c, err := newClient(cfg, inv.options["address"])
	if err != nil {
		return err
	}
	emit("info", "rendering templates")
	outs, err := renderAll(cfg, c)
	if err != nil {
		return err
	}

	msgs := supportedMessages()
	var files []string
	nvars := 0
	for _, o := range outs {
		if o.tmpl.ComposeEnv != "" && !msgs[o.tmpl.ComposeEnv] {
			return fmt.Errorf("this Compose version does not accept %q messages; upgrade Compose or use compose-env: setenv", o.tmpl.ComposeEnv)
		}
	}
	for _, o := range outs {
		if o.tmpl.DestinationPath != "" {
			mode, _ := o.tmpl.fileMode()
			dst := cfg.resolve(o.tmpl.DestinationPath)
			if err := writeAtomic(dst, o.data, mode); err != nil {
				return fmt.Errorf("write %s: %w", o.tmpl.DestinationPath, err)
			}
			files = append(files, dst)
			emit("debug", "wrote "+dst)
		}
		for _, v := range o.env {
			emit(o.tmpl.ComposeEnv, v.Key+"="+v.Value)
			nvars++
		}
	}

	st := loadState(inv)
	removeStale(st.Files, files)
	if err := saveState(inv, state{Files: files}); err != nil {
		emit("debug", "could not save state: "+err.Error())
	}
	emit("info", fmt.Sprintf("rendered %d file(s), %d variable(s)", len(files), nvars))
	return nil
}

func down(inv invocation) error {
	st := loadState(inv)
	removeStale(st.Files, nil)
	_ = os.Remove(statePath(inv))
	emit("info", fmt.Sprintf("removed %d rendered file(s)", len(st.Files)))
	return nil
}

func removeStale(old, keep []string) {
	k := map[string]bool{}
	for _, f := range keep {
		k[f] = true
	}
	for _, f := range old {
		if !k[f] {
			if err := os.Remove(f); err == nil {
				emit("debug", "removed "+f)
			}
		}
	}
}

// state records which files an `up` rendered, so `down` removes exactly those
// even if the config changed in between.
type state struct {
	Files []string `json:"files"`
}

func statePath(inv invocation) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	project := firstNonEmpty(inv.project, "default")
	service := firstNonEmpty(inv.service, "default")
	return filepath.Join(base, "infisical-compose", safeName(project), safeName(service)+".json")
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, s)
}

func loadState(inv invocation) state {
	var st state
	if b, err := os.ReadFile(statePath(inv)); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func saveState(inv invocation, st state) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	return writeAtomic(statePath(inv), b, 0o600)
}

// renderCmd renders without Compose, for checking templates and auth.
func renderCmd(args []string) int {
	inv, err := parseComposeArgs(append([]string{"render"}, args...))
	if err == nil && inv.service != "" {
		err = fmt.Errorf("unexpected argument %q", inv.service)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	cfg, err := loadConfig(inv.options["config"])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	c, err := newClient(cfg, inv.options["address"])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	outs, err := renderAll(cfg, c)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	show := inv.options["show-values"] == "true"
	for i, o := range outs {
		fmt.Printf("== %s\n", o.tmpl.label(i))
		if o.tmpl.DestinationPath != "" {
			fmt.Printf("   file: %s (%d bytes, not written)\n", cfg.resolve(o.tmpl.DestinationPath), len(o.data))
		}
		keys := make([]string, 0, len(o.env))
		for _, v := range o.env {
			val := "****"
			if show {
				val = v.Value
			}
			keys = append(keys, fmt.Sprintf("   %s: %s=%s", o.tmpl.ComposeEnv, v.Key, val))
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Println(k)
		}
		if show && o.tmpl.DestinationPath != "" {
			fmt.Printf("%s\n", o.data)
		}
	}
	return 0
}
