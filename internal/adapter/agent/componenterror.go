package agent

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// InComponent は、err を、コンポーネント c で起きたエラーとして包む。nil は nil のまま。
// バックエンドの側の実装が使う。
func InComponent(c domain.ComponentName, err error) error {
	if err == nil {
		return nil
	}
	return domain.ComponentError{Component: c, Err: err}
}
