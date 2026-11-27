package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/server"
)

const (
	testRedirectURI = "https://client.example/callback"
	testVerifier    = "a-code-verifier-that-is-long-enough-for-pkce-0123456789"
)

// An Audiobookshelf stand-in that knows two users by their API keys, and this server in front of it
// with sign-in turned on
type userAuthSetup struct {
	front *httptest.Server
	abs   *recordingServer

	mu      sync.Mutex
	revoked map[string]bool
}

func newUserAuthSetup(t *testing.T) *userAuthSetup {
	t.Helper()
	setup := &userAuthSetup{revoked: map[string]bool{}}

	setup.abs = newRecordingServer(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		setup.mu.Lock()
		revoked := setup.revoked[key]
		setup.mu.Unlock()
		if (key != "alice-key" && key != "bob-key") || revoked {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		// Answers every API call with the key it was called with
		json.NewEncoder(w).Encode(map[string]string{"calledWith": key})
	})
	t.Cleanup(setup.abs.Close)

	var handler http.Handler
	setup.front = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(setup.front.Close)

	var err error
	userAuth, err = newOAuthServer(setup.front.URL, setup.abs.URL, "a-secret-for-tests-0123456789abcdef")
	if err != nil {
		t.Fatalf("newOAuthServer failed: %v", err)
	}
	t.Cleanup(func() { userAuth = nil })
	handler = userAuth.handler("/mcp", server.NewStreamableHTTPServer(newMCPServer(), server.WithEndpointPath("/mcp")))

	return setup
}

func (setup *userAuthSetup) revoke(key string) {
	setup.mu.Lock()
	defer setup.mu.Unlock()
	setup.revoked[key] = true
}

// A client that does not follow redirects, like the browser step of the sign-in is checked here
var noRedirectClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func decodeJSON(t *testing.T, response *http.Response) map[string]any {
	t.Helper()
	defer response.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	return body
}

func (setup *userAuthSetup) register(t *testing.T, redirectURIs ...string) *http.Response {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"client_name": "Test client", "redirect_uris": redirectURIs})
	response, err := http.Post(setup.front.URL+"/register", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}
	return response
}

func (setup *userAuthSetup) clientID(t *testing.T) string {
	t.Helper()
	response := setup.register(t, testRedirectURI)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("register answered %d", response.StatusCode)
	}
	return decodeJSON(t, response)["client_id"].(string)
}

func authorizeURL(setup *userAuthSetup, clientID string, overrides url.Values) string {
	challenge := sha256.Sum256([]byte(testVerifier))
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {testRedirectURI},
		"state":                 {"client-state"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	for name, value := range overrides {
		query[name] = value
	}
	return setup.front.URL + "/authorize?" + query.Encode()
}

// Submits the sign-in page with an API key and returns the response to it
func (setup *userAuthSetup) submitAPIKey(t *testing.T, clientID, apiKey string) *http.Response {
	t.Helper()
	response, err := noRedirectClient.PostForm(authorizeURL(setup, clientID, nil), url.Values{"api_key": {apiKey}})
	if err != nil {
		t.Fatalf("authorize failed: %v", err)
	}
	return response
}

func (setup *userAuthSetup) authorizationCode(t *testing.T, clientID, apiKey string) string {
	t.Helper()
	response := setup.submitAPIKey(t, clientID, apiKey)
	response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize answered %d instead of a redirect", response.StatusCode)
	}
	location, err := url.Parse(response.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(location.String(), testRedirectURI) {
		t.Fatalf("redirected to %q", response.Header.Get("Location"))
	}
	if state := location.Query().Get("state"); state != "client-state" {
		t.Errorf("state = %q, want the one the client sent", state)
	}
	return location.Query().Get("code")
}

func (setup *userAuthSetup) token(t *testing.T, form url.Values) (int, map[string]any) {
	t.Helper()
	response, err := http.PostForm(setup.front.URL+"/token", form)
	if err != nil {
		t.Fatalf("token request failed: %v", err)
	}
	return response.StatusCode, decodeJSON(t, response)
}

func (setup *userAuthSetup) redeem(t *testing.T, clientID, code string) (int, map[string]any) {
	t.Helper()
	return setup.token(t, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {testRedirectURI},
		"code_verifier": {testVerifier},
	})
}

// Goes through the whole sign-in with an API key and returns the tokens
func (setup *userAuthSetup) signIn(t *testing.T, apiKey string) map[string]any {
	t.Helper()
	clientID := setup.clientID(t)
	status, tokens := setup.redeem(t, clientID, setup.authorizationCode(t, clientID, apiKey))
	if status != http.StatusOK {
		t.Fatalf("token answered %d: %v", status, tokens)
	}
	return tokens
}

func (setup *userAuthSetup) mcpRequest(t *testing.T, accessToken, sessionID string, message map[string]any) *http.Response {
	t.Helper()
	body, _ := json.Marshal(message)
	request, _ := http.NewRequest(http.MethodPost, setup.front.URL+"/mcp", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if accessToken != "" {
		request.Header.Set("Authorization", "Bearer "+accessToken)
	}
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("MCP request failed: %v", err)
	}
	return response
}

// Calls a tool over HTTP like an MCP client and returns the text of its result
func (setup *userAuthSetup) callTool(t *testing.T, accessToken, name string, arguments map[string]any) string {
	t.Helper()
	initialize := setup.mcpRequest(t, accessToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}},
	})
	io.Copy(io.Discard, initialize.Body)
	initialize.Body.Close()
	if initialize.StatusCode != http.StatusOK {
		t.Fatalf("initialize answered %d", initialize.StatusCode)
	}

	call := setup.mcpRequest(t, accessToken, initialize.Header.Get("Mcp-Session-Id"), map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": arguments},
	})
	if call.StatusCode != http.StatusOK {
		t.Fatalf("tools/call answered %d", call.StatusCode)
	}
	var reply struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	defer call.Body.Close()
	if err := json.NewDecoder(call.Body).Decode(&reply); err != nil || len(reply.Result.Content) == 0 {
		t.Fatalf("tools/call returned no content (%v)", err)
	}
	return reply.Result.Content[0].Text
}

func TestUserAuthRequiresSignIn(t *testing.T) {
	setup := newUserAuthSetup(t)

	response := setup.mcpRequest(t, "", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("MCP endpoint answered %d without a token, want 401", response.StatusCode)
	}
	wantChallenge := `Bearer resource_metadata="` + setup.front.URL + `/.well-known/oauth-protected-resource/mcp"`
	if challenge := response.Header.Get("WWW-Authenticate"); challenge != wantChallenge {
		t.Errorf("WWW-Authenticate = %q, want %q", challenge, wantChallenge)
	}

	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		metadata, err := http.Get(setup.front.URL + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		resource := decodeJSON(t, metadata)
		if resource["resource"] != setup.front.URL+"/mcp" || resource["authorization_servers"].([]any)[0] != setup.front.URL {
			t.Errorf("%s = %v", path, resource)
		}
	}

	metadata, err := http.Get(setup.front.URL + "/.well-known/oauth-authorization-server")
	if err != nil {
		t.Fatalf("GET server metadata failed: %v", err)
	}
	authorizationServer := decodeJSON(t, metadata)
	for field, want := range map[string]string{
		"issuer":                 setup.front.URL,
		"authorization_endpoint": setup.front.URL + "/authorize",
		"token_endpoint":         setup.front.URL + "/token",
		"registration_endpoint":  setup.front.URL + "/register",
	} {
		if authorizationServer[field] != want {
			t.Errorf("%s = %v, want %s", field, authorizationServer[field], want)
		}
	}
}

func TestUserAuthToolsActAsTheSignedInUser(t *testing.T) {
	setup := newUserAuthSetup(t)
	alice := setup.signIn(t, "alice-key")["access_token"].(string)
	bob := setup.signIn(t, "bob-key")["access_token"].(string)

	if result := setup.callTool(t, alice, "libraries", nil); !strings.Contains(result, "alice-key") {
		t.Errorf("Alice's call reached Audiobookshelf as %s", result)
	}
	if result := setup.callTool(t, bob, "libraries", nil); !strings.Contains(result, "bob-key") {
		t.Errorf("Bob's call reached Audiobookshelf as %s", result)
	}

	// Neither another user's key nor another server can be slipped in through the tool call
	elsewhere := newRecordingServer(func(w http.ResponseWriter, r *http.Request) {})
	defer elsewhere.Close()
	result := setup.callTool(t, alice, "libraries", map[string]any{"token": "bob-key", "base_url": elsewhere.URL})
	if !strings.Contains(result, "alice-key") || len(elsewhere.Requests()) != 0 {
		t.Errorf("a call with token and base_url arguments returned %s and sent %d requests elsewhere", result, len(elsewhere.Requests()))
	}
}

func TestUserAuthToolsOfferNoCredentialParameters(t *testing.T) {
	newUserAuthSetup(t)

	properties := newMCPServer().GetTool("libraries").Tool.InputSchema.Properties
	for _, name := range []string{"base_url", "token"} {
		if _, ok := properties[name]; ok {
			t.Errorf("the libraries tool still takes %s", name)
		}
	}
}

func TestUserAuthSignInPage(t *testing.T) {
	setup := newUserAuthSetup(t)
	clientID := setup.clientID(t)

	page, err := http.Get(authorizeURL(setup, clientID, nil))
	if err != nil {
		t.Fatalf("GET authorize failed: %v", err)
	}
	html, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK || !strings.Contains(string(html), `name="api_key"`) || !strings.Contains(string(html), "Test client") || !strings.Contains(string(html), "https://client.example") {
		t.Errorf("sign-in page answered %d: %s", page.StatusCode, html)
	}

	rejected := setup.submitAPIKey(t, clientID, "not-a-key")
	html, _ = io.ReadAll(rejected.Body)
	rejected.Body.Close()
	if rejected.StatusCode != http.StatusOK || !strings.Contains(string(html), "did not accept this API key") {
		t.Errorf("an unknown API key answered %d: %s", rejected.StatusCode, html)
	}
}

func TestUserAuthAuthorizeRequestChecks(t *testing.T) {
	setup := newUserAuthSetup(t)
	clientID := setup.clientID(t)

	// Nothing is sent to a redirect URI that the client did not register
	for name, overrides := range map[string]url.Values{
		"unknown client":          {"client_id": {"made-up"}},
		"unregistered redirect":   {"redirect_uri": {"https://attacker.example/callback"}},
		"another kind of sealing": {"client_id": {userAuth.seal(grant{Type: "access", APIKey: "alice-key"})}},
	} {
		response, err := noRedirectClient.Get(authorizeURL(setup, clientID, overrides))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s answered %d, want 400", name, response.StatusCode)
		}
	}

	// Other mistakes go back to the client
	for name, overrides := range map[string]url.Values{
		"no PKCE":             {"code_challenge": {""}},
		"plain PKCE":          {"code_challenge_method": {"plain"}},
		"other response type": {"response_type": {"token"}},
	} {
		response, err := noRedirectClient.Get(authorizeURL(setup, clientID, overrides))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		response.Body.Close()
		location, _ := url.Parse(response.Header.Get("Location"))
		if response.StatusCode != http.StatusFound || location.Query().Get("error") == "" || location.Query().Get("state") != "client-state" {
			t.Errorf("%s answered %d with Location %q", name, response.StatusCode, response.Header.Get("Location"))
		}
	}
}

func TestUserAuthRegistrationChecksRedirectURIs(t *testing.T) {
	setup := newUserAuthSetup(t)

	for uri, wantStatus := range map[string]int{
		"https://client.example/callback": http.StatusCreated,
		"http://localhost:6274/callback":  http.StatusCreated,
		"http://127.0.0.1:6274/callback":  http.StatusCreated,
		"cursor://anysphere/callback":     http.StatusCreated,
		"http://client.example/callback":  http.StatusBadRequest,
		"javascript:alert(1)":             http.StatusBadRequest,
		"https://client.example/#part":    http.StatusBadRequest,
		"/callback":                       http.StatusBadRequest,
	} {
		response := setup.register(t, uri)
		response.Body.Close()
		if response.StatusCode != wantStatus {
			t.Errorf("registering %q answered %d, want %d", uri, response.StatusCode, wantStatus)
		}
	}

	response := setup.register(t)
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("registering without a redirect URI answered %d, want 400", response.StatusCode)
	}
}

func TestUserAuthCodeChecks(t *testing.T) {
	setup := newUserAuthSetup(t)
	clientID := setup.clientID(t)

	code := setup.authorizationCode(t, clientID, "alice-key")
	if status, _ := setup.redeem(t, clientID, code); status != http.StatusOK {
		t.Fatalf("redeeming a code answered %d", status)
	}
	if status, body := setup.redeem(t, clientID, code); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("redeeming a code twice answered %d %v", status, body)
	}

	for name, change := range map[string]func(url.Values){
		"wrong verifier":     func(form url.Values) { form.Set("code_verifier", "another-verifier") },
		"another client":     func(form url.Values) { form.Set("client_id", setup.clientID(t)) },
		"another redirect":   func(form url.Values) { form.Set("redirect_uri", "https://attacker.example/callback") },
		"a token as a code":  func(form url.Values) { form.Set("code", userAuth.seal(grant{Type: "access", APIKey: "alice-key"})) },
		"unknown grant type": func(form url.Values) { form.Set("grant_type", "password") },
	} {
		form := url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {setup.authorizationCode(t, clientID, "alice-key")},
			"client_id":     {clientID},
			"redirect_uri":  {testRedirectURI},
			"code_verifier": {testVerifier},
		}
		change(form)
		if status, body := setup.token(t, form); status != http.StatusBadRequest {
			t.Errorf("%s answered %d %v, want 400", name, status, body)
		}
	}
}

func TestUserAuthTokenChecks(t *testing.T) {
	setup := newUserAuthSetup(t)
	tokens := setup.signIn(t, "alice-key")
	refreshToken := tokens["refresh_token"].(string)

	// A refresh token opens nothing, it only gets new tokens
	response := setup.mcpRequest(t, refreshToken, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("a refresh token as access token answered %d, want 401", response.StatusCode)
	}

	status, renewed := setup.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
	if status != http.StatusOK {
		t.Fatalf("refreshing answered %d %v", status, renewed)
	}
	if result := setup.callTool(t, renewed["access_token"].(string), "libraries", nil); !strings.Contains(result, "alice-key") {
		t.Errorf("the renewed token reached Audiobookshelf as %s", result)
	}

	if status, body := setup.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["access_token"].(string)}}); status != http.StatusBadRequest {
		t.Errorf("an access token as refresh token answered %d %v, want 400", status, body)
	}

	// Once Audiobookshelf no longer knows the key, the sign-in ends with the next refresh
	setup.revoke("alice-key")
	if status, body := setup.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}}); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("refreshing with a revoked API key answered %d %v", status, body)
	}
}

func TestUserAuthTokensOfAnotherSecretAreRejected(t *testing.T) {
	setup := newUserAuthSetup(t)
	other, err := newOAuthServer(setup.front.URL, setup.abs.URL, "another-secret-0123456789abcdefgh")
	if err != nil {
		t.Fatalf("newOAuthServer failed: %v", err)
	}

	response := setup.mcpRequest(t, other.seal(grant{Type: "access", APIKey: "alice-key"}), "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("a token sealed with another secret answered %d, want 401", response.StatusCode)
	}
}

func TestConfigureUserAuth(t *testing.T) {
	t.Cleanup(func() { userAuth = nil })

	tests := []struct {
		name    string
		env     map[string]string
		enabled bool
		wantErr bool
	}{
		{name: "off by default", env: map[string]string{"MCP_TRANSPORT": "http"}},
		{name: "off when none", env: map[string]string{"MCP_AUTH": "none"}},
		{name: "unknown mode", env: map[string]string{"MCP_AUTH": "password"}, wantErr: true},
		{name: "needs http", env: map[string]string{"MCP_AUTH": "oauth", "ABS_BASE_URL": "https://abs.example.com", "MCP_PUBLIC_URL": "https://mcp.example.com"}, wantErr: true},
		{name: "needs the Audiobookshelf URL", env: map[string]string{"MCP_AUTH": "oauth", "MCP_TRANSPORT": "http", "MCP_PUBLIC_URL": "https://mcp.example.com"}, wantErr: true},
		{name: "needs the public URL", env: map[string]string{"MCP_AUTH": "oauth", "MCP_TRANSPORT": "http", "ABS_BASE_URL": "https://abs.example.com"}, wantErr: true},
		{name: "public URL without a path", env: map[string]string{"MCP_AUTH": "oauth", "MCP_TRANSPORT": "http", "ABS_BASE_URL": "https://abs.example.com", "MCP_PUBLIC_URL": "https://example.com/mcp"}, wantErr: true},
		{name: "secret too short", env: map[string]string{"MCP_AUTH": "oauth", "MCP_TRANSPORT": "http", "ABS_BASE_URL": "https://abs.example.com", "MCP_PUBLIC_URL": "https://mcp.example.com", "MCP_AUTH_SECRET": "short"}, wantErr: true},
		{name: "on", env: map[string]string{"MCP_AUTH": "oauth", "MCP_TRANSPORT": "http", "ABS_BASE_URL": "https://abs.example.com/", "MCP_PUBLIC_URL": "https://mcp.example.com/", "MCP_AUTH_SECRET": "a-secret-for-tests-0123456789abcdef"}, enabled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			userAuth = nil
			for _, name := range []string{"MCP_AUTH", "MCP_TRANSPORT", "ABS_BASE_URL", "MCP_PUBLIC_URL", "MCP_AUTH_SECRET"} {
				t.Setenv(name, tt.env[name])
			}
			err := configureUserAuth()
			if (err != nil) != tt.wantErr {
				t.Fatalf("configureUserAuth() error = %v, wantErr %v", err, tt.wantErr)
			}
			if (userAuth != nil) != tt.enabled {
				t.Fatalf("sign-in enabled = %v, want %v", userAuth != nil, tt.enabled)
			}
			if tt.enabled && (userAuth.publicURL != "https://mcp.example.com" || userAuth.absBaseURL != "https://abs.example.com") {
				t.Errorf("publicURL = %q, absBaseURL = %q", userAuth.publicURL, userAuth.absBaseURL)
			}
		})
	}
}
