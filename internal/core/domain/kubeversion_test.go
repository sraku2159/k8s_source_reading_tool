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

// checkInvalid は、err が want を含む ErrInvalidArgument であることを確かめる。want が空なら、誤りがないことを確かめる。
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
