package zenodo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

func TestCheckTokenReturnsAccount(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.String{}), nil)
	acct, err := c.CheckToken(context.Background(), secret.New(testToken))
	if err != nil {
		t.Fatal(err)
	}
	if acct.ID != "65832" || acct.Name != "marie@example.org" || len(acct.Unconfirmed) != 2 {
		t.Fatalf("account = %+v", acct)
	}
}

func TestCheckTokenRejectsBadToken(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.String{}), nil)
	for _, tok := range []string{"", "wrong"} {
		if _, err := c.CheckToken(context.Background(), secret.New(tok)); !errors.Is(err, publish.ErrUnauthorized) {
			t.Errorf("token %q: err = %v, want ErrUnauthorized", tok, err)
		}
	}
}

func TestCheckTokenAcceptsTokenThatCannotReadProfile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"Permission denied.","status":403}`))
	}))
	defer srv.Close()
	c, _ := New(srv.URL, StaticToken(secret.String{}), nil)
	acct, err := c.CheckToken(context.Background(), secret.New("tok"))
	if err != nil || acct.Name != "" {
		t.Fatalf("acct = %+v, err = %v", acct, err)
	}
}

func TestNoTokenMeansNotConnected(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.String{}), nil)
	if _, err := c.CreateDraft(context.Background()); !errors.Is(err, publish.ErrNotConnected) {
		t.Fatalf("err = %v, want ErrNotConnected", err)
	}
	if f.authFails != 0 {
		t.Fatal("a request was sent without a token")
	}
}

func TestTokenIsReadPerRequest(t *testing.T) {
	f := newFake(t)
	tok := secret.String{}
	c, _ := New(f.srv.URL, func() secret.String { return tok }, nil)
	if _, err := c.CreateDraft(context.Background()); !errors.Is(err, publish.ErrNotConnected) {
		t.Fatalf("before connecting: err = %v", err)
	}
	tok = secret.New(testToken) // connected while running
	if _, err := c.CreateDraft(context.Background()); err != nil {
		t.Fatalf("after connecting: err = %v", err)
	}
}

func TestCredentialKeySeparatesSites(t *testing.T) {
	sb, _ := New(SandboxURL, StaticToken(secret.String{}), nil)
	prod, _ := New(ProductionURL, StaticToken(secret.String{}), nil)
	if sb.CredentialKey() == prod.CredentialKey() {
		t.Fatal("sandbox and production share a credential key")
	}
}
