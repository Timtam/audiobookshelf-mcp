package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// With MCP_AUTH=oauth every MCP client signs in with the Audiobookshelf API key of its own user, and the
// tools act as that user. Without it the HTTP transport has no authentication and uses ABS_API_KEY.
//
// The server is its own OAuth 2.1 authorization server, as far as MCP clients need one: metadata
// (RFC 8414, RFC 9728), client registration (RFC 7591), the authorization code grant with PKCE and
// refresh tokens. It stores nothing. Client ids, codes and tokens are sealed with a key derived from
// MCP_AUTH_SECRET and carry what they stand for, the API key included.

const (
	// Carries the API key of the signed-in user from the HTTP layer to the tool handlers. The server sets
	// it itself once it has checked the access token, so a value sent by a client never gets through.
	authorizedKeyHeader = "X-Abs-Mcp-Authorized-Key"

	authCodeLifetime     = time.Minute
	accessTokenLifetime  = time.Hour
	refreshTokenLifetime = 90 * 24 * time.Hour
)

// Set in main when MCP_AUTH=oauth
var userAuth *oauthServer

type oauthServer struct {
	aead       cipher.AEAD
	publicURL  string // external URL of this server, without a trailing slash
	absBaseURL string

	mu        sync.Mutex
	usedCodes map[string]int64 // id of a redeemed authorization code and when the code expires
}

// What a client id, an authorization code or a token stands for
type grant struct {
	Type         string   `json:"t"`
	APIKey       string   `json:"k,omitempty"`
	Client       string   `json:"c,omitempty"` // hash of the client id that a code was issued to
	ClientName   string   `json:"n,omitempty"`
	RedirectURI  string   `json:"r,omitempty"`
	RedirectURIs []string `json:"u,omitempty"`
	Challenge    string   `json:"p,omitempty"` // PKCE code challenge
	ID           string   `json:"i,omitempty"`
	Expires      int64    `json:"e,omitempty"`
}

// Reads the sign-in settings from the environment. Leaves userAuth unset unless MCP_AUTH=oauth.
func configureUserAuth() error {
	switch mode := strings.ToLower(os.Getenv("MCP_AUTH")); mode {
	case "", "none":
		return nil
	case "oauth":
	default:
		return fmt.Errorf("unknown MCP_AUTH %q (use none or oauth)", mode)
	}

	if !strings.EqualFold(os.Getenv("MCP_TRANSPORT"), "http") {
		return fmt.Errorf("MCP_AUTH=oauth requires MCP_TRANSPORT=http")
	}
	absBaseURL, err := normalizeABSBaseURL(os.Getenv("ABS_BASE_URL"))
	if err != nil {
		return fmt.Errorf("MCP_AUTH=oauth requires ABS_BASE_URL: %v", err)
	}
	userAuth, err = newOAuthServer(os.Getenv("MCP_PUBLIC_URL"), absBaseURL, os.Getenv("MCP_AUTH_SECRET"))
	return err
}

func newOAuthServer(publicURL, absBaseURL, secret string) (*oauthServer, error) {
	publicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if parsed, err := url.Parse(publicURL); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Path != "" {
		return nil, fmt.Errorf("MCP_AUTH=oauth requires MCP_PUBLIC_URL, the address clients reach this server at, without a path (e.g. https://abs-mcp.example.com)")
	}

	key := sha256.Sum256([]byte(secret))
	if secret == "" {
		rand.Read(key[:])
		fmt.Fprintln(os.Stderr, "MCP_AUTH_SECRET is not set: clients have to sign in again after every restart")
	} else if len(secret) < 32 {
		return nil, fmt.Errorf("MCP_AUTH_SECRET must be at least 32 characters long")
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	return &oauthServer{aead: aead, publicURL: publicURL, absBaseURL: absBaseURL, usedCodes: map[string]int64{}}, nil
}

func (o *oauthServer) seal(g grant) string {
	plain, _ := json.Marshal(g)
	nonce := make([]byte, o.aead.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(o.aead.Seal(nonce, nonce, plain, nil))
}

// Opens what seal produced. False for anything else, for another type and after it has expired.
func (o *oauthServer) open(sealed, grantType string) (grant, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) < o.aead.NonceSize() {
		return grant{}, false
	}
	plain, err := o.aead.Open(nil, raw[:o.aead.NonceSize()], raw[o.aead.NonceSize():], nil)
	if err != nil {
		return grant{}, false
	}
	var g grant
	if json.Unmarshal(plain, &g) != nil || g.Type != grantType || (g.Expires != 0 && time.Now().Unix() > g.Expires) {
		return grant{}, false
	}
	return g, true
}

// Serves the MCP endpoint to signed-in clients only, next to the endpoints they sign in with
func (o *oauthServer) handler(endpoint string, mcpHandler http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", o.resourceMetadata(endpoint))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource"+endpoint, o.resourceMetadata(endpoint))
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", o.handleServerMetadata)
	mux.HandleFunc("POST /register", o.handleRegister)
	mux.HandleFunc("GET /authorize", o.handleAuthorize)
	mux.HandleFunc("POST /authorize", o.handleAuthorize)
	mux.HandleFunc("POST /token", o.handleToken)
	mux.Handle(endpoint, o.requireToken(endpoint, mcpHandler))
	return mux
}

func (o *oauthServer) requireToken(endpoint string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		access, ok := o.open(token, "access")
		if !ok {
			// Tells the client where to learn how to sign in
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource%s"`, o.publicURL, endpoint))
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		r.Header.Set(authorizedKeyHeader, access.APIKey)
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func writeOAuthError(w http.ResponseWriter, code, description string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": description})
}

func (o *oauthServer) resourceMetadata(endpoint string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"resource":                 o.publicURL + endpoint,
			"authorization_servers":    []string{o.publicURL},
			"bearer_methods_supported": []string{"header"},
		})
	}
}

func (o *oauthServer) handleServerMetadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                o.publicURL,
		"authorization_endpoint":                o.publicURL + "/authorize",
		"token_endpoint":                        o.publicURL + "/token",
		"registration_endpoint":                 o.publicURL + "/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

// A client may be sent back to https, to http on this computer or to an app by its own scheme
func validRedirectURI(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Fragment != "" {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return parsed.Host != ""
	case "http":
		host := parsed.Hostname()
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	case "", "javascript", "data", "vbscript", "file", "about", "blob":
		return false
	}
	return true
}

func (o *oauthServer) handleRegister(w http.ResponseWriter, r *http.Request) {
	var registration struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&registration); err != nil || len(registration.RedirectURIs) == 0 {
		writeOAuthError(w, "invalid_client_metadata", "redirect_uris is required")
		return
	}
	if slices.ContainsFunc(registration.RedirectURIs, func(uri string) bool { return !validRedirectURI(uri) }) {
		writeOAuthError(w, "invalid_redirect_uri", "redirect_uris must use https, http on localhost or the scheme of an app")
		return
	}
	// The client id is the registration itself, so nothing has to be kept for it
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  o.seal(grant{Type: "client", RedirectURIs: registration.RedirectURIs, ClientName: registration.ClientName}),
		"client_name":                registration.ClientName,
		"redirect_uris":              registration.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func hashClientID(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return hex.EncodeToString(sum[:16])
}

// Asks Audiobookshelf whether it accepts the API key. The error is set when it could not be asked.
func (o *oauthServer) checkAPIKey(ctx context.Context, apiKey string) (bool, error) {
	if apiKey == "" || strings.ContainsAny(apiKey, " \t\r\n") {
		return false, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, o.absBaseURL+"/api/me", nil)
	if err != nil {
		return false, err
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)
	response, err := httpClient.Do(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	io.Copy(io.Discard, response.Body)

	switch response.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return false, nil
	}
	return false, fmt.Errorf("audiobookshelf answered with status %d", response.StatusCode)
}

type signInPage struct {
	ClientName string
	Server     string
	ReturnTo   string // where the browser goes with the result, so that a forged sign-in link can be noticed
	Error      string
	Invalid    bool // the sign-in cannot go on, there is nowhere to send the client back to
}

var signInTemplate = template.Must(template.New("sign-in").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Connect to Audiobookshelf</title>
<style>
body { font: 1rem/1.5 system-ui, sans-serif; max-width: 32rem; margin: 3rem auto; padding: 0 1rem; }
label { display: block; font-weight: 600; }
input { box-sizing: border-box; width: 100%; margin: 0.25rem 0 1rem; padding: 0.5rem; font: inherit; }
button { padding: 0.5rem 1.25rem; font: inherit; }
[role=alert] { font-weight: 600; }
</style>
</head>
<body>
<main>
<h1>Connect to Audiobookshelf</h1>
{{if .Invalid}}
<p role="alert">This sign-in link is not valid. Start again from your MCP client.</p>
{{else}}
<p>{{if .ClientName}}{{.ClientName}}{{else}}An MCP client{{end}} asks for access to the Audiobookshelf server at {{.Server}}. Afterwards you are sent back to <strong>{{.ReturnTo}}</strong>.</p>
<p>Enter an API key of your Audiobookshelf user. The client can then see and do what this user is allowed to. An administrator creates the key in Audiobookshelf under Settings, API Keys.</p>
{{if .Error}}<p id="error" role="alert">{{.Error}}</p>{{end}}
<form method="post">
<label for="api_key">API key</label>
<input id="api_key" name="api_key" type="password" autocomplete="off" required autofocus{{if .Error}} aria-invalid="true" aria-describedby="error"{{end}}>
<button type="submit">Connect</button>
</form>
{{end}}
</main>
</body>
</html>
`))

func renderSignIn(w http.ResponseWriter, status int, page signInPage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// No form-action here: browsers apply it to the redirect back to the client as well
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	signInTemplate.Execute(w, page)
}

// Shows the page that asks for the API key and, once Audiobookshelf accepts the key, sends the client
// back with an authorization code
func (o *oauthServer) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	clientID, redirectURI := query.Get("client_id"), query.Get("redirect_uri")
	client, ok := o.open(clientID, "client")
	// Without a redirect URI that the client registered, there is no safe place to report an error to
	if !ok || !slices.Contains(client.RedirectURIs, redirectURI) {
		renderSignIn(w, http.StatusBadRequest, signInPage{Invalid: true})
		return
	}

	sendBack := func(params url.Values) {
		target, _ := url.Parse(redirectURI)
		values := target.Query()
		for name, value := range params {
			values[name] = value
		}
		if state := query.Get("state"); state != "" {
			values.Set("state", state)
		}
		target.RawQuery = values.Encode()
		http.Redirect(w, r, target.String(), http.StatusFound)
	}
	if query.Get("response_type") != "code" {
		sendBack(url.Values{"error": {"unsupported_response_type"}})
		return
	}
	challenge := query.Get("code_challenge")
	if challenge == "" || query.Get("code_challenge_method") != "S256" {
		sendBack(url.Values{"error": {"invalid_request"}, "error_description": {"a code_challenge with the method S256 is required"}})
		return
	}

	returnTo, _ := url.Parse(redirectURI)
	page := signInPage{ClientName: client.ClientName, Server: o.absBaseURL, ReturnTo: returnTo.Scheme + "://" + returnTo.Host}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		apiKey := strings.TrimSpace(r.PostFormValue("api_key"))
		switch accepted, err := o.checkAPIKey(r.Context(), apiKey); {
		case err != nil:
			page.Error = "Audiobookshelf could not be reached. Try again later."
		case !accepted:
			page.Error = "Audiobookshelf did not accept this API key."
		default:
			id := make([]byte, 16)
			rand.Read(id)
			sendBack(url.Values{"code": {o.seal(grant{
				Type:        "code",
				APIKey:      apiKey,
				Client:      hashClientID(clientID),
				RedirectURI: redirectURI,
				Challenge:   challenge,
				ID:          hex.EncodeToString(id),
				Expires:     time.Now().Add(authCodeLifetime).Unix(),
			})}})
			return
		}
	}
	renderSignIn(w, http.StatusOK, page)
}

// Marks an authorization code as used. False if it has been used before.
func (o *oauthServer) redeem(code grant) bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	now := time.Now().Unix()
	for id, expires := range o.usedCodes {
		if expires < now {
			delete(o.usedCodes, id)
		}
	}
	if _, used := o.usedCodes[code.ID]; used {
		return false
	}
	o.usedCodes[code.ID] = code.Expires
	return true
}

func (o *oauthServer) handleToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)

	var apiKey string
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		code, ok := o.open(r.PostFormValue("code"), "code")
		verifier := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		challenge := base64.RawURLEncoding.EncodeToString(verifier[:])
		// OAuth 2.1 clients no longer repeat the redirect URI here, PKCE ties the code to the client
		redirectURI := r.PostFormValue("redirect_uri")
		if !ok || code.Client != hashClientID(r.PostFormValue("client_id")) || (redirectURI != "" && redirectURI != code.RedirectURI) ||
			subtle.ConstantTimeCompare([]byte(challenge), []byte(code.Challenge)) != 1 || !o.redeem(code) {
			writeOAuthError(w, "invalid_grant", "the authorization code is not valid")
			return
		}
		apiKey = code.APIKey
	case "refresh_token":
		refresh, ok := o.open(r.PostFormValue("refresh_token"), "refresh")
		// A key that Audiobookshelf has revoked ends the sign-in. While it cannot be asked, the sign-in goes on.
		if accepted, err := o.checkAPIKey(r.Context(), refresh.APIKey); !ok || (err == nil && !accepted) {
			writeOAuthError(w, "invalid_grant", "the refresh token is not valid")
			return
		}
		apiKey = refresh.APIKey
	default:
		writeOAuthError(w, "unsupported_grant_type", "use authorization_code or refresh_token")
		return
	}

	now := time.Now()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  o.seal(grant{Type: "access", APIKey: apiKey, Expires: now.Add(accessTokenLifetime).Unix()}),
		"token_type":    "Bearer",
		"expires_in":    int(accessTokenLifetime.Seconds()),
		"refresh_token": o.seal(grant{Type: "refresh", APIKey: apiKey, Expires: now.Add(refreshTokenLifetime).Unix()}),
	})
}
