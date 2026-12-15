package api

// Custom CSS for app tiles (per tile, and a dashboard-wide tile style that
// themes carry). It is checked here and stored in a canonical form, one
// rule per line, every selector starting with "&" (the tile). The browser
// replaces "&" with the tile's own selector, so a rule can only style that
// tile and its icon, name, description and status dot; it is applied only
// outside edit mode, so it can't hide the edit buttons.
//
// What is refused: @-rules (@import, @font-face, ...), every function but
// a fixed list of colour, gradient, maths and transform ones (so no url(),
// image-set() or anything else that loads a file or reaches the network),
// backslash escapes, "<", ">", "&" and braces inside values, unbalanced
// quotes or brackets, and the properties that would let a tile cover the
// page (position, z-index, top/right/bottom/left/inset).

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// MaxTileCSS is the longest custom CSS a tile (or the dashboard's tile
// style) can have.
const MaxTileCSS = 4000

var tileSelectors = map[string]bool{
	"&": true, "&:hover": true, "&:focus-visible": true, "&:active": true,
	"&::before": true, "&::after": true,
	"& .appicon": true, "& .name": true, "& .desc": true, "& .status": true,
	"&:hover .appicon": true, "&:hover .name": true, "&:hover .desc": true,
}

// TileSelectors lists the selectors custom CSS may use, for help texts.
const TileSelectors = "&, &:hover, &:focus-visible, &:active, &::before, &::after, & .appicon, & .name, & .desc, & .status, &:hover .appicon, &:hover .name, &:hover .desc"

var cssFuncs = map[string]bool{
	"rgb": true, "rgba": true, "hsl": true, "hsla": true, "hwb": true, "lab": true, "lch": true, "oklab": true, "oklch": true,
	"color-mix": true, "var": true, "calc": true, "min": true, "max": true, "clamp": true,
	"linear-gradient": true, "radial-gradient": true, "conic-gradient": true,
	"repeating-linear-gradient": true, "repeating-radial-gradient": true, "repeating-conic-gradient": true,
	"blur": true, "brightness": true, "contrast": true, "drop-shadow": true, "grayscale": true, "hue-rotate": true,
	"invert": true, "opacity": true, "saturate": true, "sepia": true,
	"translate": true, "translatex": true, "translatey": true, "scale": true, "scalex": true, "scaley": true,
	"rotate": true, "skew": true, "skewx": true, "skewy": true, "cubic-bezier": true, "steps": true,
}

var blockedProps = map[string]bool{
	"position": true, "z-index": true, "top": true, "right": true, "bottom": true, "left": true,
	"inset": true, "inset-block": true, "inset-inline": true, "inset-block-start": true, "inset-block-end": true,
	"inset-inline-start": true, "inset-inline-end": true, "behavior": true, "-moz-binding": true,
}

var (
	propRe     = regexp.MustCompile(`^(--[a-z0-9-]{1,40}|-?[a-z][a-z-]{0,40})$`)
	commentRe  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	spaceRe    = regexp.MustCompile(`\s+`)
	valueChars = regexp.MustCompile(`^[a-zA-Z0-9\s#%.,()+\-*/!_]*$`)
	funcRe     = regexp.MustCompile(`([a-zA-Z-]+)\(`)
)

// cleanTileCSS checks custom tile CSS and returns its canonical form.
// Declarations without a selector style the tile itself.
func cleanTileCSS(src string) (string, error) {
	src = strings.TrimSpace(commentRe.ReplaceAllString(src, " "))
	if src == "" {
		return "", nil
	}
	if len(src) > MaxTileCSS {
		return "", fmt.Errorf("the custom CSS is too long (at most %d characters)", MaxTileCSS)
	}
	if strings.Contains(src, "@") {
		return "", errors.New("custom CSS can't use @-rules such as @import or @media")
	}
	if strings.ContainsAny(src, `\<>`) {
		return "", errors.New(`custom CSS can't contain \, < or >`)
	}
	var out []string
	var own []string // declarations outside rules: they style the tile itself
	rest := src
	for strings.TrimSpace(rest) != "" {
		open := strings.Index(rest, "{")
		if open < 0 { // the end: declarations only
			own = append(own, rest)
			break
		}
		// "color: red; &:hover {": what comes before the last ; is for the tile
		if semi := lastSemi(rest[:open]); semi >= 0 {
			own = append(own, rest[:semi+1])
			rest = rest[semi+1:]
			continue
		}
		end := strings.Index(rest, "}")
		if end < open {
			return "", errors.New("a } without its {")
		}
		body := rest[open+1 : end]
		if strings.Contains(body, "{") {
			return "", errors.New("nested rules aren't allowed")
		}
		var sels []string
		for _, sel := range strings.Split(rest[:open], ",") {
			sel = spaceRe.ReplaceAllString(strings.TrimSpace(sel), " ")
			if !tileSelectors[sel] {
				return "", fmt.Errorf("selector %q isn't allowed: use %s", clip(sel, 40), TileSelectors)
			}
			sels = append(sels, sel)
		}
		decls, err := cleanDecls(body)
		if err != nil {
			return "", err
		}
		if decls != "" {
			out = append(out, strings.Join(sels, ", ")+" { "+decls+" }")
		}
		rest = rest[end+1:]
	}
	if len(own) > 0 {
		decls, err := cleanDecls(strings.Join(own, ";"))
		if err != nil {
			return "", err
		}
		if decls != "" {
			out = append([]string{"& { " + decls + " }"}, out...)
		}
	}
	return strings.Join(out, "\n"), nil
}

// lastSemi: the last ; outside quotes, or -1.
func lastSemi(s string) int {
	last := -1
	var q rune
	for i, c := range s {
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == ';':
			last = i
		}
	}
	return last
}

func cleanDecls(body string) (string, error) {
	var out []string
	for _, d := range splitDecls(body) {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		prop, val, ok := strings.Cut(d, ":")
		if !ok {
			return "", fmt.Errorf("%q needs a value (property: value)", clip(d, 40))
		}
		prop = strings.ToLower(strings.TrimSpace(prop))
		val = spaceRe.ReplaceAllString(strings.TrimSpace(val), " ")
		if !propRe.MatchString(prop) {
			return "", fmt.Errorf("%q isn't a CSS property", clip(prop, 40))
		}
		if blockedProps[prop] {
			return "", fmt.Errorf("%s isn't allowed: a tile can't move out of its place", prop)
		}
		if val == "" {
			return "", fmt.Errorf("%s needs a value", prop)
		}
		if err := checkValue(val); err != nil {
			return "", fmt.Errorf("%s: %w", prop, err)
		}
		out = append(out, prop+": "+val+";")
	}
	return strings.Join(out, " "), nil
}

// splitDecls splits at semicolons outside quotes.
func splitDecls(body string) []string {
	var out []string
	var q rune
	start := 0
	for i, c := range body {
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == ';':
			out = append(out, body[start:i])
			start = i + 1
		}
	}
	return append(out, body[start:])
}

// checkValue: quoted strings (any text but quotes, braces, & and line
// breaks) and outside them only plain characters and allowed functions.
func checkValue(v string) error {
	var plain strings.Builder
	depth := 0
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == '"' || c == '\'' {
			j := strings.IndexByte(v[i+1:], c)
			if j < 0 {
				return errors.New("a quote isn't closed")
			}
			if s := v[i+1 : i+1+j]; strings.ContainsAny(s, "{}&\n\r") {
				return errors.New("text in quotes can't contain {, } or &")
			}
			plain.WriteString(" '' ")
			i += j + 1
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth < 0 {
				return errors.New("a ) without its (")
			}
		}
		plain.WriteByte(c)
	}
	if depth != 0 {
		return errors.New("a ( isn't closed")
	}
	p := strings.ReplaceAll(plain.String(), "''", "")
	for _, m := range funcRe.FindAllStringSubmatch(p, -1) {
		if !cssFuncs[strings.ToLower(m[1])] {
			return fmt.Errorf("%s() isn't allowed (no url(), image() or other files)", m[1])
		}
	}
	if !valueChars.MatchString(p) {
		return errors.New("only plain values, colours, gradients and maths are allowed")
	}
	if strings.Contains(p, "(") && funcRe.FindStringIndex(p) == nil {
		return errors.New("brackets only after a function name")
	}
	return nil
}
