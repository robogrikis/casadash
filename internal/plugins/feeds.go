package plugins

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// runFeeds runs a feed plugin with fetch.more: the main feed and up to
// MaxURLs more, fetched at the same time, their items merged and sorted by
// date (newest first). Each item gets "source", its feed's title. Feeds
// that fail are named in the result's warning; only if all fail is it an
// error.
func (e *Engine) runFeeds(ctx context.Context, m *Manifest, settings map[string]any, main *url.URL, more []string, allowed map[string]bool, now time.Time) (*Result, error) {
	targets := []*url.URL{main}
	var warn []string
	seen := map[string]bool{main.String(): true}
	for _, raw := range more {
		if len(targets) > MaxURLs {
			warn = append(warn, fmt.Sprintf("only %d feeds are read", MaxURLs+1))
			break
		}
		u, err := checkTarget(raw, allowed)
		if err != nil {
			warn = append(warn, err.Error())
			continue
		}
		if !seen[u.String()] {
			seen[u.String()] = true
			targets = append(targets, u)
		}
	}
	type out struct {
		feed map[string]any
		err  error
	}
	results := make([]out, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, final, err := e.fetchOne(ctx, m, settings, t, allowed, now)
			if err == nil {
				var f map[string]any
				if f, err = parseFeed(body); err == nil {
					results[i] = out{feed: absolute(f, final)}
					return
				}
				err = fmt.Errorf("%s: %w", t.Host, err)
			}
			results[i] = out{err: err}
		}()
	}
	wg.Wait()

	var items []any
	var titles []string
	var link string
	var firstErr error
	ok := 0
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			warn = append(warn, r.err.Error())
			continue
		}
		ok++
		feed, _ := r.feed["feed"].(map[string]any)
		title, _ := feed["title"].(string)
		if title != "" {
			titles = append(titles, title)
		}
		if link == "" {
			link, _ = feed["link"].(string)
		}
		list, _ := r.feed["items"].([]any)
		for _, it := range list {
			if im, isMap := it.(map[string]any); isMap {
				im["source"] = title
				items = append(items, im)
			}
		}
	}
	if ok == 0 {
		return nil, firstErr
	}
	sortByDate(items)
	feed := map[string]any{"title": strings.Join(titles, " · ")}
	if ok == 1 {
		feed["link"] = link
	}
	if items == nil {
		items = []any{}
	}
	data := map[string]any{"feed": feed, "items": items}
	res := renderWidget(m, settings, data, main, now)
	if len(warn) > 0 {
		res.Warning = clip(fmt.Sprintf("%d of %d feeds failed: %s", len(targets)-ok, len(targets), strings.Join(warn, "; ")), 300)
		if len(targets)-ok == 0 {
			res.Warning = clip(strings.Join(warn, "; "), 300)
		}
	}
	return res, nil
}

// absolute resolves each item's link and image against the address the
// feed came from, so merged items from different feeds keep working.
func absolute(f map[string]any, base *url.URL) map[string]any {
	list, _ := f["items"].([]any)
	for _, it := range list {
		im, ok := it.(map[string]any)
		if !ok {
			continue
		}
		for _, k := range []string{"link", "image"} {
			if s, ok := im[k].(string); ok && s != "" {
				if l := safeLink(s, base); l != "" {
					im[k] = l
				} else {
					delete(im, k)
				}
			}
		}
	}
	if feed, ok := f["feed"].(map[string]any); ok {
		if s, ok := feed["link"].(string); ok {
			feed["link"] = safeLink(s, base)
		}
	}
	return f
}

// sortByDate orders feed items newest first; items without a readable date
// go last, in their feed order.
func sortByDate(items []any) {
	at := func(it any) (time.Time, bool) {
		im, _ := it.(map[string]any)
		return parseTime(im["published"])
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, aok := at(items[i])
		b, bok := at(items[j])
		if aok != bok {
			return aok
		}
		return aok && a.After(b)
	})
}
