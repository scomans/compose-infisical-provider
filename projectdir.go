package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Compose starts providers in the shell's working directory and passes
// provider.options verbatim, so `config: ./agent.yaml` is not relative to the
// compose file. Neither the environment nor get-service-config carries the
// project directory, so we recover it the way Compose computes it, reading
// the parent Compose process from /proc (Linux):
//
//  1. INFISICAL_COMPOSE_PROJECT_DIR (explicit override)
//  2. --project-directory of the parent
//  3. directory of the first -f/--file of the parent
//  4. directory of the first entry of the parent's COMPOSE_FILE
//  5. nearest directory, from the parent's cwd upwards, holding a compose file
//  6. our own working directory
func projectDir() string {
	if d := os.Getenv("INFISICAL_COMPOSE_PROJECT_DIR"); d != "" {
		return d
	}
	ppid := strconv.Itoa(os.Getppid())
	cwd, err := os.Readlink("/proc/" + ppid + "/cwd")
	if err != nil {
		cwd, _ = os.Getwd()
		return cwd
	}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(cwd, p)
	}

	if raw, err := os.ReadFile("/proc/" + ppid + "/cmdline"); err == nil {
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if d := flagValue(args, "--project-directory"); d != "" {
			return abs(d)
		}
		if f := flagValue(args, "-f", "--file"); f != "" && f != "-" {
			return filepath.Dir(abs(f))
		}
	}
	if raw, err := os.ReadFile("/proc/" + ppid + "/environ"); err == nil {
		env := map[string]string{}
		for _, kv := range strings.Split(string(raw), "\x00") {
			if k, v, ok := strings.Cut(kv, "="); ok {
				env[k] = v
			}
		}
		if d := env["COMPOSE_PROJECT_DIRECTORY"]; d != "" {
			return abs(d)
		}
		if files := env["COMPOSE_FILE"]; files != "" {
			sep := firstNonEmpty(env["COMPOSE_PATH_SEPARATOR"], string(os.PathListSeparator))
			if f := strings.Split(files, sep)[0]; f != "" {
				return filepath.Dir(abs(f))
			}
		}
	}
	for d := cwd; ; d = filepath.Dir(d) {
		for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
			if _, err := os.Stat(filepath.Join(d, name)); err == nil {
				return d
			}
		}
		if parent := filepath.Dir(d); parent == d {
			break
		}
	}
	return cwd
}

// flagValue returns the value of the first occurrence of any of the given
// flags, accepting "--flag value" and "--flag=value".
func flagValue(args []string, names ...string) string {
	for i, a := range args {
		for _, n := range names {
			if a == n && i+1 < len(args) {
				return args[i+1]
			}
			if v, ok := strings.CutPrefix(a, n+"="); ok {
				return v
			}
		}
	}
	return ""
}

// resolveConfigPath makes a relative provider option path relative to the
// Compose project directory.
func resolveConfigPath(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(projectDir(), p)
}
