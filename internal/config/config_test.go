package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("# comment\nPP_A=one\nexport PP_B=\"two words\"\nPP_C=from-file\n"), 0o600)
	t.Setenv("PP_C", "from-env")
	t.Setenv("PP_A", "")
	os.Unsetenv("PP_A")
	t.Setenv("PP_B", "")
	os.Unsetenv("PP_B")

	if err := LoadDotEnv(p); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("PP_A") != "one" || os.Getenv("PP_B") != "two words" || os.Getenv("PP_C") != "from-env" {
		t.Fatalf("got A=%q B=%q C=%q", os.Getenv("PP_A"), os.Getenv("PP_B"), os.Getenv("PP_C"))
	}
}

func TestBadLineDoesNotEchoSecret(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("sekrit-token-value\n"), 0o600)
	err := LoadDotEnv(p)
	if err == nil || strings.Contains(err.Error(), "sekrit") {
		t.Fatalf("err = %v", err)
	}
}

func TestProductionNeedsOptIn(t *testing.T) {
	t.Setenv("ZENODO_TOKEN", "x")
	t.Setenv("ZENODO_BASE_URL", "https://zenodo.org/")
	t.Setenv("PAPERPLANE_ALLOW_PRODUCTION", "")
	if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), "PAPERPLANE_ALLOW_PRODUCTION") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("PAPERPLANE_ALLOW_PRODUCTION", "true")
	if _, err := FromEnv(); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultsToSandbox(t *testing.T) {
	t.Setenv("ZENODO_TOKEN", "x")
	t.Setenv("ZENODO_BASE_URL", "")
	c, err := FromEnv()
	if err != nil || c.ZenodoBaseURL != "https://sandbox.zenodo.org" || c.Addr != "127.0.0.1:8080" {
		t.Fatalf("cfg = %+v, err = %v", c, err)
	}
}
