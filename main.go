// infisical-compose is a Docker Compose provider (see "provider services" in the
// Compose docs) that renders Infisical secrets through infisical-agent style
// Go templates.
//
// Compose calls it as:
//
//	infisical-compose compose --project-name <name> up   --config=<file> [--address=<url>] <service>
//	infisical-compose compose --project-name <name> down --config=<file> <service>
//	infisical-compose compose metadata
//
// Everything written to stdout is a JSON line for Compose; humans read stderr.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

var version = "0.1.0-dev"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	switch args[0] {
	case "version", "--version":
		fmt.Println(version)
		return
	case "render":
		// Debug helper: render a config without Compose and print the env
		// that would be injected (values masked unless --show-values).
		os.Exit(renderCmd(args[1:]))
	case "compose":
	default:
		usage()
		os.Exit(2)
	}

	inv, err := parseComposeArgs(args[1:])
	if err != nil {
		emit("error", err.Error())
		os.Exit(1)
	}

	switch inv.command {
	case "metadata":
		printMetadata()
	case "up":
		err = up(inv)
	case "down":
		err = down(inv)
	case "stop":
		// Rendered files stay in place on stop so `up` can reuse them.
	default:
		err = fmt.Errorf("unsupported compose command %q", inv.command)
	}
	if err != nil {
		emit("error", err.Error())
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `infisical-compose: Docker Compose provider for Infisical secrets

Usage in compose.yaml:
  services:
    secrets:
      provider:
        type: infisical-compose
        options:
          config: ./infisical-agent.yaml

Commands:
  compose ...                     called by Docker Compose
  render --config=FILE [--show-values]
                                  render templates locally (debugging)
  version`)
}

// invocation is what Compose passed us.
type invocation struct {
	project string
	command string
	service string
	options map[string]string
}

// parseComposeArgs parses `--project-name X <cmd> --opt=value ... <service>`.
// Compose renders provider.options as --key=value flags; unknown options are
// kept so `down` tolerates everything `up` accepts.
func parseComposeArgs(args []string) (invocation, error) {
	inv := invocation{options: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") {
			key, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if key == "project-name" {
				if !hasVal {
					if i+1 >= len(args) {
						return inv, fmt.Errorf("--project-name needs a value")
					}
					i++
					val = args[i]
				}
				inv.project = val
				continue
			}
			if !hasVal {
				val = "true"
			}
			inv.options[key] = val
			continue
		}
		switch {
		case inv.command == "":
			inv.command = a
		case inv.service == "":
			inv.service = a
		default:
			return inv, fmt.Errorf("unexpected argument %q", a)
		}
	}
	if inv.command == "" {
		return inv, fmt.Errorf("missing compose command (up, down, metadata)")
	}
	return inv, nil
}

// supportedMessages reports which message types the running Compose accepts.
// Older Compose versions don't set COMPOSE_PROVIDER_MESSAGES; they know the
// basic set only.
func supportedMessages() map[string]bool {
	m := map[string]bool{"info": true, "error": true, "setenv": true, "debug": true}
	if v := os.Getenv("COMPOSE_PROVIDER_MESSAGES"); v != "" {
		m = map[string]bool{}
		for _, t := range strings.Split(v, ",") {
			m[strings.TrimSpace(t)] = true
		}
	}
	return m
}

func emit(typ, msg string) {
	b, _ := json.Marshal(map[string]string{"type": typ, "message": msg})
	fmt.Println(string(b))
}

type param struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
	Type        string `json:"type"`
	Default     string `json:"default,omitempty"`
}

func printMetadata() {
	common := []param{
		{Name: "config", Description: "Path to an infisical-agent style config file (templates, auth, address)", Required: true, Type: "string"},
		{Name: "address", Description: "Infisical URL; overrides infisical.address from the config", Type: "string"},
	}
	meta := map[string]any{
		"description": "Render Infisical secrets with infisical-agent templates into files and service environments",
		"up":          map[string]any{"parameters": common},
		"down":        map[string]any{"parameters": common},
	}
	b, _ := json.Marshal(meta)
	fmt.Println(string(b))
}
