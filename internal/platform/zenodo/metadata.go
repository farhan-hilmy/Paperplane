package zenodo

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"

	"github.com/farhan-hilmy/Paperplane/internal/publish"
)

// metadata is the "metadata" object of Zenodo's deposition API.
// https://developers.zenodo.org/#representation
type metadata struct {
	UploadType         string              `json:"upload_type"`
	PublicationType    string              `json:"publication_type,omitempty"`
	Title              string              `json:"title"`
	Creators           []creator           `json:"creators"`
	Description        string              `json:"description"`
	AccessRight        string              `json:"access_right"`
	License            string              `json:"license,omitempty"`
	Keywords           []string            `json:"keywords,omitempty"`
	RelatedIdentifiers []relatedIdentifier `json:"related_identifiers,omitempty"`
}

type creator struct {
	Name        string `json:"name"`
	Affiliation string `json:"affiliation,omitempty"`
}

type relatedIdentifier struct {
	Identifier string `json:"identifier"`
	Relation   string `json:"relation"`
}

// typeMapping maps neutral work types to Zenodo's upload_type and, for
// publications, publication_type.
var typeMapping = map[publish.WorkType][2]string{
	publish.TypePreprint:        {"publication", "preprint"},
	publish.TypeArticle:         {"publication", "article"},
	publish.TypeConferencePaper: {"publication", "conferencepaper"},
	publish.TypeReport:          {"publication", "report"},
	publish.TypeThesis:          {"publication", "thesis"},
	publish.TypePoster:          {"poster", ""},
	publish.TypePresentation:    {"presentation", ""},
	publish.TypeDataset:         {"dataset", ""},
	publish.TypeSoftware:        {"software", ""},
	publish.TypeOther:           {"other", ""},
}

// toMetadata converts the form's Work into Zenodo metadata. The work must
// already be validated.
func toMetadata(w publish.Work) metadata {
	t, ok := typeMapping[w.Type]
	if !ok {
		t = [2]string{"other", ""}
	}
	m := metadata{
		UploadType:      t[0],
		PublicationType: t[1],
		Title:           w.Title,
		Description:     textToHTML(w.Description),
		AccessRight:     "open",
		License:         w.License,
		Keywords:        w.Keywords,
	}
	for _, a := range w.Authors {
		m.Creators = append(m.Creators, creator{Name: a.Name, Affiliation: a.Affiliation})
	}
	for _, r := range w.RelatedIdentifiers {
		m.RelatedIdentifiers = append(m.RelatedIdentifiers, relatedIdentifier(r))
	}
	return m
}

// textToHTML turns plain text into the HTML Zenodo expects in description:
// blank lines separate paragraphs, single newlines become <br>.
func textToHTML(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var out []string
	for p := range strings.SplitSeq(s, "\n\n") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, "<p>"+strings.ReplaceAll(html.EscapeString(p), "\n", "<br>")+"</p>")
	}
	return strings.Join(out, "\n")
}

var (
	reBreak = regexp.MustCompile(`(?i)<br\s*/?>|</p>`)
	reTag   = regexp.MustCompile(`<[^>]*>`)
)

// htmlToText reverses textToHTML well enough for a preview. The result is
// shown escaped, never as HTML.
func htmlToText(s string) string {
	s = reBreak.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s))
}

// licenseID reads Zenodo's license field, which is a string on write but
// may come back as a string or an {"id": ...} object.
func licenseID(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return o.ID
	}
	return ""
}

func typeLabel(uploadType, publicationType string) string {
	for wt, t := range typeMapping {
		if t[0] == uploadType && t[1] == publicationType {
			return publish.WorkTypeLabel(wt)
		}
	}
	if publicationType != "" {
		return uploadType + " / " + publicationType
	}
	return uploadType
}
