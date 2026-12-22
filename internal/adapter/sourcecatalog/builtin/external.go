package builtin

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// externalHosts は、外の定義のソースを取り出してよいホスト。使う人が画面で指定する参照先には、この制限をかけない。
var externalHosts = []string{"github.com"}

// Kind は、ソースの定義を外から足す・置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）。
func Kind() definitions.Kind[domain.SourceDefinition] {
	return definitions.Kind[domain.SourceDefinition]{
		Name:    "sources",
		Builtin: Sources,
		Parse:   Load,
		ID:      func(d domain.SourceDefinition) string { return string(d.Name) },
		Validate: func(defs []domain.SourceDefinition) error {
			_, err := domain.SourceOrder(defs)
			return err
		},
		External: checkExternal,
	}
}

// checkExternal は、外の定義のソース d が、git に渡してよい取得元と参照先だけを持つことを確かめる。
func checkExternal(d domain.SourceDefinition) error {
	if f := d.Follow; f != nil {
		return checkLocation(f.Location)
	}
	if d.Default == (domain.SourceSpec{}) {
		return nil
	}
	if ref := d.Default.Ref; ref == "" || strings.HasPrefix(ref, "-") {
		return fmt.Errorf("default.ref %q must name a branch, a tag or a commit: %w", ref, domain.ErrInvalidArgument)
	}
	return checkLocation(d.Default.Location)
}

// checkLocation は、取得元 location が、externalHosts のホストの https の URL であることを確かめる。git は、ローカルの
// パスや ext:: のような、コマンドを動かす取得元も受け付けるため。
func checkLocation(location string) error {
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "https" || !slices.Contains(externalHosts, u.Host) || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("location %q must be an https URL of a repository on %s: %w", location, strings.Join(externalHosts, ", "), domain.ErrInvalidArgument)
	}
	return nil
}
