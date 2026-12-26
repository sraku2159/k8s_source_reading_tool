package domain_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの表で読む形のテストは internal/adapter/sourceversion にある。ここでは、表の形の確かめだけを見る。

func TestKubeVersionRulesValidate(t *testing.T) {
	version := regexp.MustCompile(`^v(.*)$`)
	valid := domain.KubeVersionRule{Name: "a", Reader: domain.KubeVersionFileText, Path: "version.txt", Pattern: version}
	with := func(change func(*domain.KubeVersionRule)) domain.KubeVersionRules {
		r := valid
		change(&r)
		return domain.KubeVersionRules{r}
	}
	for _, tc := range []struct {
		name  string
		rules domain.KubeVersionRules
		want  string // 空なら正しい。
	}{
		{"valid", domain.KubeVersionRules{valid}, ""},
		{"names in the root", with(func(r *domain.KubeVersionRule) { r.Reader, r.Path = domain.KubeVersionFileNames, "" }), ""},
		{"empty", nil, "no rule"},
		{"no name", with(func(r *domain.KubeVersionRule) { r.Name = "" }), "no name"},
		{"unknown reader", with(func(r *domain.KubeVersionRule) { r.Reader = "shell" }), "unknown reader"},
		{"text without a path", with(func(r *domain.KubeVersionRule) { r.Path = "" }), "not inside"},
		{"outside the source", with(func(r *domain.KubeVersionRule) { r.Path = "../version.txt" }), "not inside"},
		{"no pattern", with(func(r *domain.KubeVersionRule) { r.Pattern = nil }), "one group"},
		{"two groups", with(func(r *domain.KubeVersionRule) { r.Pattern = regexp.MustCompile(`(1)\.(2)`) }), "one group"},
		{"duplicate name", domain.KubeVersionRules{valid, valid}, "duplicate"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkInvalid(t, tc.rules.Validate(), tc.want) })
	}
}

func TestGoVersionFilesValidate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files domain.GoVersionFiles
		want  string // 空なら正しい。
	}{
		{"valid", domain.GoVersionFiles{{Path: ".go-version", Format: domain.GoVersionPlain}, {Path: "go.mod", Format: domain.GoVersionGoMod}}, ""},
		{"empty", nil, "no file"},
		{"absolute path", domain.GoVersionFiles{{Path: "/etc/passwd", Format: domain.GoVersionPlain}}, "not a file inside"},
		{"outside the source", domain.GoVersionFiles{{Path: "a/../../b", Format: domain.GoVersionPlain}}, "not a file inside"},
		{"the source itself", domain.GoVersionFiles{{Path: ".", Format: domain.GoVersionPlain}}, "not a file inside"},
		{"unknown format", domain.GoVersionFiles{{Path: "VERSION", Format: "shell"}}, "unknown format"},
		{"duplicate path", domain.GoVersionFiles{{Path: "go.mod", Format: domain.GoVersionGoMod}, {Path: "go.mod", Format: domain.GoVersionPlain}}, "duplicate"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkInvalid(t, tc.files.Validate(), tc.want) })
	}
}

func TestGoVersionRulesValidate(t *testing.T) {
	files := domain.GoVersionFiles{{Path: "go.mod", Format: domain.GoVersionGoMod}}
	valid := domain.GoReplacement{Before: "1.8.5", Use: "1.8.7", Reason: "no arm64 release"}
	with := func(edit func(*domain.GoReplacement)) domain.GoVersionRules {
		r := valid
		edit(&r)
		return domain.GoVersionRules{Files: files, Replacements: []domain.GoReplacement{valid, r}}
	}
	for _, tc := range []struct {
		name  string
		rules domain.GoVersionRules
		want  string // 空なら正しい。
	}{
		{"no replacement", domain.GoVersionRules{Files: files}, ""},
		{"replacement", with(func(*domain.GoReplacement) {}), ""},
		{"use is the same as before", with(func(r *domain.GoReplacement) { r.Use = "1.8.5" }), ""},
		{"no file", domain.GoVersionRules{Replacements: []domain.GoReplacement{valid}}, "no file"},
		{"before is not a version", with(func(r *domain.GoReplacement) { r.Before = "latest" }), "before"},
		{"use is an option", with(func(r *domain.GoReplacement) { r.Use = "--help" }), "use"},
		{"use is older than before", with(func(r *domain.GoReplacement) { r.Use = "1.8.4" }), "older than before"},
		{"no reason", with(func(r *domain.GoReplacement) { r.Reason = " " }), "no reason"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkInvalid(t, tc.rules.Validate(), tc.want) })
	}
}

// 決まりは書いた順に見て、最初に当たるものだけを使う。
func TestGoVersionRulesReadUsesTheFirstReplacement(t *testing.T) {
	rules := domain.GoVersionRules{
		Files: domain.GoVersionFiles{{Path: ".go-version", Format: domain.GoVersionPlain}},
		Replacements: []domain.GoReplacement{
			{Before: "1.5", Use: "1.5.4", Reason: "first"},
			{Before: "1.8.5", Use: "1.8.7", Reason: "second"},
		},
	}
	for declared, want := range map[string]domain.GoChoice{
		"1.4.3":  {Version: "1.5.4", Declared: "1.4.3", Reason: "first"},
		"1.5":    {Version: "1.8.7", Declared: "1.5", Reason: "second"},
		"1.26.2": {Version: "1.26.2", Declared: "1.26.2"},
	} {
		got, err := rules.Read(func(string) ([]byte, error) { return []byte(declared), nil })
		if err != nil || got != want {
			t.Errorf("Go %s: Read = %+v, %v, want %+v", declared, got, err, want)
		}
	}
}

// checkInvalid は、err が want を含む ErrInvalidArgument であることを確かめる。want が空なら、エラーがないことを確かめる。
func checkInvalid(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Errorf("Validate = %v, want nil", err)
		}
		return
	}
	if !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), want) {
		t.Errorf("Validate = %v, want ErrInvalidArgument with %q", err, want)
	}
}
