// srht-userinfo-shim — sr.ht GraphQL → OIDC userinfo bridge for Dex.
//
// Dex's generic `oauth` connector requires a REST userinfo endpoint that
// returns JSON keyed by standard OIDC claim names. meta.sr.ht has no such
// endpoint — user data lives behind a GraphQL POST to /query.
//
// This shim sits between Dex and meta.sr.ht: GET /userinfo with sr.ht's
// access token in `Authorization: Bearer …`, we proxy that token into a
// GraphQL `me` query, translate the response into the JSON Dex expects.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const gqlQuery = `{"query":"{ me { canonicalName username email } }"}`

var (
	metaURL    = getenv("META_URL", "https://meta.farwydi.dev")
	listenAddr = getenv("LISTEN", ":8080")
	httpClient = &http.Client{Timeout: 10 * time.Second}
)

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type gqlResp struct {
	Data struct {
		Me struct {
			CanonicalName string `json:"canonicalName"`
			Username      string `json:"username"`
			Email         string `json:"email"`
		} `json:"me"`
	} `json:"data"`
	Errors json.RawMessage `json:"errors"`
}

func userinfo(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		http.Error(w, "missing bearer token", http.StatusUnauthorized)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		metaURL+"/query", bytes.NewBufferString(gqlQuery))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		http.Error(w, "upstream "+resp.Status+": "+string(body), http.StatusBadGateway)
		return
	}

	var g gqlResp
	if err := json.Unmarshal(body, &g); err != nil {
		http.Error(w, "decode: "+err.Error(), http.StatusBadGateway)
		return
	}
	if len(g.Errors) > 0 {
		http.Error(w, "graphql: "+string(g.Errors), http.StatusBadGateway)
		return
	}

	me := g.Data.Me
	if me.Email == "" {
		// Likely missing meta.sr.ht/PROFILE:RO scope, or unconfirmed account.
		http.Error(w, "no email in profile", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"id":                 me.CanonicalName,
		"username":           me.Username,
		"preferred_username": me.Username,
		"email":              me.Email,
		"email_verified":     true,
	})
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/userinfo", userinfo)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	})

	srv := &http.Server{
		Addr:         listenAddr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	log.Printf("srht-userinfo-shim listen=%s upstream=%s", listenAddr, metaURL)
	log.Fatal(srv.ListenAndServe())
}
