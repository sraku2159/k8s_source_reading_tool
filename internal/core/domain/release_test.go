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
