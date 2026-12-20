package plugins

import (
	"fmt"
	"slices"
)

// Connections: the address and secrets of a service (a Pi-hole, a Sonarr,
// a GitHub token) kept once and shared by every widget that talks to it.
// A plugin names the settings that make up its connection; widgets then hold
// only the rest (what to show) and point at a connection.

// ConnectionSpec is the optional "connection" section of a manifest. Kind
// groups plugins that talk to the same service ("pihole"), so their widgets
// can share one connection; Keys are the settings that belong to it: at most
// one url setting (the address CasaDash calls), the secret settings, and
// plain options of the service such as "accept a self-signed certificate".
// Keys left out: the url setting, every secret setting and an "insecure"
// switch.
//
// CasaDash 0.19 and older refuse manifests with unknown fields, so a plugin
// that adds this section should also say it needs CasaDash 0.20.
type ConnectionSpec struct {
	Kind string   `json:"kind"`
	Keys []string `json:"keys,omitempty"`
}

func (c *ConnectionSpec) validate(m *Manifest) []string {
	var errs []string
	if !idRe.MatchString(c.Kind) {
		errs = append(errs, "connection.kind must be lowercase letters, digits and '-' (max 40)")
	}
	urls := 0
	seen := map[string]bool{}
	for _, k := range c.Keys {
		f, ok := m.field(k)
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("connection.keys: %q is not a setting", k))
		case seen[k]:
			errs = append(errs, fmt.Sprintf("connection.keys: %q is listed twice", k))
		case f.Type == "url":
			urls++
		case f.Type == "secret", f.Type == "text", f.Type == "bool", f.Type == "select", f.Type == "number":
		default:
			errs = append(errs, fmt.Sprintf("connection.keys: %q is a %s setting; a connection holds url, secret, text, bool, select and number settings", k, f.Type))
		}
		seen[k] = true
	}
	if urls > 1 {
		errs = append(errs, "connection.keys: at most one url setting (the address CasaDash calls)")
	}
	if len(c.Keys) == 0 && m.connDefaultKeys() == nil {
		errs = append(errs, "connection: the plugin has no url or secret setting; list the connection's settings in keys")
	}
	return errs
}

func (m *Manifest) field(key string) (Field, bool) {
	for _, f := range m.Settings {
		if f.Key == key {
			return f, true
		}
	}
	return Field{}, false
}

// connDefaultKeys: the first url setting, every secret setting and a bool
// setting called "insecure".
func (m *Manifest) connDefaultKeys() []string {
	var keys []string
	hasURL := false
	for _, f := range m.Settings {
		switch {
		case f.Type == "url" && !hasURL:
			hasURL = true
			keys = append(keys, f.Key)
		case f.Type == "secret":
			keys = append(keys, f.Key)
		case f.Type == "bool" && f.Key == "insecure":
			keys = append(keys, f.Key)
		}
	}
	if len(keys) == 0 || (len(keys) == 1 && keys[0] == "insecure") {
		return nil
	}
	return keys
}

// kindAliases put plugins that talk to the same service under one kind
// without a manifest change: the GitHub releases plugin and CasaDash's own
// Releases widget both use a GitHub token.
var kindAliases = map[string]string{
	"github-releases": "github",
	"releases":        "github",
}

// Conn describes how a plugin's settings split into its connection and the
// widget's own part.
type Conn struct {
	Kind    string
	URL     string   // the url setting's key ("" if the connection has no address)
	Secrets []string // secret setting keys
	Values  []string // other settings that belong to the connection
}

// Keys returns every setting key that belongs to the connection.
func (c *Conn) Keys() []string {
	var out []string
	if c.URL != "" {
		out = append(out, c.URL)
	}
	out = append(out, c.Secrets...)
	return append(out, c.Values...)
}

// Has reports whether a setting belongs to the connection.
func (c *Conn) Has(key string) bool {
	return c != nil && (key == c.URL || slices.Contains(c.Secrets, key) || slices.Contains(c.Values, key))
}

// ConnSpec returns how the plugin's widgets use connections, or nil when
// they don't: plugins with a connection section, and plugins that have a
// secret setting (an API key or password worth keeping once). Plugins with
// only an address, like a news feed, keep it in each widget.
func (m *Manifest) ConnSpec() *Conn {
	var kind string
	var keys []string
	switch {
	case m.Connection != nil:
		kind, keys = m.Connection.Kind, m.Connection.Keys
		if len(keys) == 0 {
			keys = m.connDefaultKeys()
		}
	default:
		hasSecret := false
		for _, f := range m.Settings {
			hasSecret = hasSecret || f.Type == "secret"
		}
		if !hasSecret {
			return nil
		}
		kind, keys = m.ID, m.connDefaultKeys()
		if a, ok := kindAliases[m.ID]; ok {
			kind = a
		}
	}
	if len(keys) == 0 {
		return nil
	}
	c := &Conn{Kind: kind}
	for _, k := range keys {
		f, ok := m.field(k)
		switch {
		case !ok:
		case f.Type == "url" && c.URL == "":
			c.URL = k
		case f.Type == "secret":
			c.Secrets = append(c.Secrets, k)
		default:
			c.Values = append(c.Values, k)
		}
	}
	return c
}

// ConnFields returns the manifest's settings that belong to the connection,
// in manifest order (for the connection editor).
func (m *Manifest) ConnFields() []Field {
	c := m.ConnSpec()
	var out []Field
	for _, f := range m.Settings {
		if c.Has(f.Key) {
			out = append(out, f)
		}
	}
	return out
}
