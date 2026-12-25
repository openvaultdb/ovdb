package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

const authorizeOwnerToken = "synthetic-owner-token"

// authorizePageOff starts the line that serve prints when it runs without the
// page.
const authorizePageOff = "the /authorize page is off: "

// serveAuthRun runs `ovdb serve --auth <args>` and gives use the base URL of a
// loopback listener over the handler the command assembled.
func serveAuthRun(t *testing.T, args []string, use func(base string)) string {
	t.Helper()
	args = append([]string{"--manifest", writeShop(t), "--auth", "--owner-token", authorizeOwnerToken,
		"--auth-store", filepath.Join(t.TempDir(), "auth.json")}, args...)
	out, err := serveRun(t, defaultServeDeps(), args, func(h http.Handler) {
		listener := httptest.NewServer(h)
		defer listener.Close()
		use(listener.URL)
	})
	if err != nil {
		t.Fatalf("serve %v: %v\n%s", args, err, out)
	}
	return out
}

// authorizeCall sends one request, does not follow a redirect, and returns the
// status, the Location header and the body.
func authorizeCall(t *testing.T, method, target, bearer, contentType, body string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("Location"), string(data)
}

func authorizeRequest() url.Values {
	return url.Values{"client_id": {"app"}, "redirect_uri": {"http://localhost:5173/callback"}, "db": {"shop"},
		"capabilities": {"records:read,collections:read"}, "state": {"xyz"}}
}

const formType = "application/x-www-form-urlencoded"

// On a loopback address the page is served, and its code buys a token. Port 0
// is any free port of the same address.
func TestServeAuthOnLoopbackCompletesTheConnectFlow(t *testing.T) {
	for _, args := range [][]string{
		nil, // the default address
		{"--addr", "127.0.0.1:0"},
		{"--addr", "localhost:0"},
		{"--addr", "[::1]:0"},
		{"--addr", "127.0.0.1:0", "--public-url", "http://localhost:8080"},
		{"--addr", "127.0.0.1:0", "--public-url", "http://ovdb.localhost:8080"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out := serveAuthRun(t, args, func(base string) {
				if _, _, body := authorizeCall(t, "GET", base+"/.well-known/openvaultdb", "", "", ""); !strings.Contains(body, `"authorizeEndpoint":"/authorize"`) {
					t.Errorf("discovery = %s", body)
				}
				form := authorizeRequest()
				if status, _, body := authorizeCall(t, "GET", base+"/authorize?"+form.Encode(), "", "", ""); status != http.StatusOK {
					t.Fatalf("GET /authorize = %d %s", status, body)
				}
				form.Set("decision", "approve")
				status, location, body := authorizeCall(t, "POST", base+"/authorize", "", formType, form.Encode())
				back, err := url.Parse(location)
				if status != http.StatusFound || err != nil || back.Query().Get("code") == "" {
					t.Fatalf("approve = %d %q %s", status, location, body)
				}
				exchange := url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {"app"}}
				status, _, body = authorizeCall(t, "POST", base+"/token", "", formType, exchange.Encode())
				var token struct {
					AccessToken string `json:"access_token"`
				}
				if status != http.StatusOK || json.Unmarshal([]byte(body), &token) != nil || token.AccessToken == "" {
					t.Fatalf("exchange = %d %s", status, body)
				}
				if status, _, body := authorizeCall(t, "GET", base+"/v1/databases/shop", token.AccessToken, "", ""); status != http.StatusOK {
					t.Errorf("app token = %d %s", status, body)
				}
			})
			if strings.Contains(out, authorizePageOff) {
				t.Errorf("page reported off on loopback:\n%s", out)
			}
		})
	}
}

// Anywhere else serve starts without the page, says so in one line, and still
// takes the owner token and the app tokens the owner issues.
func TestServeAuthOffLoopbackHasNoPageAndKeepsTokens(t *testing.T) {
	for _, tc := range []struct {
		args []string
		why  string // what the line names as the cause
	}{
		{[]string{"--addr", "0.0.0.0:0"}, `listen address "0.0.0.0:0"`},
		{[]string{"--addr", "[::]:0"}, `listen address "[::]:0"`},
		{[]string{"--addr", ":6832"}, `listen address ":6832"`},
		{[]string{"--addr", ""}, `listen address ""`},
		{[]string{"--addr", "192.0.2.1:6832"}, `listen address "192.0.2.1:6832"`},
		{[]string{"--addr", "unix:/run/ovdb.sock"}, `listen address "unix:/run/ovdb.sock"`},
		{[]string{"--public-url", "https://db.example"}, `public origin "https://db.example"`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			out := serveAuthRun(t, tc.args, func(base string) {
				if _, _, body := authorizeCall(t, "GET", base+"/.well-known/openvaultdb", "", "", ""); strings.Contains(body, "authorizeEndpoint") {
					t.Errorf("discovery offers the page: %s", body)
				}
				form := authorizeRequest()
				if status, _, body := authorizeCall(t, "GET", base+"/authorize?"+form.Encode(), "", "", ""); status != http.StatusForbidden {
					t.Errorf("GET /authorize = %d %s", status, body)
				}
				form.Set("decision", "approve")
				if status, location, body := authorizeCall(t, "POST", base+"/authorize", "", formType, form.Encode()); status != http.StatusForbidden || location != "" {
					t.Errorf("POST /authorize = %d %q %s", status, location, body)
				}
				status, _, body := authorizeCall(t, "POST", base+"/v1/tokens", authorizeOwnerToken, "application/json",
					`{"label":"app","databaseId":"shop","capabilities":["collections:read"]}`)
				var issued struct {
					Token string `json:"token"`
				}
				if status != http.StatusCreated || json.Unmarshal([]byte(body), &issued) != nil || issued.Token == "" {
					t.Fatalf("POST /v1/tokens = %d %s", status, body)
				}
				for name, bearer := range map[string]string{"owner": authorizeOwnerToken, "app": issued.Token} {
					if status, _, body := authorizeCall(t, "GET", base+"/v1/databases/shop", bearer, "", ""); status != http.StatusOK {
						t.Errorf("%s token = %d %s", name, status, body)
					}
				}
				if status, _, _ := authorizeCall(t, "GET", base+"/v1/databases/shop", "", "", ""); status != http.StatusUnauthorized {
					t.Errorf("no token = %d", status)
				}
			})
			var lines []string
			for line := range strings.Lines(out) {
				if strings.Contains(line, "/authorize") {
					lines = append(lines, line)
				}
			}
			if len(lines) != 1 || !strings.HasPrefix(lines[0], authorizePageOff+tc.why+": ") {
				t.Errorf("lines about the page = %q", lines)
			}
		})
	}
}

// Without --auth there is no page to report.
func TestServeWithoutAuthSaysNothingAboutThePage(t *testing.T) {
	out, err := serveRun(t, defaultServeDeps(), []string{"--manifest", writeShop(t), "--addr", "0.0.0.0:0"}, func(http.Handler) {})
	if err != nil || strings.Contains(out, "/authorize") {
		t.Errorf("serve = %v\n%s", err, out)
	}
}
