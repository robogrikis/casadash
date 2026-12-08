package plugins

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var tmplRe = regexp.MustCompile(`\{\{\s*([^{}|]+?)\s*(?:\|\s*([a-z]+)\s*)?\}\}`)

// render fills {{path}} / {{path | filter}} placeholders from data.
// esc, if set, is applied to every substituted value (e.g. for URLs).
func render(tmpl string, data any, now time.Time, esc func(string) string) string {
	return tmplRe.ReplaceAllStringFunc(tmpl, func(m string) string {
		sm := tmplRe.FindStringSubmatch(m)
		v := filter(lookup(data, sm[1]), sm[2], now)
		if esc != nil {
			v = esc(v)
		}
		return v
	})
}

// lookup resolves a dot path ("a.b.0.c") in decoded JSON.
func lookup(data any, path string) any {
	cur := data
	for _, p := range strings.Split(strings.TrimSpace(path), ".") {
		if p == "" {
			continue
		}
		switch c := cur.(type) {
		case map[string]any:
			cur = c[p]
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(c) {
				return nil
			}
			cur = c[i]
		default:
			return nil
		}
	}
	return cur
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case map[string]any, []any:
		return ""
	}
	return fmt.Sprint(v)
}

func filter(v any, name string, now time.Time) string {
	switch name {
	case "":
		return str(v)
	case "lower":
		return strings.ToLower(str(v))
	case "upper":
		return strings.ToUpper(str(v))
	case "json": // inside a JSON string in an action body
		b, _ := json.Marshal(str(v))
		return string(b[1 : len(b)-1])
	case "query": // a value in a URL query
		return url.QueryEscape(str(v))
	case "trimslash": // base URLs: "http://host:port/" + "/api" without "//"
		return strings.TrimRight(str(v), "/")
	case "number":
		f, err := toFloat(v)
		if err != nil {
			return str(v)
		}
		return groupThousands(f)
	case "percent":
		f, err := toFloat(v)
		if err != nil {
			return str(v)
		}
		return strconv.FormatFloat(f, 'f', 1, 64) + "%"
	case "bytes":
		f, err := toFloat(v)
		if err != nil {
			return str(v)
		}
		return humanBytes(f)
	case "date":
		if t, ok := parseTime(v); ok {
			return t.Format("2006-01-02")
		}
		return str(v)
	case "ago":
		if t, ok := parseTime(v); ok {
			return ago(now.Sub(t))
		}
		return str(v)
	}
	return str(v)
}

func groupThousands(f float64) string {
	neg := f < 0
	s := strconv.FormatFloat(math.Abs(f), 'f', -1, 64)
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if frac != "" {
		if len(frac) > 2 {
			frac = frac[:2]
		}
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

func humanBytes(f float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return strconv.FormatFloat(f, 'f', 0, 64) + " B"
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + " " + units[i]
}

var timeLayouts = []string{
	time.RFC3339Nano, time.RFC3339, time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02",
}

func parseTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case float64:
		if x > 1e12 { // milliseconds
			return time.UnixMilli(int64(x)), true
		}
		if x > 0 {
			return time.Unix(int64(x), 0), true
		}
	case string:
		s := strings.TrimSpace(x)
		for _, l := range timeLayouts {
			if t, err := time.Parse(l, s); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

func ago(d time.Duration) string {
	switch {
	case d < 0:
		return "just now"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 730*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/24/30))
	}
	return fmt.Sprintf("%dy ago", int(d.Hours()/24/365))
}
