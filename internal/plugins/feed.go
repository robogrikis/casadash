package plugins

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// parseFeed turns RSS 2.0, RSS 1.0 (RDF) or Atom into the shape plugins see:
// {"feed": {"title","link"}, "items": [{"title","link","published","summary"}]}.
func parseFeed(b []byte) (map[string]any, error) {
	var doc struct {
		XMLName xml.Name
		// RSS 2.0
		Channel struct {
			Title string    `xml:"title"`
			Link  string    `xml:"link"`
			Items []rssItem `xml:"item"`
		} `xml:"channel"`
		// RSS 1.0 (RDF): items are siblings of channel
		RDFItems []rssItem `xml:"item"`
		// Atom
		Title   string      `xml:"title"`
		Links   []atomLink  `xml:"link"`
		Entries []atomEntry `xml:"entry"`
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.CharsetReader = charsetReader
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if err := dec.Decode(&doc); err != nil {
		return nil, errors.New("not a valid RSS or Atom feed: " + err.Error())
	}
	var items []any
	feed := map[string]any{}
	switch strings.ToLower(doc.XMLName.Local) {
	case "rss", "rdf":
		feed["title"] = clean(doc.Channel.Title)
		feed["link"] = strings.TrimSpace(doc.Channel.Link)
		src := doc.Channel.Items
		if len(src) == 0 {
			src = doc.RDFItems
		}
		for _, it := range src {
			items = append(items, map[string]any{
				"title":     clean(it.Title),
				"link":      strings.TrimSpace(firstNonEmpty(it.Link, it.GUID)),
				"published": strings.TrimSpace(firstNonEmpty(it.PubDate, it.Date)),
				"summary":   summary(it.Description),
			})
		}
	case "feed":
		feed["title"] = clean(doc.Title)
		feed["link"] = atomHref(doc.Links)
		for _, e := range doc.Entries {
			items = append(items, map[string]any{
				"title":     clean(e.Title),
				"link":      atomHref(e.Links),
				"published": strings.TrimSpace(firstNonEmpty(e.Published, e.Updated)),
				"summary":   summary(firstNonEmpty(e.Summary, e.Content)),
			})
		}
	default:
		return nil, errors.New("not an RSS or Atom feed")
	}
	if items == nil {
		items = []any{}
	}
	return map[string]any{"feed": feed, "items": items}, nil
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Date        string `xml:"http://purl.org/dc/elements/1.1/ date"`
	Description string `xml:"description"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

type atomEntry struct {
	Title     string     `xml:"title"`
	Links     []atomLink `xml:"link"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`
	Summary   string     `xml:"summary"`
	Content   string     `xml:"content"`
}

func atomHref(ls []atomLink) string {
	for _, l := range ls {
		if l.Rel == "" || l.Rel == "alternate" {
			return strings.TrimSpace(l.Href)
		}
	}
	if len(ls) > 0 {
		return strings.TrimSpace(ls[0].Href)
	}
	return ""
}

var tagStrip = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ")

// clean collapses whitespace; summary also strips HTML tags and shortens.
func clean(s string) string {
	return strings.Join(strings.Fields(tagStrip.Replace(s)), " ")
}

func summary(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
			b.WriteByte(' ')
		case !in:
			b.WriteRune(r)
		}
	}
	out := clean(b.String())
	if r := []rune(out); len(r) > 280 {
		out = string(r[:279]) + "…"
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// charsetReader supports UTF-8 and Latin-1 (ISO-8859-1 / Windows-1252 subset),
// which covers nearly all feeds without pulling in a charset library.
func charsetReader(label string, r io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "utf-8", "utf8", "us-ascii", "ascii", "":
		return r, nil
	case "iso-8859-1", "latin1", "latin-1", "iso8859-1", "windows-1252", "cp1252":
		b, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		var out bytes.Buffer
		for _, c := range b {
			out.WriteRune(rune(c))
		}
		return &out, nil
	}
	return nil, fmt.Errorf("unsupported feed encoding %q", label)
}
