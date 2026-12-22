package web

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
)

const (
	maxFieldBytes = 64 << 10 // per text field
	maxFormFields = 1000
	formOverhead  = 1 << 20 // room for the text fields on top of the file
)

// formValues is the upload form as the user typed it, used to redisplay it.
type formValues struct {
	Primary     string
	Title       string
	Authors     []publish.Author
	Description string
	Type        string
	Keywords    string
	License     string
}

func (f formValues) work() publish.Work {
	var kws []string
	for _, k := range strings.FieldsFunc(f.Keywords, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		kws = append(kws, k)
	}
	return publish.Work{
		Title:       f.Title,
		Authors:     f.Authors,
		Description: f.Description,
		Type:        publish.WorkType(f.Type),
		Keywords:    kws,
		License:     f.License,
	}.Normalize()
}

// spooledFile is an uploaded file written to a temp file as it arrived,
// so large files never sit in memory.
type spooledFile struct {
	Name string
	Size int64
	path string
}

func (s *spooledFile) Open() (*os.File, error) { return os.Open(s.path) }

func (s *spooledFile) Remove() {
	if s != nil && s.path != "" {
		os.Remove(s.path)
	}
}

// parseUpload reads a multipart upload form part by part. Text fields go to
// formValues; the file part is copied straight to a temp file in tmpDir.
// On error no temp file is left behind.
func parseUpload(w http.ResponseWriter, r *http.Request, maxFile int64, tmpDir string) (fv formValues, file *spooledFile, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFile+formOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		return fv, nil, &publish.ValidationError{Fields: map[string]string{"form": "The form was not sent as a file upload."}}
	}
	defer func() {
		if err != nil {
			file.Remove()
			file = nil
		}
	}()

	var names, affs []string
	fields := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fv, file, tooLargeOr(err)
		}
		if fields++; fields > maxFormFields {
			return fv, file, &publish.ValidationError{Fields: map[string]string{"form": "The form has too many fields."}}
		}

		if part.FormName() == "file" {
			if part.FileName() == "" { // no file chosen
				part.Close()
				continue
			}
			if file != nil {
				return fv, file, &publish.ValidationError{Fields: map[string]string{"file": "Upload one file at a time."}}
			}
			file, err = spool(part, maxFile, tmpDir)
			if err != nil {
				return fv, file, err
			}
			continue
		}

		b, err := io.ReadAll(io.LimitReader(part, maxFieldBytes+1))
		part.Close()
		if err != nil {
			return fv, file, tooLargeOr(err)
		}
		if len(b) > maxFieldBytes {
			return fv, file, &publish.ValidationError{Fields: map[string]string{part.FormName(): "This field is too long."}}
		}
		v := string(b)
		switch part.FormName() {
		case "primary":
			fv.Primary = v
		case "title":
			fv.Title = v
		case "description":
			fv.Description = v
		case "type":
			fv.Type = v
		case "keywords":
			fv.Keywords = v
		case "license":
			fv.License = v
		case "author_name":
			names = append(names, v)
		case "author_affiliation":
			affs = append(affs, v)
		}
	}

	for i, n := range names {
		a := publish.Author{Name: n}
		if i < len(affs) {
			a.Affiliation = affs[i]
		}
		fv.Authors = append(fv.Authors, a)
	}
	return fv, file, nil
}

func spool(part *multipart.Part, maxFile int64, tmpDir string) (*spooledFile, error) {
	defer part.Close()
	name := cleanFilename(part.FileName())
	if name == "" {
		return nil, &publish.ValidationError{Fields: map[string]string{"file": "The file name is not valid."}}
	}
	tmp, err := os.CreateTemp(tmpDir, "paperplane-upload-*")
	if err != nil {
		return nil, fmt.Errorf("saving upload: %w", err)
	}
	sf := &spooledFile{Name: name, path: tmp.Name()}
	n, err := io.Copy(tmp, io.LimitReader(part, maxFile+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		sf.Remove()
		return nil, tooLargeOr(err)
	}
	if n > maxFile {
		sf.Remove()
		return nil, publish.ErrFileTooLarge
	}
	sf.Size = n
	return sf, nil
}

func cleanFilename(s string) string {
	s = filepath.Base(strings.ReplaceAll(s, `\`, "/"))
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s))
	if s == "." || s == "/" || s == ".." || len(s) > 255 {
		return ""
	}
	return s
}

func tooLargeOr(err error) error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return publish.ErrFileTooLarge
	}
	return err
}
