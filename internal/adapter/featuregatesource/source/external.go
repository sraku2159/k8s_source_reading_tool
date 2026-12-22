package source

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"

// Kind は、feature gate の置き場所を外から足す・置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。足した置き場所は、組み込みのあとに試す。
func Kind() definitions.Kind[Layout] {
	return definitions.Kind[Layout]{
		Name:    "featuregates",
		Builtin: Layouts,
		Parse:   LoadLayouts,
		ID:      func(l Layout) string { return l.Name },
		Validate: func(ls []Layout) error {
			_, err := candidates(ls)
			return err
		},
	}
}
