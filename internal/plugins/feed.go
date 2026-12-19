package plugins

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// parseFeed turns RSS 2.0, RSS 1.0 (RDF) or Atom into the shape plugins see:
// {"feed": {"title","link"}, "items": [{"title","link","published","summary","image"}]}.
// image is only set when the item has one (see itemImage); it may still be
// relative to the feed's address, and the engine checks it (safeLink).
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
			link := strings.TrimSpace(firstNonEmpty(it.Link, it.GUID))
			m := map[string]any{
				"title":     clean(it.Title),
				"link":      link,
				"published": strings.TrimSpace(firstNonEmpty(it.PubDate, it.Date)),
				"summary":   summary(firstNonEmpty(it.Description, it.Content)),
			}
			if img := it.image(link); img != "" {
				m["image"] = img
			}
			items = append(items, m)
		}
	case "feed":
		feed["title"] = clean(doc.Title)
		feed["link"] = atomHref(doc.Links)
		for _, e := range doc.Entries {
			link := atomHref(e.Links)
			m := map[string]any{
				"title":     clean(e.Title),
				"link":      link,
				"published": strings.TrimSpace(firstNonEmpty(e.Published, e.Updated)),
				"summary":   summary(firstNonEmpty(e.Summary, e.Content)),
			}
			if img := e.image(link); img != "" {
				m["image"] = img
			}
			items = append(items, m)
		}
	default:
		return nil, errors.New("not an RSS or Atom feed")
	}
	if items == nil {
		items = []any{}
	}
	return map[string]any{"feed": feed, "items": items}, nil
}

const mediaNS = "http://search.yahoo.com/mrss/"

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Date        string `xml:"http://purl.org/dc/elements/1.1/ date"`
	Description string `xml:"description"`
	// content:encoded, the full article many feeds add
	Content    string      `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	Enclosures []enclosure `xml:"enclosure"`
	media
}

// media holds Media RSS elements, directly in the item or in a media:group.
type media struct {
	Thumbs   []mediaRef `xml:"http://search.yahoo.com/mrss/ thumbnail"`
	Contents []mediaRef `xml:"http://search.yahoo.com/mrss/ content"`
	Group    struct {
		Thumbs   []mediaRef `xml:"http://search.yahoo.com/mrss/ thumbnail"`
		Contents []mediaRef `xml:"http://search.yahoo.com/mrss/ content"`
	} `xml:"http://search.yahoo.com/mrss/ group"`
}

type enclosure struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

type mediaRef struct {
	URL    string `xml:"url,attr"`
	Medium string `xml:"medium,attr"`
	Type   string `xml:"type,attr"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type atomEntry struct {
	Title     string     `xml:"title"`
	Links     []atomLink `xml:"link"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`
	Summary   string     `xml:"summary"`
	Content   string     `xml:"content"`
	media
}

// image picks an RSS item's picture, in this order: an image enclosure,
// media:thumbnail, media:content with medium="image" (or an image type),
// then the first <img src> in the content or description.
func (it rssItem) image(link string) string {
	for _, e := range it.Enclosures {
		if isImageType(e.Type) && strings.TrimSpace(e.URL) != "" {
			return resolveImage(e.URL, link)
		}
	}
	if s := it.media.image(); s != "" {
		return resolveImage(s, link)
	}
	return firstImg(firstNonEmpty(it.Content, it.Description), link)
}

// image picks an Atom entry's picture: media:thumbnail, media:content, a
// link rel="enclosure" with an image type, then the first <img src>.
func (e atomEntry) image(link string) string {
	if s := e.media.image(); s != "" {
		return resolveImage(s, link)
	}
	for _, l := range e.Links {
		if l.Rel == "enclosure" && isImageType(l.Type) && strings.TrimSpace(l.Href) != "" {
			return resolveImage(l.Href, link)
		}
	}
	return firstImg(firstNonEmpty(e.Content, e.Summary), link)
}

func (m media) image() string {
	for _, list := range [][]mediaRef{m.Thumbs, m.Group.Thumbs} {
		for _, t := range list {
			if s := strings.TrimSpace(t.URL); s != "" {
				return s
			}
		}
	}
	for _, list := range [][]mediaRef{m.Contents, m.Group.Contents} {
		for _, c := range list {
			if s := strings.TrimSpace(c.URL); s != "" && (strings.EqualFold(c.Medium, "image") || (c.Medium == "" && isImageType(c.Type))) {
				return s
			}
		}
	}
	return ""
}

func isImageType(t string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(t)), "image/")
}

// imgRe finds the first <img ... src="..."> in HTML (feeds send it escaped,
// the XML decoder has already turned it back into HTML).
var (
	imgRe   = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	srcRe   = regexp.MustCompile(`(?is)\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	pixelRe = regexp.MustCompile(`(?is)\s(?:width|height)\s*=\s*["']?[01](?:px)?["'\s/>]`)
)

// firstImg returns the first usable <img src> in HTML, resolved against
// link. Tracking pixels (width or height 0 or 1) and data:, javascript:
// addresses are skipped. At most 20 tags are looked at.
func firstImg(html, link string) string {
	for _, tag := range imgRe.FindAllString(html, 20) {
		if pixelRe.MatchString(tag) {
			continue
		}
		m := srcRe.FindStringSubmatch(tag)
		if m == nil {
			continue
		}
		if s := resolveImage(xmlUnescape(firstNonEmpty(m[1], m[2], m[3])), link); s != "" {
			return s
		}
	}
	return ""
}

var htmlAttrUnescape = strings.NewReplacer("&amp;", "&", "&#38;", "&", "&quot;", `"`, "&#39;", "'", "&lt;", "<", "&gt;", ">")

func xmlUnescape(s string) string { return htmlAttrUnescape.Replace(s) }

// resolveImage makes a relative picture address absolute against the item's
// link; one that stays relative is resolved against the feed's address later.
// Anything but http(s) (javascript:, data:, file:) is dropped.
func resolveImage(s, link string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 2000 {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if u.IsAbs() || u.Host != "" {
		if u.Scheme == "" { // protocol-relative: //cdn.example.com/a.jpg
			if b, err := url.Parse(link); err == nil && (b.Scheme == "http" || b.Scheme == "https") {
				u.Scheme = b.Scheme
			} else {
				u.Scheme = "https"
			}
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return ""
		}
		return u.String()
	}
	if b, err := url.Parse(strings.TrimSpace(link)); err == nil && (b.Scheme == "http" || b.Scheme == "https") && b.Host != "" {
		return b.ResolveReference(u).String()
	}
	return u.String() // relative: the engine resolves it against the feed URL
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
