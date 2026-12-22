//go:build delve_old

package delve_test

import "os"

// 古い Delve の契約テストの設定。Delve と対象をビルドする Go は、contract-old.sh が環境変数で渡す。
var (
	testDelveVersion = os.Getenv("KAIDOKU_DLV_VERSION")
	testGoToolchain  = os.Getenv("KAIDOKU_TARGET_GO")
)
