package plugins

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bundled "github.com/robogrikis/casadash/plugins"
)

const rssHead = `<?xml version="1.0"?><rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><title>Pics</title><link>https://news.example/</link>`

func firstImage(t *testing.T, feed string) (string, bool) {
	t.Helper()
	f, err := parseFeed([]byte(feed))
	if err != nil {
		t.Fatal(err)
	}
	items := f["items"].([]any)
	if len(items) == 0 {
		t.Fatal("no items")
	}
	img, ok := items[0].(map[string]any)["image"].(string)
	return img, ok
}

func rssItemXML(inner string) string {
	return rssHead + `<item><title>A</title><link>https://news.example/a/1</link>` + inner + `</item></channel></rss>`
}

func TestFeedImageSources(t *testing.T) {
	cases := []struct {
		name, feed, want string
	}{
		{"enclosure", rssItemXML(`<enclosure url="https://img.example/e.jpg" type="image/jpeg" length="1"/><media:thumbnail url="https://img.example/t.jpg"/>`), "https://img.example/e.jpg"},
		{"audio enclosure skipped", rssItemXML(`<enclosure url="https://img.example/a.mp3" type="audio/mpeg"/><media:thumbnail url="https://img.example/t.jpg"/>`), "https://img.example/t.jpg"},
		{"media:thumbnail before media:content", rssItemXML(`<media:content url="https://img.example/c.jpg" medium="image"/><media:thumbnail url="https://img.example/t.jpg"/>`), "https://img.example/t.jpg"},
		{"media:content image", rssItemXML(`<media:content url="https://img.example/v.mp4" medium="video"/><media:content url="https://img.example/c.jpg" medium="image"/>`), "https://img.example/c.jpg"},
		{"media:content by type", rssItemXML(`<media:content url="https://img.example/c.png" type="image/png"/>`), "https://img.example/c.png"},
		{"media:group", rssItemXML(`<media:group><media:thumbnail url="https://img.example/g.jpg"/></media:group>`), "https://img.example/g.jpg"},
		{"img in description", rssItemXML(`<description>&lt;p&gt;&lt;img width="1" height="1" src="https://track.example/px.gif"&gt;&lt;img alt="x" src="https://img.example/d.jpg?a=1&amp;amp;b=2"&gt; text&lt;/p&gt;</description>`), "https://img.example/d.jpg?a=1&b=2"},
		{"img in content:encoded", rssItemXML(`<description>short</description><content:encoded><![CDATA[<p><img src='https://img.example/ce.webp'></p>]]></content:encoded>`), "https://img.example/ce.webp"},
		{"relative to item link", rssItemXML(`<enclosure url="/pics/r.jpg" type="image/jpeg"/>`), "https://news.example/pics/r.jpg"},
		{"protocol-relative", rssItemXML(`<media:thumbnail url="//cdn.example/p.jpg"/>`), "https://cdn.example/p.jpg"},
		{"atom enclosure link", `<feed xmlns="http://www.w3.org/2005/Atom"><title>T</title><entry><title>E</title><link href="https://git.example/e"/><link rel="enclosure" type="image/png" href="https://img.example/atom.png"/></entry></feed>`, "https://img.example/atom.png"},
		{"atom media (YouTube style)", `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/"><title>T</title><entry><title>E</title><link rel="alternate" href="https://video.example/w"/><media:group><media:thumbnail url="https://img.example/yt.jpg" width="480"/></media:group></entry></feed>`, "https://img.example/yt.jpg"},
		{"atom img in content", `<feed xmlns="http://www.w3.org/2005/Atom"><title>T</title><entry><title>E</title><link href="https://blog.example/post/1"/><content type="html">&lt;img src="../img/c.png"&gt;</content></entry></feed>`, "https://blog.example/img/c.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := firstImage(t, tc.feed)
			if got != tc.want {
				t.Errorf("image = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFeedImageRejected(t *testing.T) {
	for _, inner := range []string{
		`<enclosure url="javascript:alert(1)" type="image/png"/>`,
		`<media:thumbnail url="data:image/png;base64,iVBORw0KGgo="/>`,
		`<media:thumbnail url="file:///etc/passwd"/>`,
		`<description>&lt;img src="javascript:alert(1)"&gt;&lt;img src="data:image/gif;base64,R0lGOD"&gt;</description>`,
		`<description>&lt;img src="https://track.example/px.gif" width="1" height="1"&gt;</description>`,
		`<description>No pictures here</description>`,
	} {
		if img, ok := firstImage(t, rssItemXML(inner)); ok {
			t.Errorf("%s: image %q kept", inner, img)
		}
	}
}

// Feeds without pictures come out exactly as before: no image key.
func TestFeedWithoutImagesUnchanged(t *testing.T) {
	for _, feed := range []string{rss, atom, rdf} {
		f, err := parseFeed([]byte(feed))
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range f["items"].([]any) {
			im := it.(map[string]any)
			if _, ok := im["image"]; ok {
				t.Errorf("image added: %v", im)
			}
			if len(im) != 4 {
				t.Errorf("keys changed: %v", im)
			}
		}
	}
}

func rssPlugin(t *testing.T) *Manifest {
	pkgs, err := LoadCatalog(bundled.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Manifest.ID == "rss" {
			return p.Manifest
		}
	}
	t.Fatal("no rss plugin")
	return nil
}

func TestRunRSSCards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(rssHead + `
<item><title>With picture</title><link>/a</link><pubDate>Mon, 07 Dec 2026 12:00:00 +0000</pubDate>
  <description>&lt;p&gt;Some &lt;b&gt;bold&lt;/b&gt; text&lt;/p&gt;</description>
  <enclosure url="pics/1.jpg" type="image/jpeg"/></item>
<item><title>Without</title><link>https://news.example/b</link><pubDate>Mon, 07 Dec 2026 11:00:00 +0000</pubDate></item>
<item><title>Bad picture</title><guid>x</guid><media:thumbnail url="javascript:alert(1)"/></item>
</channel></rss>`))
	}))
	defer srv.Close()
	m := rssPlugin(t)
	s, err := m.CleanSettings(map[string]any{"url": srv.URL + "/feed/rss.xml", "layout": "cards", "lines": 2, "newTab": false})
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine().Run(context.Background(), m, s)
	if err != nil {
		t.Fatal(err)
	}
	if res.Layout != "cards" || res.Lines != 2 || !res.SameTab {
		t.Errorf("layout %q lines %d sameTab %v", res.Layout, res.Lines, res.SameTab)
	}
	// "pics/1.jpg" with item link "/a" (relative too) resolves against the feed URL
	if res.Items[0].Image != srv.URL+"/feed/pics/1.jpg" || res.Items[0].Text != "Some bold text" {
		t.Errorf("item 0: %+v", res.Items[0])
	}
	if res.Items[1].Image != "" || res.Items[2].Image != "" {
		t.Errorf("unexpected pictures: %q %q", res.Items[1].Image, res.Items[2].Image)
	}
	if res.Items[0].Source != "" {
		t.Errorf("single feed got a source: %q", res.Items[0].Source)
	}

	// an old widget's settings (only url and count): plain list, new tab
	s, _ = m.CleanSettings(map[string]any{"url": srv.URL + "/feed/rss.xml"})
	delete(s, "layout")
	delete(s, "lines")
	delete(s, "newTab")
	res, err = engine().Run(context.Background(), m, s)
	if err != nil || res.Layout != "" || res.Lines != 0 || res.SameTab {
		t.Errorf("old settings: %+v %v", res, err)
	}
}

func TestRunMergedFeeds(t *testing.T) {
	feed := func(title string, items ...string) string {
		return `<?xml version="1.0"?><rss version="2.0"><channel><title>` + title + `</title><link>https://` + strings.ToLower(title) + `.example/</link>` + strings.Join(items, "") + `</channel></rss>`
	}
	item := func(t, date, img string) string {
		s := `<item><title>` + t + `</title><link>/` + t + `</link>`
		if date != "" {
			s += `<pubDate>` + date + `</pubDate>`
		}
		if img != "" {
			s += `<enclosure type="image/png" url="` + img + `"/>`
		}
		return s + `</item>`
	}
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(feed("Alpha", item("a1", "Tue, 08 Dec 2026 10:00:00 +0000", "/i/a1.png"), item("a2", "Mon, 07 Dec 2026 10:00:00 +0000", ""))))
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			http.Error(w, "nope", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(feed("Beta", item("b1", "Tue, 08 Dec 2026 11:00:00 +0000", "img/b1.png"), item("b0", "", ""))))
	}))
	defer b.Close()
	m := rssPlugin(t)
	s, err := m.CleanSettings(map[string]any{"url": a.URL + "/rss", "more": b.URL + "/rss\n" + b.URL + "/broken\n", "count": 10})
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine().Run(context.Background(), m, s)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range res.Items {
		got = append(got, it.Title+"@"+it.Source)
	}
	if strings.Join(got, ",") != "b1@Beta,a1@Alpha,a2@Alpha,b0@Beta" {
		t.Errorf("order: %v", got)
	}
	if res.Items[0].Link != b.URL+"/b1" || res.Items[0].Image != b.URL+"/img/b1.png" || res.Items[1].Image != a.URL+"/i/a1.png" {
		t.Errorf("links not resolved per feed: %+v / %+v", res.Items[0], res.Items[1])
	}
	if res.Title != "Alpha · Beta" || res.Link != "" {
		t.Errorf("title %q link %q", res.Title, res.Link)
	}
	if !strings.Contains(res.Warning, "1 of 3 feeds failed") {
		t.Errorf("warning: %q", res.Warning)
	}

	// a host nobody typed can't sneak in through the template: only the
	// urls setting's hosts are allowed, and only http(s)
	if _, err := m.CleanSettings(map[string]any{"url": a.URL, "more": "javascript:alert(1)"}); err == nil {
		t.Error("javascript: accepted in more feeds")
	}
	if _, err := m.CleanSettings(map[string]any{"url": a.URL, "more": "https://user:pw@feeds.example/rss"}); err == nil {
		t.Error("credentials accepted in more feeds")
	}
	many := strings.Repeat("https://feeds.example/x\n", 1)
	for i := 0; i < MaxURLs; i++ {
		many += "https://feeds.example/" + string(rune('a'+i)) + "\n"
	}
	if _, err := m.CleanSettings(map[string]any{"url": a.URL, "more": many}); err == nil {
		t.Error("more than MaxURLs accepted")
	}

	// all fail: an error
	s, _ = m.CleanSettings(map[string]any{"url": b.URL + "/broken", "more": b.URL + "/broken2"})
	b.Close()
	if _, err := engine().Run(context.Background(), m, s); err == nil {
		t.Error("no error when every feed failed")
	}
}

func TestListLayoutValidation(t *testing.T) {
	base := `{"api":1,"id":"t","name":"T","version":"1.0.0","fetch":{"url":"https://x.example/","format":"json"%s},"widget":{"type":"list","items":"","layout":%q,"item":{"title":"{{t}}"}}}`
	for layout, ok := range map[string]bool{"cards": true, "compact": true, "list": true, "{{layout}}": true, "grid": false} {
		_, err := Parse([]byte(sprintf(base, "", layout)))
		if (err == nil) != ok {
			t.Errorf("layout %q: err %v", layout, err)
		}
	}
	if _, err := Parse([]byte(sprintf(base, `,"more":"{{x}}"`, "list"))); err == nil || !strings.Contains(err.Error(), "only for feeds") {
		t.Errorf("more on a JSON fetch: %v", err)
	}
}

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }
