//go:build delve_v1_26

package delve_test

// Delve v1.26.3 の契約テストの設定。対象は、v1.26.3 だけが追える Go 1.24（etcd v3.6.8 のバージョン）でビルドする。
const (
	testDelveVersion = "v1.26.3"
	testGoToolchain  = "go1.24.13"
)
