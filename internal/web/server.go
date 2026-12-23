// Package web serves Paperplane's HTML interface.
package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

type Config struct {
	Publishers []publish.Publisher
	// Connections stores tokens connected in the app. It may be nil when
	// no publisher needs one.
	Connections  Connections
	MaxFileBytes int64
	TempDir      string // "" means the OS temp dir
	Logger       *slog.Logger
}

type Server struct {
	cfg        Config
	publishers map[string]publish.Publisher
	pages      map[string]*template.Template
	log        *slog.Logger
}

func New(cfg Config) (*Server, error) {
	if len(cfg.Publishers) == 0 {
		return nil, errors.New("web: no publishers configured")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	s := &Server{cfg: cfg, publishers: map[string]publish.Publisher{}, pages: map[string]*template.Template{}, log: cfg.Logger}
	for _, p := range cfg.Publishers {
		s.publishers[p.ID()] = p
	}
	funcs := template.FuncMap{"bytes": humanBytes, "join": strings.Join}
	for _, page := range []string{"index.html", "preview.html", "result.html", "error.html", "connect.html"} {
		t, err := template.New("base.html").Funcs(funcs).ParseFS(templateFS, "templates/base.html", "templates/"+page)
		if err != nil {
			return nil, fmt.Errorf("web: parsing %s: %w", page, err)
		}
		s.pages[page] = t
	}
	return s, nil
}

// Handler returns the app's routes, with cross-site request forgery
// protection on every unsafe method.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("POST /uploads", s.handleUpload)
	mux.HandleFunc("GET /p/{platform}/drafts/{id}", s.handleDraft)
	mux.HandleFunc("POST /p/{platform}/drafts/{id}/publish", s.handlePublish)
	mux.HandleFunc("POST /p/{platform}/drafts/{id}/discard", s.handleDiscard)
	mux.HandleFunc("GET /connect", s.handleConnectPage)
	mux.HandleFunc("POST /connect/{platform}", s.handleConnect)
	mux.HandleFunc("POST /connect/{platform}/disconnect", s.handleDisconnect)
	return s.logRequests(http.NewCrossOriginProtection().Handler(mux))
}

// ---- view models ----

type layout struct {
	Title   string
	Sandbox bool // every publisher is a sandbox
	Notice  string
}

type indexView struct {
	layout
	Publishers []publish.Publisher
	// NotConnected lists publishers whose account still has to be connected.
	NotConnected []publish.Publisher
	Form         formValues
	Errors       map[string]string
	ErrorList    []string
	WorkTypes    []publish.Option
	Licenses     []publish.Option
	MaxBytes     int64
}

type draftView struct {
	layout
	Platform publish.Publisher
	Draft    publish.Draft
	Error    string
}

type errorView struct {
	layout
	Message string
	Details []string
}

func (s *Server) base(title string) layout {
	l := layout{Title: title, Sandbox: true}
	for _, p := range s.cfg.Publishers {
		if sb, ok := p.(interface{ IsSandbox() bool }); !ok || !sb.IsSandbox() {
			l.Sandbox = false
		}
	}
	return l
}

func (s *Server) newIndexView(fv formValues) indexView {
	if len(fv.Authors) == 0 {
		fv.Authors = []publish.Author{{}}
	}
	if fv.Primary == "" {
		fv.Primary = s.cfg.Publishers[0].ID()
	}
	if fv.Type == "" {
		fv.Type = string(publish.TypePreprint)
	}
	if fv.License == "" {
		fv.License = "cc-by-4.0"
	}
	var primaries, notConnected []publish.Publisher
	for _, p := range s.cfg.Publishers {
		if p.MintsDOI() {
			primaries = append(primaries, p)
		}
		if !s.connected(p) {
			notConnected = append(notConnected, p)
		}
	}
	return indexView{
		layout:       s.base("New upload"),
		Publishers:   primaries,
		NotConnected: notConnected,
		Form:         fv,
		Errors:       map[string]string{},
		WorkTypes:    publish.WorkTypes,
		Licenses:     publish.Licenses,
		MaxBytes:     s.cfg.MaxFileBytes,
	}
}

// ---- handlers ----

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	v := s.newIndexView(formValues{})
	if r.URL.Query().Get("discarded") == "1" {
		v.Notice = "The draft was discarded. Nothing was published."
	}
	s.render(w, http.StatusOK, "index.html", v)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	fv, file, err := parseUpload(w, r, s.cfg.MaxFileBytes, s.cfg.TempDir)
	defer file.Remove()
	if err != nil {
		s.renderFormError(w, fv, err)
		return
	}

	// Validate everything before touching the repository.
	work := fv.work()
	fields := map[string]string{}
	var verr *publish.ValidationError
	if err := work.Validate(); errors.As(err, &verr) {
		fields = verr.Fields
	}
	p, ok := s.publishers[fv.Primary]
	switch {
	case !ok || !p.MintsDOI():
		fields["primary"] = "Choose the repository that mints the DOI."
	case !s.connected(p):
		fields["primary"] = "Connect your " + p.Name() + " account on the Accounts page first."
	}
	switch {
	case file == nil:
		fields["file"] = "Choose a file to upload."
	case file.Size == 0:
		fields["file"] = "The file is empty."
	}
	if len(fields) > 0 {
		s.renderFormError(w, fv, &publish.ValidationError{Fields: fields})
		return
	}

	ref, err := s.createDraft(r.Context(), p, work, file)
	if err != nil {
		s.log.Warn("creating draft failed", "platform", p.ID(), "err", err)
		s.renderFormError(w, fv, err)
		return
	}
	s.log.Info("draft created", "platform", p.ID(), "draft", ref.ID, "bytes", file.Size)
	http.Redirect(w, r, draftPath(p, ref.ID), http.StatusSeeOther)
}

// createDraft runs create, upload and metadata. If a later step fails the
// half-made draft is deleted so it does not linger in the user's account.
func (s *Server) createDraft(ctx context.Context, p publish.Publisher, work publish.Work, file *spooledFile) (publish.DraftRef, error) {
	ref, err := p.CreateDraft(ctx)
	if err != nil {
		return ref, err
	}
	err = func() error {
		f, err := file.Open()
		if err != nil {
			return err
		}
		defer f.Close()
		if err := p.UploadFile(ctx, ref, file.Name, f, file.Size); err != nil {
			return err
		}
		return p.SetMetadata(ctx, ref, work)
	}()
	if err != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if derr := p.DiscardDraft(cctx, ref); derr != nil {
			s.log.Warn("could not clean up draft", "platform", p.ID(), "draft", ref.ID, "err", derr)
		}
		return publish.DraftRef{}, err
	}
	return ref, nil
}

func (s *Server) handleDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := s.platform(w, r)
	if !ok {
		return
	}
	d, err := p.GetDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		s.renderError(w, err)
		return
	}
	s.renderDraft(w, http.StatusOK, p, d, "")
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	p, ok := s.platform(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	d, err := p.GetDraft(r.Context(), id)
	if err != nil {
		s.renderError(w, err)
		return
	}
	if d.Published { // a double submit or a reload: just show the result
		http.Redirect(w, r, draftPath(p, id), http.StatusSeeOther)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		s.renderDraft(w, http.StatusUnprocessableEntity, p, d, "Tick the box to confirm that you understand publishing is permanent.")
		return
	}
	rec, err := p.Publish(r.Context(), d.Ref)
	if err != nil {
		s.log.Warn("publish failed", "platform", p.ID(), "draft", id, "err", err)
		s.renderDraft(w, http.StatusBadGateway, p, d, userMessage(p, err))
		return
	}
	s.log.Info("published", "platform", p.ID(), "draft", id, "record", rec.ID, "doi", rec.DOI)
	http.Redirect(w, r, draftPath(p, id), http.StatusSeeOther)
}

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request) {
	p, ok := s.platform(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := p.DiscardDraft(r.Context(), publish.DraftRef{ID: id}); err != nil {
		s.renderError(w, err)
		return
	}
	s.log.Info("draft discarded", "platform", p.ID(), "draft", id)
	http.Redirect(w, r, "/?discarded=1", http.StatusSeeOther)
}

// ---- rendering ----

func (s *Server) platform(w http.ResponseWriter, r *http.Request) (publish.Publisher, bool) {
	p, ok := s.publishers[r.PathValue("platform")]
	if !ok {
		s.renderError(w, publish.ErrNotFound)
	}
	return p, ok
}

func (s *Server) renderDraft(w http.ResponseWriter, status int, p publish.Publisher, d publish.Draft, msg string) {
	if d.Published {
		s.render(w, status, "result.html", draftView{layout: s.base("Published"), Platform: p, Draft: d})
		return
	}
	s.render(w, status, "preview.html", draftView{layout: s.base("Review draft"), Platform: p, Draft: d, Error: msg})
}

func (s *Server) renderFormError(w http.ResponseWriter, fv formValues, err error) {
	v := s.newIndexView(fv)
	status := http.StatusBadGateway
	var verr *publish.ValidationError
	var aerr *publish.APIError
	switch {
	case errors.As(err, &verr):
		status = http.StatusUnprocessableEntity
		v.Errors = verr.Fields
		keys := make([]string, 0, len(verr.Fields))
		for k := range verr.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v.ErrorList = append(v.ErrorList, verr.Fields[k])
		}
	case errors.Is(err, publish.ErrFileTooLarge):
		status = http.StatusRequestEntityTooLarge
		msg := fmt.Sprintf("The file is larger than the %s limit.", humanBytes(s.cfg.MaxFileBytes))
		v.Errors["file"] = msg
		v.ErrorList = []string{msg}
	default:
		p := s.publishers[fv.Primary]
		v.ErrorList = []string{userMessage(p, err)}
		if errors.As(err, &aerr) {
			for _, f := range aerr.FieldErrors {
				v.ErrorList = append(v.ErrorList, f.Field+": "+f.Message)
			}
		}
	}
	v.ErrorList = append(v.ErrorList, "Please choose your file again before resubmitting.")
	s.render(w, status, "index.html", v)
}

func (s *Server) renderError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, publish.ErrNotFound) {
		status = http.StatusNotFound
	}
	v := errorView{layout: s.base("Something went wrong"), Message: userMessage(nil, err)}
	var aerr *publish.APIError
	if errors.As(err, &aerr) {
		for _, f := range aerr.FieldErrors {
			v.Details = append(v.Details, f.Field+": "+f.Message)
		}
	}
	s.render(w, status, "error.html", v)
}

// userMessage explains an error in words a researcher can act on.
func userMessage(p publish.Publisher, err error) string {
	name := "The repository"
	if p != nil {
		name = p.Name()
	}
	var aerr *publish.APIError
	switch {
	case errors.Is(err, publish.ErrUnauthorized):
		msg := name + " rejected the access token. It may have been revoked, or it lacks a required scope"
		if p != nil {
			if c, ok := p.(publish.Connectable); ok {
				msg += " (" + strings.Join(c.TokenHelp().Scopes, ", ") + ")"
			}
		}
		return msg + ". Connect the account again on the Accounts page with a new token."
	case errors.Is(err, publish.ErrNotConnected):
		return "Connect your " + name + " account on the Accounts page first."
	case errors.Is(err, publish.ErrNotFound):
		return "That draft or record was not found. It may have been deleted, or it belongs to another account."
	case errors.Is(err, publish.ErrFileTooLarge):
		return name + " refused the file because it is too large."
	case errors.As(err, &aerr):
		return fmt.Sprintf("%s could not %s: %s", aerr.Platform, aerr.Op, aerr.Message)
	case errors.Is(err, context.Canceled):
		return "The request was cancelled before it finished."
	case errors.Is(err, context.DeadlineExceeded):
		return name + " took too long to answer. Try again in a moment."
	default:
		return "Could not reach " + strings.ToLower(name[:1]) + name[1:] + ": " + err.Error()
	}
}

func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; form-action 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.WriteHeader(status)
	if err := s.pages[page].ExecuteTemplate(w, "base.html", data); err != nil {
		s.log.Error("rendering page failed", "page", page, "err", err)
	}
}

func draftPath(p publish.Publisher, id string) string { return "/p/" + p.ID() + "/drafts/" + id }

// logRequests logs method, path, status and duration. It never logs
// headers, query strings or bodies.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/static/") {
			return
		}
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration", time.Since(start).Round(time.Millisecond))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int)        { w.status = code; w.ResponseWriter.WriteHeader(code) }
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
