// Package zenodo publishes works to Zenodo through its official REST API
// (the deposition API, https://developers.zenodo.org).
package zenodo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

const (
	SandboxURL    = "https://sandbox.zenodo.org"
	ProductionURL = "https://zenodo.org"
	userAgent     = "Paperplane/0.1 (+https://github.com/farhan-hilmy/Paperplane)"
)

// TokenFunc returns the current access token, or a zero String when no
// account is connected. It is called for every request, so connecting or
// disconnecting takes effect immediately.
type TokenFunc func() secret.String

// StaticToken returns a TokenFunc that always returns tok.
func StaticToken(tok secret.String) TokenFunc { return func() secret.String { return tok } }

type Client struct {
	base   *url.URL
	tokens TokenFunc
	http   *http.Client
}

var (
	_ publish.Publisher   = (*Client)(nil)
	_ publish.Connectable = (*Client)(nil)
)

// New returns a Zenodo client for baseURL (SandboxURL or ProductionURL).
// httpClient may be nil.
func New(baseURL string, tokens TokenFunc, httpClient *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("zenodo: invalid base URL %q", baseURL)
	}
	if tokens == nil {
		return nil, errors.New("zenodo: no token source")
	}
	if httpClient == nil {
		httpClient = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 5 * time.Minute, // counted after the request body is sent
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
		}}
	}
	return &Client{base: u, tokens: tokens, http: httpClient}, nil
}

func (c *Client) ID() string     { return "zenodo" }
func (c *Client) MintsDOI() bool { return true }
func (c *Client) Name() string {
	if c.IsSandbox() {
		return "Zenodo (sandbox)"
	}
	return "Zenodo"
}

// IsSandbox reports whether records go to the sandbox (test DOIs only).
func (c *Client) IsSandbox() bool { return strings.HasPrefix(c.base.Host, "sandbox.") }

// deposition is the part of Zenodo's deposition resource we read.
type deposition struct {
	ID        int    `json:"id"`
	RecordID  int    `json:"record_id"`
	Submitted bool   `json:"submitted"`
	State     string `json:"state"`
	DOI       string `json:"doi"`
	DOIURL    string `json:"doi_url"`
	Links     struct {
		Bucket          string `json:"bucket"`
		HTML            string `json:"html"`
		LatestDraftHTML string `json:"latest_draft_html"`
		RecordHTML      string `json:"record_html"`
	} `json:"links"`
	Metadata struct {
		Title           string          `json:"title"`
		Description     string          `json:"description"`
		UploadType      string          `json:"upload_type"`
		PublicationType string          `json:"publication_type"`
		Keywords        []string        `json:"keywords"`
		License         json.RawMessage `json:"license"`
		Creators        []creator       `json:"creators"`
		PrereserveDOI   struct {
			DOI string `json:"doi"`
		} `json:"prereserve_doi"`
	} `json:"metadata"`
	Files []struct {
		Filename string `json:"filename"`
		Filesize int64  `json:"filesize"`
	} `json:"files"`
}

func (c *Client) CreateDraft(ctx context.Context) (publish.DraftRef, error) {
	var d deposition
	if err := c.doJSON(ctx, "create draft", http.MethodPost, c.api("deposit/depositions"), struct{}{}, &d); err != nil {
		return publish.DraftRef{}, err
	}
	return publish.DraftRef{ID: strconv.Itoa(d.ID), UploadURL: d.Links.Bucket}, nil
}

func (c *Client) UploadFile(ctx context.Context, ref publish.DraftRef, filename string, r io.Reader, size int64) error {
	bucket := ref.UploadURL
	if bucket == "" {
		d, err := c.getDeposition(ctx, ref.ID)
		if err != nil {
			return err
		}
		bucket = d.Links.Bucket
	}
	// The bucket URL comes from Zenodo's response. Only send the token to
	// the host we were configured for.
	bu, err := url.Parse(bucket)
	if err != nil || bu.Scheme != c.base.Scheme || bu.Host != c.base.Host {
		return fmt.Errorf("zenodo: unexpected upload URL %q", bucket)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		strings.TrimRight(bucket, "/")+"/"+url.PathEscape(filename), io.NopCloser(r))
	if err != nil {
		return err
	}
	req.ContentLength = size // stream with a known length, never buffer the file
	req.Header.Set("Content-Type", "application/octet-stream")
	return c.do(req, "upload file", nil)
}

func (c *Client) SetMetadata(ctx context.Context, ref publish.DraftRef, w publish.Work) error {
	u, err := c.depositionURL(ref.ID, "")
	if err != nil {
		return err
	}
	body := map[string]any{"metadata": toMetadata(w)}
	return c.doJSON(ctx, "save metadata", http.MethodPut, u, body, nil)
}

func (c *Client) GetDraft(ctx context.Context, id string) (publish.Draft, error) {
	d, err := c.getDeposition(ctx, id)
	if err != nil {
		return publish.Draft{}, err
	}
	m := d.Metadata
	out := publish.Draft{
		Ref:         publish.DraftRef{ID: strconv.Itoa(d.ID), UploadURL: d.Links.Bucket},
		Title:       m.Title,
		Description: htmlToText(m.Description),
		TypeLabel:   typeLabel(m.UploadType, m.PublicationType),
		Keywords:    m.Keywords,
		License:     publish.LicenseLabel(licenseID(m.License)),
		ReservedDOI: m.PrereserveDOI.DOI,
		EditURL:     firstNonEmpty(d.Links.LatestDraftHTML, d.Links.HTML, c.base.String()+"/deposit/"+strconv.Itoa(d.ID)),
		Published:   d.Submitted || d.State == "done",
	}
	for _, a := range m.Creators {
		out.Authors = append(out.Authors, publish.Author{Name: a.Name, Affiliation: a.Affiliation})
	}
	for _, f := range d.Files {
		out.Files = append(out.Files, publish.File{Name: f.Filename, Size: f.Filesize})
	}
	if c.IsSandbox() {
		// The sandbox reserves a 10.5281 DOI but publishes under the 10.5072
		// test prefix, so the reserved one would be misleading.
		out.ReservedDOI = ""
	}
	if out.Published {
		out.Record = c.record(d)
	}
	return out, nil
}

func (c *Client) Publish(ctx context.Context, ref publish.DraftRef) (publish.Record, error) {
	u, err := c.depositionURL(ref.ID, "/actions/publish")
	if err != nil {
		return publish.Record{}, err
	}
	var d deposition
	if err := c.doJSON(ctx, "publish", http.MethodPost, u, nil, &d); err != nil {
		return publish.Record{}, err
	}
	return c.record(d), nil
}

func (c *Client) DiscardDraft(ctx context.Context, ref publish.DraftRef) error {
	u, err := c.depositionURL(ref.ID, "")
	if err != nil {
		return err
	}
	return c.doJSON(ctx, "discard draft", http.MethodDelete, u, nil, nil)
}

func (c *Client) record(d deposition) publish.Record {
	id := d.RecordID
	if id == 0 {
		id = d.ID
	}
	doi := firstNonEmpty(d.DOI, d.Metadata.PrereserveDOI.DOI)
	// Current Zenodo puts the record page (/records/<id>) in links.html;
	// links.record_html is the legacy /record/<id> form that redirects.
	link := ""
	if strings.Contains(d.Links.HTML, "/records/") {
		link = d.Links.HTML
	} else if d.Links.RecordHTML != "" {
		link = d.Links.RecordHTML
	}
	if link == "" {
		link = c.base.String() + "/records/" + strconv.Itoa(id)
	}
	return publish.Record{ID: strconv.Itoa(id), DOI: doi, URL: link}
}

func (c *Client) getDeposition(ctx context.Context, id string) (deposition, error) {
	var d deposition
	u, err := c.depositionURL(id, "")
	if err != nil {
		return d, err
	}
	err = c.doJSON(ctx, "load draft", http.MethodGet, u, nil, &d)
	return d, err
}

func (c *Client) api(path string) string { return c.base.String() + "/api/" + path }

func (c *Client) depositionURL(id, suffix string) (string, error) {
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return "", publish.ErrNotFound
	}
	return c.api("deposit/depositions/" + id + suffix), nil
}

func (c *Client) doJSON(ctx context.Context, op, method, u string, in, out any) error {
	return c.doJSONWith(ctx, c.tokens(), op, method, u, in, out)
}

func (c *Client) doJSONWith(ctx context.Context, tok secret.String, op, method, u string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.doWith(req, tok, op, out)
}

func (c *Client) do(req *http.Request, op string, out any) error {
	return c.doWith(req, c.tokens(), op, out)
}

// doWith sends req with tok and decodes a JSON response into out (if not nil).
// Non-2xx responses become *publish.APIError.
func (c *Client) doWith(req *http.Request, tok secret.String, op string, out any) error {
	if tok.IsZero() {
		return publish.ErrNotConnected
	}
	req.Header.Set("Authorization", "Bearer "+tok.Reveal())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error includes the URL but never headers, so the token is safe.
		return fmt.Errorf("zenodo: %s: %w", op, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("zenodo: %s: reading response: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return parseError(op, resp.StatusCode, b)
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("zenodo: %s: unexpected response: %w", op, err)
		}
	}
	return nil
}

func parseError(op string, status int, body []byte) error {
	e := &publish.APIError{Platform: "Zenodo", Op: op, Status: status}
	var r struct {
		Message string `json:"message"`
		Errors  []struct {
			Field    string   `json:"field"`
			Message  string   `json:"message"`
			Messages []string `json:"messages"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &r) == nil {
		e.Message = r.Message
		for _, fe := range r.Errors {
			msg := fe.Message
			if msg == "" {
				msg = strings.Join(fe.Messages, " ")
			}
			e.FieldErrors = append(e.FieldErrors, publish.FieldError{Field: fe.Field, Message: msg})
		}
	}
	if e.Message == "" {
		e.Message = http.StatusText(status)
	}
	return e
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
