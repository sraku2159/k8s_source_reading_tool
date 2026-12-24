package domain

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// SourceTag は、参照先のリポジトリのタグ1つ。
type SourceTag struct {
	Name string
	// Commit は、タグの指すコミット。
	Commit string
}

// ReleaseVersion は、正式リリースのバージョン（v1.38.0 なら 1、38、0）。
type ReleaseVersion struct {
	Major, Minor, Patch int
}

// Line は、パッチを除いたバージョン（例: 1.38）。
func (v ReleaseVersion) Line() string { return fmt.Sprintf("%d.%d", v.Major, v.Minor) }

// Compare は、バージョンを数で比べ、v が w より古ければ負、同じなら 0、新しければ正を返す。
func (v ReleaseVersion) Compare(w ReleaseVersion) int {
	return cmp.Or(cmp.Compare(v.Major, w.Major), cmp.Compare(v.Minor, w.Minor), cmp.Compare(v.Patch, w.Patch))
}

// Release は、正式リリースのタグと、そのバージョン。
type Release struct {
	Tag     SourceTag
	Version ReleaseVersion
}

// officialTag は、正式リリースのタグの形。後ろに何か付くもの（v1.38.0-rc.1）と、前に付くもの（api/v3.6.8）は当たらない。
var officialTag = regexp.MustCompile(`^v([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})$`)

// Releases は、tags のうち正式リリースのタグを、バージョンの新しいものから順に返す（docs/decisions/0039-release-list-and-default.md）。
// 出た日でなくバージョンの数で並べるので、古いマイナーバージョンのパッチがあとから出ても、先頭にはならない。
func Releases(tags []SourceTag) []Release {
	var out []Release
	for _, t := range tags {
		if v, ok := releaseVersionOf(t.Name); ok {
			out = append(out, Release{Tag: t, Version: v})
		}
	}
	slices.SortFunc(out, func(a, b Release) int { return b.Version.Compare(a.Version) })
	return out
}

func releaseVersionOf(tag string) (ReleaseVersion, bool) {
	m := officialTag.FindStringSubmatch(tag)
	if m == nil {
		return ReleaseVersion{}, false
	}
	var n [3]int
	for i := range n {
		// officialTag が桁の数を限っているので、誤りにならない。
		n[i], _ = strconv.Atoi(m[i+1])
	}
	return ReleaseVersion{Major: n[0], Minor: n[1], Patch: n[2]}, true
}
