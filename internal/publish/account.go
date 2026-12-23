package publish

import (
	"context"
	"errors"

	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

// ErrNotConnected means no access token is configured for the platform.
var ErrNotConnected = errors.New("no account is connected")

// Connectable is implemented by platforms whose account the user connects
// with a personal access token.
type Connectable interface {
	// CredentialKey identifies where a token is valid, e.g.
	// "zenodo@sandbox.zenodo.org", so a sandbox token is never used against
	// production.
	CredentialKey() string
	// TokenHelp tells the user where to create a token and which scopes it needs.
	TokenHelp() TokenHelp
	// CheckToken verifies tok without changing anything on the platform.
	// It returns ErrUnauthorized when the token is not valid.
	CheckToken(ctx context.Context, tok secret.String) (Account, error)
}

type TokenHelp struct {
	CreateURL string
	Scopes    []string
}

// Account is what a token check found out.
type Account struct {
	ID   string
	Name string // e.g. the account's email; may be empty
	// Unconfirmed lists required scopes the check could not confirm, because
	// the platform does not report them.
	Unconfirmed []string
}
