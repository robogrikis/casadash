package releases

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Version is a release tag read as numbers: "v1.2.3", "release-10.9",
// "2024.10.01", "1.4.0-rc.2". Tags without a number don't parse.
type Version struct {
	Nums   []int
	Suffix string // what follows the numbers, without the separator
	Pre    bool   // the suffix names a pre-release (alpha, beta, rc, ...)
}

var preWords = []string{"alpha", "beta", "rc", "pre", "preview", "dev", "nightly", "snapshot", "canary", "next", "test", "unstable", "insiders", "edge", "a", "b"}

// ParseVersion reads a tag. A short prefix without digits ("v", "release-",
// "jellyfin-") is skipped.
func ParseVersion(tag string) (Version, bool) {
	s := strings.TrimSpace(tag)
	i := strings.IndexFunc(s, unicode.IsDigit)
	if i < 0 || i > 24 {
		return Version{}, false
	}
	s = s[i:]
	var v Version
	for {
		j := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j == 0 || j > 18 {
			break
		}
		n, _ := strconv.Atoi(s[:j])
		v.Nums = append(v.Nums, n)
		s = s[j:]
		if len(s) > 1 && s[0] == '.' && s[1] >= '0' && s[1] <= '9' {
			s = s[1:]
			continue
		}
		break
	}
	if len(v.Nums) == 0 {
		return Version{}, false
	}
	if k := strings.IndexByte(s, '+'); k >= 0 { // build metadata doesn't order
		s = s[:k]
	}
	v.Suffix = strings.ToLower(strings.TrimLeft(s, "-._~"))
	v.Pre = isPre(v.Suffix)
	return v, true
}

// isPre: the suffix starts with a pre-release word ("rc1", "beta.2", "-alpha").
func isPre(suffix string) bool {
	head := suffix
	for k, r := range suffix {
		if !unicode.IsLetter(r) {
			head = suffix[:k]
			break
		}
	}
	for _, w := range preWords {
		if head == w {
			return true
		}
	}
	return false
}

// Compare orders two versions: numbers first (missing parts count as 0),
// then a plain release above one with a pre-release suffix, a pre-release
// above one with another suffix ("1.2.3" > "1.2.3-rc1" and "1.2.3-alpine"
// sorts below "1.2.3"), then the suffixes in natural order.
func Compare(a, b Version) int {
	for i := 0; i < max(len(a.Nums), len(b.Nums)); i++ {
		x, y := at(a.Nums, i), at(b.Nums, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	return naturalCompare(a.Suffix, b.Suffix)
}

func rank(v Version) int {
	switch {
	case v.Suffix == "":
		return 2
	case v.Pre:
		return 1
	}
	return 0
}

func at(n []int, i int) int {
	if i < len(n) {
		return n[i]
	}
	return 0
}

// Newer reports whether tag a is a newer version than tag b. ok is false
// when either doesn't parse.
func Newer(a, b string) (newer, ok bool) {
	va, oka := ParseVersion(a)
	vb, okb := ParseVersion(b)
	if !oka || !okb {
		return false, false
	}
	return Compare(va, vb) > 0, true
}

// naturalCompare compares strings with runs of digits as numbers.
func naturalCompare(a, b string) int {
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			x, _ := strconv.Atoi(a[:min(da, 18)])
			y, _ := strconv.Atoi(b[:min(db, 18)])
			if x != y {
				if x < y {
					return -1
				}
				return 1
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			if a[0] < b[0] {
				return -1
			}
			return 1
		}
		a, b = a[1:], b[1:]
	}
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return -1
	}
	return 1
}

func digits(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

// plainTag: just a version number, like "1.2.3" or "v10.9" (container
// registries list many variants of each version: "-alpine", "-ls45", ...).
var plainTag = regexp.MustCompile(`^[vV]?\d+(\.\d+)*$`)

// pick chooses the release a project shows: its filter and pre-release
// choice applied, then the highest version if every candidate parses,
// else the most recent. Registry tags prefer plain version numbers.
func pick(list []Release, p Project) *Release {
	var re *regexp.Regexp
	if p.Filter != "" {
		re, _ = regexp.Compile(p.Filter) // checked when saved
	}
	var cands []Release
	for _, r := range list {
		if re != nil && !re.MatchString(r.Version) {
			continue
		}
		if r.Pre && !p.Pre {
			continue
		}
		cands = append(cands, r)
	}
	if re == nil && registry(p.Provider) {
		var plain []Release
		for _, r := range cands {
			if plainTag.MatchString(r.Version) {
				plain = append(plain, r)
			}
		}
		if len(plain) > 0 {
			cands = plain
		}
	}
	if len(cands) == 0 {
		return nil
	}
	allParse := true
	vs := make([]Version, len(cands))
	for i, r := range cands {
		v, ok := ParseVersion(r.Version)
		if !ok {
			allParse = false
		}
		vs[i] = v
	}
	best := 0
	for i := 1; i < len(cands); i++ {
		if allParse {
			if Compare(vs[i], vs[best]) > 0 {
				best = i
			}
		} else if cands[i].Published.After(cands[best].Published) {
			best = i
		}
	}
	r := cands[best]
	return &r
}

func registry(provider string) bool { return provider == Docker || provider == GHCR }

// tagIsPre: a registry tag (no pre-release flag of its own) that names one.
func tagIsPre(tag string) bool {
	v, ok := ParseVersion(tag)
	return ok && v.Pre
}
