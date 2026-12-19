// Command mock-infisical serves fake secrets on :8099 for trying the provider
// without an Infisical account. Credentials: client id "demo-id", secret
// "demo-secret", project "demo-project", environment "dev".
package main

import (
	"log"
	"net/http"
	"os"

	"github.com/scomans/compose-infisical-provider/internal/mockinfisical"
)

func main() {
	addr := ":8099"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}
	s := &mockinfisical.Server{
		ClientID: "demo-id", ClientSecret: "demo-secret", Token: "demo-token",
		Secrets: map[string][]mockinfisical.Secret{
			"demo-project|dev": {
				{Key: "DB_USER", Value: "app", Path: "/"},
				{Key: "DB_PASSWORD", Value: "s3cr3t with spaces", Path: "/"},
				{Key: "API_KEY", Value: "ak_demo_123", Path: "/"},
				{Key: "TLS_KEY", Value: "-----BEGIN KEY-----\nabc\n-----END KEY-----", Path: "/certs"},
			},
		},
	}
	log.Printf("mock Infisical on %s", addr)
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}
