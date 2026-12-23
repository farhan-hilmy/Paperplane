// Package tokenstore keeps platform access tokens encrypted on disk
// (AES-256-GCM), with optional overrides from environment variables.
//
// The encryption key comes from PAPERPLANE_SECRET_KEY or, if that is not set,
// from a key file created next to the token file. A key file protects tokens
// in copies of the token file (backups, sync folders, a stray commit). It does
// not protect against someone who can read both files.
package tokenstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

const (
	tokenFile = "tokens.json"
	keyFile   = "secret.key"
	keyLen    = 32
)

// Entry is one stored connection.
type Entry struct {
	Token       secret.String
	Account     string
	ConnectedAt time.Time
}

// Status describes a connection without revealing the token.
type Status struct {
	Connected   bool
	FromEnv     bool // the token comes from an environment variable
	EnvVar      string
	Account     string
	ConnectedAt time.Time
}

type Store struct {
	mu      sync.RWMutex
	path    string
	aead    cipher.AEAD
	entries map[string]Entry
	env     map[string]envToken
}

type envToken struct {
	tok secret.String
	vr  string
}

// fileFormat is tokens.json. Each entry is sealed separately, with its key as
// additional data, so entries cannot be swapped between platforms.
type fileFormat struct {
	Version int                    `json:"version"`
	Entries map[string]sealedEntry `json:"entries"`
}

type sealedEntry struct {
	Nonce string `json:"nonce"`
	Data  string `json:"data"`
}

type plainEntry struct {
	Token       string    `json:"token"`
	Account     string    `json:"account"`
	ConnectedAt time.Time `json:"connected_at"`
}

// LoadKey returns the encryption key: from envKey (base64 of 32 bytes) when
// set, otherwise from dir/secret.key, which is created if missing.
func LoadKey(dir string, envKey secret.String) (key []byte, created bool, err error) {
	if !envKey.IsZero() {
		key, err = base64.StdEncoding.DecodeString(strings.TrimSpace(envKey.Reveal()))
		if err != nil || len(key) != keyLen {
			return nil, false, errors.New("PAPERPLANE_SECRET_KEY must be 32 random bytes in base64 (e.g. `openssl rand -base64 32`)")
		}
		return key, false, nil
	}
	path := filepath.Join(dir, keyFile)
	b, err := os.ReadFile(path)
	if err == nil {
		key, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(key) != keyLen {
			return nil, false, fmt.Errorf("%s is not a valid key file", path)
		}
		return key, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	key = make([]byte, keyLen)
	rand.Read(key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, false, err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return key, true, err
}

// Open loads dir/tokens.json. Entries that cannot be decrypted (for example
// after the key changed) are skipped with a warning; reconnecting replaces them.
func Open(dir string, key []byte, log *slog.Logger) (*Store, error) {
	if len(key) != keyLen {
		return nil, errors.New("tokenstore: key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, tokenFile), aead: aead, entries: map[string]Entry{}, env: map[string]envToken{}}

	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var ff fileFormat
	if err := json.Unmarshal(b, &ff); err != nil {
		return nil, fmt.Errorf("tokenstore: %s is damaged: %w", s.path, err)
	}
	for k, se := range ff.Entries {
		e, err := s.open(k, se)
		if err != nil {
			if log != nil {
				log.Warn("stored token could not be decrypted; reconnect the account", "account", k)
			}
			continue
		}
		s.entries[k] = e
	}
	return s, nil
}

// SetEnv makes tok (from environment variable envVar) take precedence over
// any stored token for key.
func (s *Store) SetEnv(key string, tok secret.String, envVar string) {
	if tok.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.env[key] = envToken{tok: tok, vr: envVar}
}

// Token returns the token to use for key, or a zero String.
func (s *Store) Token(key string) secret.String {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e, ok := s.env[key]; ok {
		return e.tok
	}
	return s.entries[key].Token
}

func (s *Store) Status(key string) Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e, ok := s.env[key]; ok {
		return Status{Connected: true, FromEnv: true, EnvVar: e.vr}
	}
	if e, ok := s.entries[key]; ok {
		return Status{Connected: true, Account: e.Account, ConnectedAt: e.ConnectedAt}
	}
	return Status{}
}

// Save stores e under key and writes the file.
func (s *Store) Save(key string, e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.entries[key]
	s.entries[key] = e
	if err := s.write(); err != nil {
		if had {
			s.entries[key] = old
		} else {
			delete(s.entries, key)
		}
		return err
	}
	return nil
}

// Delete removes the stored token for key. An environment token is not affected.
func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.entries[key]
	if !had {
		return nil
	}
	delete(s.entries, key)
	if err := s.write(); err != nil {
		s.entries[key] = old
		return err
	}
	return nil
}

func (s *Store) seal(key string, e Entry) (sealedEntry, error) {
	pt, err := json.Marshal(plainEntry{Token: e.Token.Reveal(), Account: e.Account, ConnectedAt: e.ConnectedAt})
	if err != nil {
		return sealedEntry{}, err
	}
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	ct := s.aead.Seal(nil, nonce, pt, []byte(key))
	return sealedEntry{
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		Data:  base64.StdEncoding.EncodeToString(ct),
	}, nil
}

func (s *Store) open(key string, se sealedEntry) (Entry, error) {
	nonce, err1 := base64.StdEncoding.DecodeString(se.Nonce)
	ct, err2 := base64.StdEncoding.DecodeString(se.Data)
	if err1 != nil || err2 != nil || len(nonce) != s.aead.NonceSize() {
		return Entry{}, errors.New("malformed entry")
	}
	pt, err := s.aead.Open(nil, nonce, ct, []byte(key))
	if err != nil {
		return Entry{}, err
	}
	var p plainEntry
	if err := json.Unmarshal(pt, &p); err != nil {
		return Entry{}, err
	}
	return Entry{Token: secret.New(p.Token), Account: p.Account, ConnectedAt: p.ConnectedAt}, nil
}

// write saves all entries atomically: a temp file, then rename.
func (s *Store) write() error {
	ff := fileFormat{Version: 1, Entries: map[string]sealedEntry{}}
	for k, e := range s.entries {
		se, err := s.seal(k, e)
		if err != nil {
			return err
		}
		ff.Entries[k] = se
	}
	b, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".tokens-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	// CreateTemp already uses 0600 on Unix. Windows ignores most of it; there
	// the file is protected by living in the user's own profile folder.
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}
