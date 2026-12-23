package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
	"github.com/farhan-hilmy/Paperplane/internal/tokenstore"
)

// connectableFake is a publisher that needs a token.
type connectableFake struct {
	fakePublisher
	checked []string
}

func (c *connectableFake) CredentialKey() string { return "fake@test" }
func (c *connectableFake) TokenHelp() publish.TokenHelp {
	return publish.TokenHelp{CreateURL: "https://fake.example/tokens/new", Scopes: []string{"write", "publish"}}
}
func (c *connectableFake) CheckToken(_ context.Context, tok secret.String) (publish.Account, error) {
	c.checked = append(c.checked, tok.Reveal())
	if tok.Reveal() != "good-token" {
		return publish.Account{}, publish.ErrUnauthorized
	}
	return publish.Account{ID: "1", Name: "marie@example.org", Unconfirmed: []string{"write", "publish"}}, nil
}

type memConns struct {
	m   map[string]tokenstore.Entry
	env map[string]bool
}

func (c *memConns) Status(k string) tokenstore.Status {
	if c.env[k] {
		return tokenstore.Status{Connected: true, FromEnv: true, EnvVar: "FAKE_TOKEN"}
	}
	e, ok := c.m[k]
	return tokenstore.Status{Connected: ok, Account: e.Account, ConnectedAt: e.ConnectedAt}
}
func (c *memConns) Save(k string, e tokenstore.Entry) error { c.m[k] = e; return nil }
func (c *memConns) Delete(k string) error                   { delete(c.m, k); return nil }

func newConnectServer(t *testing.T) (http.Handler, *connectableFake, *memConns) {
	t.Helper()
	p := &connectableFake{}
	conns := &memConns{m: map[string]tokenstore.Entry{}, env: map[string]bool{}}
	s, err := New(Config{Publishers: []publish.Publisher{p}, Connections: conns, MaxFileBytes: 1024, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler(), p, conns
}

func postForm(h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestConnectFlow(t *testing.T) {
	h, p, conns := newConnectServer(t)

	// Not connected: the form warns and uploads are refused before any draft.
	if body := get(h, "/").Body.String(); !strings.Contains(body, "not connected yet") {
		t.Fatal("index does not warn that the account is not connected")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, validFields(), "a.txt", "x"))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Connect your Fake Repo account") || p.created != 0 {
		t.Fatalf("upload while disconnected: status %d, created %d", rec.Code, p.created)
	}

	// A bad token is rejected and not stored.
	rec = postForm(h, "/connect/fake", url.Values{"token": {"nope"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "did not accept this token") || len(conns.m) != 0 {
		t.Fatalf("bad token: status %d, stored %d", rec.Code, len(conns.m))
	}
	if strings.Contains(rec.Body.String(), "nope") {
		t.Fatal("the rejected token was echoed back into the page")
	}

	// A good token (pasted with a "Bearer " prefix and spaces) is stored.
	rec = postForm(h, "/connect/fake", url.Values{"token": {"  Bearer good-token \n"}})
	if rec.Code != http.StatusSeeOther || conns.m["fake@test"].Token.Reveal() != "good-token" {
		t.Fatalf("good token: status %d, stored %+v", rec.Code, conns.m)
	}
	body := get(h, "/connect").Body.String()
	if !strings.Contains(body, "marie@example.org") || strings.Contains(body, "good-token") {
		t.Fatal("accounts page should show the account and never the token")
	}

	// Now uploads go through.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, validFields(), "a.txt", "x"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload after connecting: status %d", rec.Code)
	}

	// Disconnect removes the token.
	rec = postForm(h, "/connect/fake/disconnect", nil)
	if rec.Code != http.StatusSeeOther || len(conns.m) != 0 {
		t.Fatalf("disconnect: status %d, stored %d", rec.Code, len(conns.m))
	}
}

func TestConnectRejectsJunkWithoutCallingPlatform(t *testing.T) {
	h, p, _ := newConnectServer(t)
	for _, tok := range []string{"", "two words", strings.Repeat("x", maxTokenLen+1)} {
		rec := postForm(h, "/connect/fake", url.Values{"token": {tok}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("token %.20q: status %d", tok, rec.Code)
		}
	}
	if len(p.checked) != 0 {
		t.Fatalf("platform was called for junk input: %d times", len(p.checked))
	}
}

func TestEnvTokenShownAsManagedElsewhere(t *testing.T) {
	h, _, conns := newConnectServer(t)
	conns.env["fake@test"] = true
	body := get(h, "/connect").Body.String()
	if !strings.Contains(body, "FAKE_TOKEN") || strings.Contains(body, `name="token"`) {
		t.Fatal("environment token should be shown as managed outside the app, without a token form")
	}
}

func TestConnectUnknownPlatform(t *testing.T) {
	h, _, _ := newConnectServer(t)
	if rec := postForm(h, "/connect/nope", url.Values{"token": {"good-token"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestCrossSiteConnectIsRejected(t *testing.T) {
	h, _, conns := newConnectServer(t)
	req := httptest.NewRequest("POST", "/connect/fake", strings.NewReader("token=good-token"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || len(conns.m) != 0 {
		t.Fatalf("status %d, stored %d", rec.Code, len(conns.m))
	}
}
