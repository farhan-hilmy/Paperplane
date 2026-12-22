// Package publish defines the platform-neutral model of a research work and
// the Publisher interface every repository (Zenodo, OSF, Figshare, ...) implements.
//
// Adding a platform means writing a package that implements Publisher and
// registering it in cmd/paperplane. Nothing else needs to change.
package publish

import (
	"context"
	"io"
)

// Publisher is one research repository.
//
// The intended flow is CreateDraft, UploadFile (once per file), SetMetadata,
// then GetDraft to preview, and Publish only after the user confirms.
// Publish is permanent on every supported platform.
type Publisher interface {
	// ID is the short, URL-safe platform key, e.g. "zenodo".
	ID() string
	// Name is the display name, e.g. "Zenodo (sandbox)".
	Name() string
	// MintsDOI reports whether this platform can be the primary repository.
	MintsDOI() bool

	CreateDraft(ctx context.Context) (DraftRef, error)
	// UploadFile streams r to the draft. size is the exact byte count.
	UploadFile(ctx context.Context, d DraftRef, filename string, r io.Reader, size int64) error
	SetMetadata(ctx context.Context, d DraftRef, w Work) error
	GetDraft(ctx context.Context, id string) (Draft, error)
	Publish(ctx context.Context, d DraftRef) (Record, error)
	// DiscardDraft deletes an unpublished draft.
	DiscardDraft(ctx context.Context, d DraftRef) error
}

// DraftRef identifies a draft on one platform.
type DraftRef struct {
	ID string
	// UploadURL is a platform-specific upload target (e.g. Zenodo's bucket URL).
	// It may be empty; implementations fall back to looking it up.
	UploadURL string
}

// Work is what the user fills in on the form, independent of any platform.
type Work struct {
	Title       string
	Authors     []Author
	Description string // plain text
	Type        WorkType
	Keywords    []string
	License     string // a License ID from Licenses

	// RelatedIdentifiers link this upload to the record on the primary
	// repository when it is published to a secondary one, so only the
	// primary mints the DOI that people cite.
	RelatedIdentifiers []RelatedIdentifier
}

type Author struct {
	Name        string // "Family, Given" is preferred by most repositories
	Affiliation string
}

type RelatedIdentifier struct {
	Identifier string // e.g. a DOI such as 10.5281/zenodo.123
	Relation   string // DataCite relation, e.g. "isIdenticalTo"
}

// Draft is what the platform currently holds for a draft or published record.
type Draft struct {
	Ref         DraftRef
	Title       string
	Authors     []Author
	Description string
	TypeLabel   string
	Keywords    []string
	License     string
	Files       []File
	ReservedDOI string // DOI reserved for the draft, if the platform does that
	EditURL     string // the draft's page on the platform

	Published bool
	Record    Record // set when Published
}

type File struct {
	Name string
	Size int64
}

// Record is a published work.
type Record struct {
	ID  string
	DOI string
	URL string // landing page of the published record
}

// WorkType is the platform-neutral kind of work. Each platform maps it to its
// own vocabulary.
type WorkType string

const (
	TypePreprint        WorkType = "preprint"
	TypeArticle         WorkType = "article"
	TypeConferencePaper WorkType = "conference-paper"
	TypeReport          WorkType = "report"
	TypeThesis          WorkType = "thesis"
	TypePoster          WorkType = "poster"
	TypePresentation    WorkType = "presentation"
	TypeDataset         WorkType = "dataset"
	TypeSoftware        WorkType = "software"
	TypeOther           WorkType = "other"
)

type Option struct {
	Value string
	Label string
}

// WorkTypes lists the choices shown on the upload form, in order.
var WorkTypes = []Option{
	{string(TypePreprint), "Paper: preprint"},
	{string(TypeArticle), "Paper: journal article"},
	{string(TypeConferencePaper), "Paper: conference paper"},
	{string(TypeReport), "Report"},
	{string(TypeThesis), "Thesis"},
	{string(TypePoster), "Poster"},
	{string(TypePresentation), "Presentation"},
	{string(TypeDataset), "Dataset"},
	{string(TypeSoftware), "Software"},
	{string(TypeOther), "Other"},
}

// Licenses lists the licenses offered on the form. IDs are lowercase SPDX
// identifiers, which Zenodo also uses.
var Licenses = []Option{
	{"cc-by-4.0", "Creative Commons Attribution 4.0 (CC BY 4.0)"},
	{"cc-by-sa-4.0", "Creative Commons Attribution-ShareAlike 4.0 (CC BY-SA 4.0)"},
	{"cc0-1.0", "Creative Commons Zero 1.0 (public domain)"},
	{"mit", "MIT License"},
	{"apache-2.0", "Apache License 2.0"},
}

func validOption(opts []Option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

func labelOf(opts []Option, v string) string {
	for _, o := range opts {
		if o.Value == v {
			return o.Label
		}
	}
	return v
}

// WorkTypeLabel returns the display label for a work type.
func WorkTypeLabel(t WorkType) string { return labelOf(WorkTypes, string(t)) }

// LicenseLabel returns the display label for a license ID.
func LicenseLabel(id string) string { return labelOf(Licenses, id) }
