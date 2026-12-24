package domain_test

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 正式リリースだけを、バージョンの数で新しいものから並べる。古いマイナーバージョンのパッチ（v1.36.10）は、あとから出ても先頭に
// ならず、文字の順（v1.9.0 が v1.10.0 よりあと）にもならない。
func TestReleases(t *testing.T) {
	var tags []domain.SourceTag
	for _, name := range []string{
		"v1.36.10", "v1.36.9", "v1.38.0-rc.1", "v1.38.0", "v1.39.0-alpha.0", "v1.9.0", "v1.10.0", "v0.2", "v0.13.1-dev",
		"api/v3.6.8", "v1.37.0-beta.2", "v1.38", "1.40.0", "v1.40.0.1", "release-1.41", "v99999999999999999999.0.0",
	} {
		tags = append(tags, domain.SourceTag{Name: name, Commit: "commit of " + name})
	}
	var got, lines []string
	for _, r := range domain.Releases(tags) {
		got, lines = append(got, r.Tag.Name), append(lines, r.Version.Line())
		if want := "commit of " + r.Tag.Name; r.Tag.Commit != want {
			t.Errorf("commit of %s = %q, want %q", r.Tag.Name, r.Tag.Commit, want)
		}
	}
	if want := []string{"v1.38.0", "v1.36.10", "v1.36.9", "v1.10.0", "v1.9.0"}; !slices.Equal(got, want) {
		t.Errorf("releases = %v, want %v", got, want)
	}
	if want := []string{"1.38", "1.36", "1.36", "1.10", "1.9"}; !slices.Equal(lines, want) {
		t.Errorf("lines = %v, want %v", lines, want)
	}
}

func TestCheckedVersionsCovers(t *testing.T) {
	checked := domain.CheckedVersions{Oldest: domain.KubeVersion{Major: 1, Minor: 6}, Newest: domain.KubeVersion{Major: 1, Minor: 38}}
	for v, want := range map[domain.ReleaseVersion]bool{
		{Major: 1, Minor: 5, Patch: 9}: false, {Major: 1, Minor: 6}: true, {Major: 1, Minor: 38, Patch: 4}: true,
		{Major: 1, Minor: 39}: false, {Major: 2, Minor: 7}: false,
	} {
		if got := checked.Covers(v); got != want {
			t.Errorf("Covers(%+v) = %v, want %v", v, got, want)
		}
	}
	if !(domain.CheckedVersions{}).Covers(domain.ReleaseVersion{Major: 9}) {
		t.Error("a range that is not set does not cover v9.0.0, want every version covered")
	}
}

func TestSourceDefinitionWithLatest(t *testing.T) {
	releases := domain.Releases([]domain.SourceTag{{Name: "v1.36.10"}, {Name: "v1.38.0"}})
	for _, tt := range []struct {
		name     string
		latest   bool
		ref      string
		releases []domain.Release
		want     string
	}{
		{"the latest release", true, "v1.36.0", releases, "v1.38.0"},
		{"not checked yet", true, "v1.36.0", nil, "v1.36.0"},
		{"the list is older than the definition", true, "v1.39.0", releases, "v1.39.0"},
		{"a fixed reference", false, "v1.36.0", releases, "v1.36.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := domain.SourceDefinition{Default: domain.SourceSpec{Location: "k8s", Ref: tt.ref}, LatestRelease: tt.latest}
			if got := d.WithLatest(tt.releases).Default; got != (domain.SourceSpec{Location: "k8s", Ref: tt.want}) {
				t.Errorf("Default = %+v, want %s", got, tt.want)
			}
		})
	}
}
