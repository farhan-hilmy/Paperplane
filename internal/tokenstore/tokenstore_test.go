package tokenstore

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

const tok = "zenodo-token-abc123-very-secret"

func newKey() []byte {
	k := make([]byte, keyLen)
	rand.Read(k)
	return k
}

func TestRoundTripAndEncryptedOnDisk(t *testing.T) {
	dir := t.TempDir()
	key := newKey()
	s, err := Open(dir, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	if err := s.Save("zenodo@sandbox.zenodo.org", Entry{Token: secret.New(tok), Account: "marie@example.org", ConnectedAt: at}); err != nil {
		t.Fatal(err)
	}

	raw, _ := os.ReadFile(filepath.Join(dir, tokenFile))
	for _, plain := range []string{tok, "marie@example.org"} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Fatalf("token file contains %q in plain text", plain)
		}
	}

	s2, err := Open(dir, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Token("zenodo@sandbox.zenodo.org").Reveal() != tok {
		t.Fatal("token did not survive a reopen")
	}
	st := s2.Status("zenodo@sandbox.zenodo.org")
	if !st.Connected || st.FromEnv || st.Account != "marie@example.org" || !st.ConnectedAt.Equal(at) {
		t.Fatalf("status = %+v", st)
	}
	if !s2.Token("zenodo@zenodo.org").IsZero() {
		t.Fatal("a sandbox token was returned for production")
	}
}

func TestWrongKeyDropsEntries(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, newKey(), nil)
	s.Save("k", Entry{Token: secret.New(tok)})

	s2, err := Open(dir, newKey(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Status("k").Connected {
		t.Fatal("entry decrypted with the wrong key")
	}
	// Reconnecting works and replaces the unreadable entry.
	if err := s2.Save("k", Entry{Token: secret.New("new")}); err != nil {
		t.Fatal(err)
	}
}

func TestEntriesCannotBeSwapped(t *testing.T) {
	dir := t.TempDir()
	key := newKey()
	s, _ := Open(dir, key, nil)
	s.Save("a", Entry{Token: secret.New(tok)})
	se, _ := s.seal("a", s.entries["a"])
	if _, err := s.open("b", se); err == nil {
		t.Fatal("an entry sealed for one key opened under another")
	}
}

func TestEnvOverridesAndDelete(t *testing.T) {
	s, _ := Open(t.TempDir(), newKey(), nil)
	s.Save("k", Entry{Token: secret.New("stored")})
	s.SetEnv("k", secret.New("from-env"), "ZENODO_TOKEN")
	if s.Token("k").Reveal() != "from-env" || !s.Status("k").FromEnv || s.Status("k").EnvVar != "ZENODO_TOKEN" {
		t.Fatal("environment token does not take precedence")
	}
	s.SetEnv("other", secret.String{}, "X") // empty: ignored
	if s.Status("other").Connected {
		t.Fatal("empty env token counted as connected")
	}

	s2, _ := Open(t.TempDir(), newKey(), nil)
	s2.Save("k", Entry{Token: secret.New("stored")})
	if err := s2.Delete("k"); err != nil || s2.Status("k").Connected || !s2.Token("k").IsZero() {
		t.Fatalf("delete: err=%v status=%+v", err, s2.Status("k"))
	}
}

func TestLoadKey(t *testing.T) {
	dir := t.TempDir()
	k1, created, err := LoadKey(dir, secret.String{})
	if err != nil || !created || len(k1) != keyLen {
		t.Fatalf("first: created=%v err=%v", created, err)
	}
	k2, created, err := LoadKey(dir, secret.String{})
	if err != nil || created || !bytes.Equal(k1, k2) {
		t.Fatalf("second: created=%v err=%v same=%v", created, err, bytes.Equal(k1, k2))
	}
	if _, _, err := LoadKey(dir, secret.New("not-base64!")); err == nil {
		t.Fatal("bad env key accepted")
	}
	envKey := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" // 32 zero bytes
	k3, created, err := LoadKey(t.TempDir(), secret.New(envKey))
	if err != nil || created || len(k3) != keyLen {
		t.Fatalf("env key: created=%v err=%v", created, err)
	}
}
