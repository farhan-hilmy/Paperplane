package web

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
)

type fakePublisher struct {
	uploadErr error
	created   int
	discarded bool
	file      string
	filename  string
	work      publish.Work
	published bool
}

func (f *fakePublisher) ID() string      { return "fake" }
func (f *fakePublisher) Name() string    { return "Fake Repo" }
func (f *fakePublisher) MintsDOI() bool  { return true }
func (f *fakePublisher) IsSandbox() bool { return true }
func (f *fakePublisher) CreateDraft(context.Context) (publish.DraftRef, error) {
	f.created++
	return publish.DraftRef{ID: "7"}, nil
}
func (f *fakePublisher) UploadFile(_ context.Context, _ publish.DraftRef, name string, r io.Reader, size int64) error {
	if f.uploadErr != nil {
		return f.uploadErr
	}
	b, _ := io.ReadAll(r)
	if int64(len(b)) != size {
		return errors.New("size mismatch")
	}
	f.file, f.filename = string(b), name
	return nil
}
func (f *fakePublisher) SetMetadata(_ context.Context, _ publish.DraftRef, w publish.Work) error {
	f.work = w
	return nil
}
func (f *fakePublisher) GetDraft(_ context.Context, id string) (publish.Draft, error) {
	if id != "7" {
		return publish.Draft{}, publish.ErrNotFound
	}
	d := publish.Draft{Ref: publish.DraftRef{ID: "7"}, Title: f.work.Title, Authors: f.work.Authors,
		Files: []publish.File{{Name: f.filename, Size: int64(len(f.file))}}, Published: f.published}
	if f.published {
		d.Record = publish.Record{ID: "7", DOI: "10.5072/fake.7", URL: "https://fake.example/records/7"}
	}
	return d, nil
}
func (f *fakePublisher) Publish(context.Context, publish.DraftRef) (publish.Record, error) {
	f.published = true
	return publish.Record{ID: "7", DOI: "10.5072/fake.7"}, nil
}
func (f *fakePublisher) DiscardDraft(context.Context, publish.DraftRef) error {
	f.discarded = true
	return nil
}

func newTestServer(t *testing.T, p *fakePublisher) (http.Handler, string) {
	t.Helper()
	tmp := t.TempDir()
	s, err := New(Config{Publishers: []publish.Publisher{p}, MaxFileBytes: 1024, TempDir: tmp})
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler(), tmp
}

func uploadRequest(t *testing.T, fields map[string][]string, filename, content string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range fields {
		for _, v := range vs {
			mw.WriteField(k, v)
		}
	}
	if filename != "" {
		fw, _ := mw.CreateFormFile("file", filename)
		fw.Write([]byte(content))
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/uploads", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func validFields() map[string][]string {
	return map[string][]string{
		"primary":            {"fake"},
		"title":              {"  A title  "},
		"author_name":        {"Curie, Marie", "", "Doe, Jane"},
		"author_affiliation": {"Sorbonne", "", ""},
		"description":        {"Desc"},
		"type":               {"dataset"},
		"license":            {"cc0-1.0"},
		"keywords":           {"a, b, A,,c"},
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("temp files left behind: %d", len(entries))
	}
}

func TestUploadCreatesDraft(t *testing.T) {
	p := &fakePublisher{}
	h, tmp := newTestServer(t, p)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, validFields(), `C:\Users\me\paper.pdf`, "PDFDATA"))

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/p/fake/drafts/7" {
		t.Fatalf("status %d, location %q, body %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	if p.file != "PDFDATA" || p.filename != "paper.pdf" {
		t.Errorf("uploaded %q as %q", p.file, p.filename)
	}
	w := p.work
	if w.Title != "A title" || len(w.Authors) != 2 || w.Authors[1].Name != "Doe, Jane" || w.Authors[0].Affiliation != "Sorbonne" {
		t.Errorf("work = %+v", w)
	}
	if strings.Join(w.Keywords, "|") != "a|b|c" || w.Type != publish.TypeDataset || w.License != "cc0-1.0" {
		t.Errorf("keywords/type/license = %v %v %v", w.Keywords, w.Type, w.License)
	}
	assertNoTempFiles(t, tmp)
}

func TestValidationErrorKeepsValuesAndCreatesNothing(t *testing.T) {
	p := &fakePublisher{}
	h, tmp := newTestServer(t, p)
	f := validFields()
	f["title"] = []string{" "}
	f["description"] = []string{"keep <me>"}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, f, "", ""))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Enter a title.", "Choose a file to upload.", "keep &lt;me&gt;", `value="Curie, Marie"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if p.created != 0 {
		t.Error("a draft was created despite invalid input")
	}
	assertNoTempFiles(t, tmp)
}

func TestFileTooLarge(t *testing.T) {
	p := &fakePublisher{}
	h, tmp := newTestServer(t, p)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, validFields(), "big.bin", strings.Repeat("x", 2000)))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "larger than the 1.0 KB limit") {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	if p.created != 0 {
		t.Error("a draft was created for a too-large file")
	}
	assertNoTempFiles(t, tmp)
}

func TestFailedUploadDiscardsDraftAndExplains(t *testing.T) {
	p := &fakePublisher{uploadErr: &publish.APIError{Platform: "Fake", Op: "upload file", Status: 403}}
	h, tmp := newTestServer(t, p)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(t, validFields(), "a.txt", "x"))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "rejected the access token") {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	if !p.discarded {
		t.Error("the half-made draft was not discarded")
	}
	assertNoTempFiles(t, tmp)
}

func TestPublishNeedsConfirmation(t *testing.T) {
	p := &fakePublisher{}
	h, _ := newTestServer(t, p)
	h.ServeHTTP(httptest.NewRecorder(), uploadRequest(t, validFields(), "a.txt", "x"))

	post := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/p/fake/drafts/7/publish", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(url.Values{}); rec.Code != http.StatusUnprocessableEntity || p.published {
		t.Fatalf("unconfirmed publish: status %d, published %v", rec.Code, p.published)
	}
	if rec := post(url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther || !p.published {
		t.Fatalf("confirmed publish: status %d, published %v", rec.Code, p.published)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/p/fake/drafts/7", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "10.5072/fake.7") || !strings.Contains(body, "https://fake.example/records/7") {
		t.Fatalf("result page: status %d body %s", rec.Code, body)
	}
}

func TestUnknownDraftAndPlatform(t *testing.T) {
	h, _ := newTestServer(t, &fakePublisher{})
	for _, path := range []string{"/p/fake/drafts/999", "/p/nope/drafts/7"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", path, rec.Code)
		}
	}
}

func TestCrossSitePostIsRejected(t *testing.T) {
	p := &fakePublisher{}
	h, _ := newTestServer(t, p)
	req := httptest.NewRequest("POST", "/p/fake/drafts/7/publish", strings.NewReader("confirm=yes"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || p.published {
		t.Fatalf("status %d, published %v", rec.Code, p.published)
	}
}

func TestIndexRenders(t *testing.T) {
	h, _ := newTestServer(t, &fakePublisher{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Fake Repo") || !strings.Contains(rec.Body.String(), "Sandbox") {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
}
