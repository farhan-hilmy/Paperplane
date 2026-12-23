// Package config reads Paperplane's settings from environment variables,
// optionally loaded from a .env file.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/farhan-hilmy/Paperplane/internal/platform/zenodo"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

type Config struct {
	Addr         string
	MaxFileBytes int64
	// DataDir holds the encrypted token file (and the key file when
	// SecretKey is not set).
	DataDir   string
	SecretKey secret.String

	// ZenodoToken is optional: when set it overrides the account connected
	// in the app.
	ZenodoToken   secret.String
	ZenodoBaseURL string
}

// FromEnv reads and checks the configuration.
func FromEnv() (Config, error) {
	c := Config{
		Addr:          getenv("PAPERPLANE_ADDR", "127.0.0.1:8080"),
		DataDir:       os.Getenv("PAPERPLANE_DATA_DIR"),
		SecretKey:     secret.New(strings.TrimSpace(os.Getenv("PAPERPLANE_SECRET_KEY"))),
		ZenodoToken:   secret.New(strings.TrimSpace(os.Getenv("ZENODO_TOKEN"))),
		ZenodoBaseURL: strings.TrimRight(getenv("ZENODO_BASE_URL", zenodo.SandboxURL), "/"),
	}
	var errs []error

	if c.DataDir == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			errs = append(errs, errors.New("cannot find a folder for Paperplane's data: set PAPERPLANE_DATA_DIR"))
		}
		c.DataDir = filepath.Join(dir, "Paperplane")
	}

	mb, err := strconv.ParseInt(getenv("PAPERPLANE_MAX_UPLOAD_MB", "500"), 10, 64)
	if err != nil || mb <= 0 {
		errs = append(errs, errors.New("PAPERPLANE_MAX_UPLOAD_MB must be a positive whole number"))
	}
	c.MaxFileBytes = mb << 20

	if c.ZenodoBaseURL == zenodo.ProductionURL && os.Getenv("PAPERPLANE_ALLOW_PRODUCTION") != "true" {
		errs = append(errs, errors.New("ZENODO_BASE_URL points at production Zenodo, where publishing is permanent and DOIs are real: "+
			"set PAPERPLANE_ALLOW_PRODUCTION=true to confirm"))
	}
	return c, errors.Join(errs...)
}

func getenv(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// LoadDotEnv sets variables from a KEY=VALUE file. Variables already set in
// the environment win. A missing file is not an error.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			// Do not echo the line: it may hold a secret.
			return fmt.Errorf("%s:%d: expected KEY=VALUE", path, n)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
	return sc.Err()
}
