//go:build delve_v1_27

package delve_test

// Delve v1.27.2 の契約テストの設定。対象は、v1.27.2 だけが追える Go 1.27 でビルドする。
const (
	testDelveVersion = "v1.27.2"
	testGoToolchain  = "go1.27.4"
)
