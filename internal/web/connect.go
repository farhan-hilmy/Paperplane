package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
	"github.com/farhan-hilmy/Paperplane/internal/tokenstore"
)

// Connections stores the access tokens users connect in the app.
// *tokenstore.Store implements it.
type Connections interface {
	Status(key string) tokenstore.Status
	Save(key string, e tokenstore.Entry) error
	Delete(key string) error
}

const maxTokenLen = 4096

type connectView struct {
	layout
	Platforms []platformConn
}

type platformConn struct {
	P        publish.Publisher
	Help     publish.TokenHelp
	Status   tokenstore.Status
	Error    string
	Warnings []string
}

// connected reports whether p can be used. Platforms that need no token
// count as connected.
func (s *Server) connected(p publish.Publisher) bool {
	c, ok := p.(publish.Connectable)
	if !ok || s.cfg.Connections == nil {
		return true
	}
	return s.cfg.Connections.Status(c.CredentialKey()).Connected
}

func (s *Server) newConnectView() connectView {
	v := connectView{layout: s.base("Accounts")}
	for _, p := range s.cfg.Publishers {
		c, ok := p.(publish.Connectable)
		if !ok || s.cfg.Connections == nil {
			continue
		}
		v.Platforms = append(v.Platforms, platformConn{P: p, Help: c.TokenHelp(), Status: s.cfg.Connections.Status(c.CredentialKey())})
	}
	return v
}

func (s *Server) handleConnectPage(w http.ResponseWriter, r *http.Request) {
	v := s.newConnectView()
	q := r.URL.Query()
	switch {
	case q.Get("connected") != "":
		v.Notice = "Account connected."
	case q.Get("disconnected") != "":
		v.Notice = "Account disconnected. Its token was removed from Paperplane's storage."
	}
	s.render(w, http.StatusOK, "connect.html", v)
}

func (s *Server) connectable(w http.ResponseWriter, r *http.Request) (publish.Publisher, publish.Connectable, bool) {
	p, ok := s.publishers[r.PathValue("platform")]
	if !ok || s.cfg.Connections == nil {
		s.renderError(w, publish.ErrNotFound)
		return nil, nil, false
	}
	c, ok := p.(publish.Connectable)
	if !ok {
		s.renderError(w, publish.ErrNotFound)
		return nil, nil, false
	}
	return p, c, true
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	p, c, ok := s.connectable(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	tok := strings.TrimSpace(r.PostFormValue("token"))
	if strings.HasPrefix(strings.ToLower(tok), "bearer ") {
		tok = strings.TrimSpace(tok[len("bearer "):])
	}

	fail := func(status int, msg string) {
		v := s.newConnectView()
		for i := range v.Platforms {
			if v.Platforms[i].P.ID() == p.ID() {
				v.Platforms[i].Error = msg
			}
		}
		s.render(w, status, "connect.html", v)
	}
	switch {
	case tok == "":
		fail(http.StatusUnprocessableEntity, "Paste your access token.")
		return
	case len(tok) > maxTokenLen || strings.ContainsAny(tok, " \t\r\n"):
		fail(http.StatusUnprocessableEntity, "That does not look like an access token. Paste only the token itself.")
		return
	}

	acct, err := c.CheckToken(r.Context(), secret.New(tok))
	if err != nil {
		s.log.Warn("token check failed", "platform", p.ID(), "err", err)
		if errors.Is(err, publish.ErrUnauthorized) {
			fail(http.StatusUnprocessableEntity, p.Name()+" did not accept this token. Check that you copied all of it, and that it was created on "+
				hostOf(c.TokenHelp().CreateURL)+" (sandbox and production tokens are separate).")
			return
		}
		fail(http.StatusBadGateway, userMessage(p, err))
		return
	}

	entry := tokenstore.Entry{Token: secret.New(tok), Account: acct.Name, ConnectedAt: time.Now().UTC()}
	if err := s.cfg.Connections.Save(c.CredentialKey(), entry); err != nil {
		s.log.Error("saving token failed", "platform", p.ID(), "err", err)
		fail(http.StatusInternalServerError, "The token is valid, but Paperplane could not save it: "+err.Error())
		return
	}
	s.log.Info("account connected", "platform", p.ID(), "account_id", acct.ID)
	http.Redirect(w, r, "/connect?connected="+p.ID(), http.StatusSeeOther)
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	p, c, ok := s.connectable(w, r)
	if !ok {
		return
	}
	if err := s.cfg.Connections.Delete(c.CredentialKey()); err != nil {
		s.log.Error("removing token failed", "platform", p.ID(), "err", err)
		s.renderError(w, err)
		return
	}
	s.log.Info("account disconnected", "platform", p.ID())
	http.Redirect(w, r, "/connect?disconnected="+p.ID(), http.StatusSeeOther)
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	host, _, _ := strings.Cut(u, "/")
	return host
}
