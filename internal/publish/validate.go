package publish

import (
	"strings"
	"unicode/utf8"
)

const (
	maxTitle       = 500
	maxDescription = 50_000
	maxAuthors     = 200
	maxKeywords    = 50
)

// Normalize trims whitespace and drops empty author rows and keywords.
func (w Work) Normalize() Work {
	w.Title = strings.TrimSpace(w.Title)
	w.Description = strings.TrimSpace(w.Description)
	w.License = strings.TrimSpace(w.License)
	w.Type = WorkType(strings.TrimSpace(string(w.Type)))

	authors := w.Authors[:0:0]
	for _, a := range w.Authors {
		a.Name = strings.TrimSpace(a.Name)
		a.Affiliation = strings.TrimSpace(a.Affiliation)
		if a.Name != "" || a.Affiliation != "" {
			authors = append(authors, a)
		}
	}
	w.Authors = authors

	seen := map[string]bool{}
	kws := w.Keywords[:0:0]
	for _, k := range w.Keywords {
		k = strings.TrimSpace(k)
		if k != "" && !seen[strings.ToLower(k)] {
			seen[strings.ToLower(k)] = true
			kws = append(kws, k)
		}
	}
	w.Keywords = kws
	return w
}

// Validate checks the fields every platform needs. Field keys match the
// upload form's input names. It returns nil or a *ValidationError.
func (w Work) Validate() error {
	f := map[string]string{}
	switch {
	case w.Title == "":
		f["title"] = "Enter a title."
	case utf8.RuneCountInString(w.Title) > maxTitle:
		f["title"] = "The title is too long."
	}
	switch {
	case len(w.Authors) == 0:
		f["authors"] = "Add at least one author."
	case len(w.Authors) > maxAuthors:
		f["authors"] = "Too many authors."
	default:
		for _, a := range w.Authors {
			if a.Name == "" {
				f["authors"] = "Every author needs a name."
				break
			}
		}
	}
	switch {
	case w.Description == "":
		f["description"] = "Enter a description."
	case utf8.RuneCountInString(w.Description) > maxDescription:
		f["description"] = "The description is too long."
	}
	if !validOption(WorkTypes, string(w.Type)) {
		f["type"] = "Choose an upload type."
	}
	if !validOption(Licenses, w.License) {
		f["license"] = "Choose a license."
	}
	if len(w.Keywords) > maxKeywords {
		f["keywords"] = "Too many keywords."
	}
	if len(f) > 0 {
		return &ValidationError{Fields: f}
	}
	return nil
}
