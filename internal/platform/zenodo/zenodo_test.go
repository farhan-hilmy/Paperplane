package zenodo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
)

const testToken = "tok-very-secret-123"

// fakeZenodo imitates the parts of the deposition API Paperplane uses.
type fakeZenodo struct {
	mu        sync.Mutex
	srv       *httptest.Server
	bucketURL string // overrides the bucket link when set
	files     map[string]string
	metadata  map[string]any
	published bool
	deleted   bool
	authFails int
}

func newFake(t *testing.T) *fakeZenodo {
	f := &fakeZenodo{files: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/deposit/depositions", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		f.writeDeposition(w)
	})
	mux.HandleFunc("PUT /api/files/bucket-1/{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength < 0 {
			t.Error("upload sent without Content-Length")
		}
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.files[r.PathValue("name")] = string(b)
		f.mu.Unlock()
		w.WriteHeader(201)
		w.Write([]byte(`{"key":"x"}`))
	})
	mux.HandleFunc("PUT /api/deposit/depositions/42", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Metadata map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("metadata body: %v", err)
		}
		if body.Metadata["title"] == "" {
			w.WriteHeader(400)
			w.Write([]byte(`{"status":400,"message":"Validation error.","errors":[{"field":"metadata.title","messages":["Missing data for required field."]}]}`))
			return
		}
		f.mu.Lock()
		f.metadata = body.Metadata
		f.mu.Unlock()
		f.writeDeposition(w)
	})
	mux.HandleFunc("GET /api/deposit/depositions/42", func(w http.ResponseWriter, r *http.Request) { f.writeDeposition(w) })
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":65832,"email":"marie@example.org","roles":[]}`))
	})
	mux.HandleFunc("POST /api/deposit/depositions/42/actions/publish", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.published = true
		f.mu.Unlock()
		w.WriteHeader(202)
		f.writeDeposition(w)
	})
	mux.HandleFunc("DELETE /api/deposit/depositions/42", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.deleted = true
		f.mu.Unlock()
		w.WriteHeader(204)
	})
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			f.mu.Lock()
			f.authFails++
			f.mu.Unlock()
			w.WriteHeader(401)
			w.Write([]byte(`{"message":"The server could not verify that you are authorized to access the URL requested.","status":401}`))
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeZenodo) writeDeposition(w http.ResponseWriter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	bucket := f.bucketURL
	if bucket == "" {
		bucket = f.srv.URL + "/api/files/bucket-1"
	}
	md := map[string]any{"prereserve_doi": map[string]any{"doi": "10.5072/zenodo.42"}}
	for k, v := range f.metadata {
		md[k] = v
	}
	var files []map[string]any
	for name, body := range f.files {
		files = append(files, map[string]any{"filename": name, "filesize": len(body)})
	}
	d := map[string]any{
		"id": 42, "record_id": 42, "submitted": f.published, "state": "unsubmitted",
		"links": map[string]any{
			"bucket":            bucket,
			"html":              f.srv.URL + "/deposit/42",
			"latest_draft_html": f.srv.URL + "/deposit/42",
		},
		"metadata": md,
		"files":    files,
	}
	if f.published {
		d["state"] = "done"
		d["doi"] = "10.5072/zenodo.42"
		// Shape seen on sandbox.zenodo.org after publishing.
		d["links"].(map[string]any)["record_html"] = f.srv.URL + "/record/42"
		d["links"].(map[string]any)["html"] = f.srv.URL + "/records/42"
	}
	json.NewEncoder(w).Encode(d)
}

func sampleWork() publish.Work {
	return publish.Work{
		Title:       "On paper planes",
		Authors:     []publish.Author{{Name: "Curie, Marie", Affiliation: "Sorbonne"}, {Name: "Doe, Jane"}},
		Description: "First <paragraph>.\n\nSecond line one\nline two",
		Type:        publish.TypePreprint,
		Keywords:    []string{"aerodynamics", "paper"},
		License:     "cc-by-4.0",
		RelatedIdentifiers: []publish.RelatedIdentifier{
			{Identifier: "10.1234/primary", Relation: "isIdenticalTo"},
		},
	}
}

func TestFullFlow(t *testing.T) {
	f := newFake(t)
	c, err := New(f.srv.URL, StaticToken(secret.New(testToken)), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	ref, err := c.CreateDraft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ref.ID != "42" {
		t.Fatalf("draft id = %q", ref.ID)
	}
	content := "hello paper plane"
	if err := c.UploadFile(ctx, ref, "my paper.pdf", strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	if got := f.files["my paper.pdf"]; got != content {
		t.Fatalf("uploaded %q, want %q", got, content)
	}
	if err := c.SetMetadata(ctx, ref, sampleWork()); err != nil {
		t.Fatal(err)
	}

	md := f.metadata
	if md["upload_type"] != "publication" || md["publication_type"] != "preprint" {
		t.Errorf("type mapping: %v / %v", md["upload_type"], md["publication_type"])
	}
	if md["access_right"] != "open" || md["license"] != "cc-by-4.0" {
		t.Errorf("access/license: %v / %v", md["access_right"], md["license"])
	}
	if want := "<p>First &lt;paragraph&gt;.</p>\n<p>Second line one<br>line two</p>"; md["description"] != want {
		t.Errorf("description = %q, want %q", md["description"], want)
	}
	creators := md["creators"].([]any)
	if len(creators) != 2 || creators[0].(map[string]any)["affiliation"] != "Sorbonne" {
		t.Errorf("creators = %v", creators)
	}
	if _, has := creators[1].(map[string]any)["affiliation"]; has {
		t.Errorf("empty affiliation should be omitted: %v", creators[1])
	}
	rel := md["related_identifiers"].([]any)[0].(map[string]any)
	if rel["relation"] != "isIdenticalTo" || rel["identifier"] != "10.1234/primary" {
		t.Errorf("related identifiers = %v", rel)
	}

	d, err := c.GetDraft(ctx, "42")
	if err != nil {
		t.Fatal(err)
	}
	if d.Published || d.Title != "On paper planes" || d.ReservedDOI != "10.5072/zenodo.42" ||
		len(d.Files) != 1 || d.Files[0].Size != int64(len(content)) || d.TypeLabel != "Paper: preprint" {
		t.Errorf("draft = %+v", d)
	}
	if d.Description != "First <paragraph>.\n\nSecond line one\nline two" {
		t.Errorf("preview description = %q", d.Description)
	}

	rec, err := c.Publish(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if rec.DOI != "10.5072/zenodo.42" || rec.URL != f.srv.URL+"/records/42" {
		t.Errorf("record = %+v", rec)
	}
	d, _ = c.GetDraft(ctx, "42")
	if !d.Published || d.Record.DOI != rec.DOI {
		t.Errorf("after publish draft = %+v", d)
	}
}

func TestBadTokenIsUnauthorized(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.New("wrong")), nil)
	_, err := c.CreateDraft(context.Background())
	if !errors.Is(err, publish.ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
	if strings.Contains(err.Error(), "wrong") {
		t.Fatalf("error leaks the token: %v", err)
	}
}

func TestFieldErrorsAreParsed(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.New(testToken)), nil)
	err := c.SetMetadata(context.Background(), publish.DraftRef{ID: "42"}, publish.Work{})
	var aerr *publish.APIError
	if !errors.As(err, &aerr) || aerr.Status != 400 || len(aerr.FieldErrors) != 1 ||
		aerr.FieldErrors[0].Field != "metadata.title" || aerr.FieldErrors[0].Message != "Missing data for required field." {
		t.Fatalf("err = %#v", err)
	}
}

func TestTokenNotSentToForeignUploadHost(t *testing.T) {
	f := newFake(t)
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request reached foreign host with Authorization %q", r.Header.Get("Authorization"))
	}))
	defer foreign.Close()
	c, _ := New(f.srv.URL, StaticToken(secret.New(testToken)), nil)
	err := c.UploadFile(context.Background(), publish.DraftRef{ID: "42", UploadURL: foreign.URL + "/bucket"}, "a.txt", strings.NewReader("x"), 1)
	if err == nil {
		t.Fatal("expected an error for a foreign upload URL")
	}
}

func TestNonNumericDraftIDIsRejected(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.New(testToken)), nil)
	for _, id := range []string{"", "../../user", "42/actions/publish", "abc"} {
		if _, err := c.GetDraft(context.Background(), id); !errors.Is(err, publish.ErrNotFound) {
			t.Errorf("GetDraft(%q) err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestDiscard(t *testing.T) {
	f := newFake(t)
	c, _ := New(f.srv.URL, StaticToken(secret.New(testToken)), nil)
	if err := c.DiscardDraft(context.Background(), publish.DraftRef{ID: "42"}); err != nil || !f.deleted {
		t.Fatalf("err = %v, deleted = %v", err, f.deleted)
	}
}

func TestEveryWorkTypeIsMapped(t *testing.T) {
	for _, o := range publish.WorkTypes {
		if _, ok := typeMapping[publish.WorkType(o.Value)]; !ok {
			t.Errorf("work type %q has no Zenodo mapping", o.Value)
		}
	}
}
