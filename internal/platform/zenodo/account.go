package zenodo

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

// Scopes a token needs: create/edit drafts and upload files, and publish.
var requiredScopes = []string{"deposit:write", "deposit:actions"}

func (c *Client) CredentialKey() string { return "zenodo@" + c.base.Host }

func (c *Client) TokenHelp() publish.TokenHelp {
	return publish.TokenHelp{
		CreateURL: c.base.String() + "/account/settings/applications/tokens/new/",
		Scopes:    requiredScopes,
	}
}

// CheckToken asks Zenodo who the token belongs to (GET /api/me), which
// returns 401 for an invalid token.
//
// Zenodo does not report a token's scopes, and requests that would reveal a
// missing scope without side effects answer 404 before checking the token at
// all, so scopes are reported as unconfirmed. A missing scope shows up as a
// clear "rejected the access token" error on the first upload.
func (c *Client) CheckToken(ctx context.Context, tok secret.String) (publish.Account, error) {
	if tok.IsZero() {
		return publish.Account{}, publish.ErrUnauthorized
	}
	acct := publish.Account{Unconfirmed: requiredScopes}
	var me struct {
		ID    int    `json:"id"`
		Email string `json:"email"`
	}
	err := c.doJSONWith(ctx, tok, "check token", http.MethodGet, c.api("me"), nil, &me)
	var aerr *publish.APIError
	switch {
	case err == nil:
		acct.ID, acct.Name = strconv.Itoa(me.ID), me.Email
		return acct, nil
	case errors.As(err, &aerr) && aerr.Status == http.StatusForbidden:
		// The token is valid but may not be allowed to read the profile.
		return acct, nil
	default:
		return acct, err // ErrUnauthorized for 401, or a network/API problem
	}
}
