// Package mockinfisical is a tiny stand-in for the Infisical API endpoints the
// provider uses. It exists for tests and local demos only.
package mockinfisical

import (
	"encoding/json"
	"net/http"
	"strings"
)

type Secret struct {
	Key, Value, Path string
}

type Server struct {
	ClientID, ClientSecret, Token string
	// Secrets by "project|env" key.
	Secrets map[string][]Secret
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/universal-auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ClientID, ClientSecret string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.ClientID != s.ClientID || in.ClientSecret != s.ClientSecret {
			http.Error(w, `{"message":"invalid credentials"}`, http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]any{"accessToken": s.Token, "expiresIn": 3600})
	})
	mux.HandleFunc("GET /api/v3/secrets/raw", s.auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		project := q.Get("workspaceId") + q.Get("workspaceSlug")
		path := q.Get("secretPath")
		recursive := q.Get("recursive") == "true"
		out := []map[string]any{}
		for _, sec := range s.Secrets[project+"|"+q.Get("environment")] {
			if sec.Path == path || (recursive && strings.HasPrefix(sec.Path, strings.TrimSuffix(path, "/")+"/")) {
				out = append(out, apiSecret(project, sec))
			}
		}
		writeJSON(w, map[string]any{"secrets": out, "imports": []any{}})
	}))
	mux.HandleFunc("GET /api/v3/secrets/raw/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		project := q.Get("workspaceId")
		for _, sec := range s.Secrets[project+"|"+q.Get("environment")] {
			if sec.Path == q.Get("secretPath") && sec.Key == r.PathValue("name") {
				writeJSON(w, map[string]any{"secret": apiSecret(project, sec)})
				return
			}
		}
		http.Error(w, `{"message":"Secret not found"}`, http.StatusNotFound)
	}))
	return mux
}

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+s.Token {
			http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

func apiSecret(project string, s Secret) map[string]any {
	return map[string]any{"id": "id-" + s.Key, "workspace": project, "secretKey": s.Key,
		"secretValue": s.Value, "secretPath": s.Path, "type": "shared", "secretComment": ""}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
