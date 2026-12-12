//go:build gopls

package gopls_test

import (
	"os"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

// 本物の gopls での契約テスト。gopls が要るので、通常のテストから build tag で分ける。
//
//	go install golang.org/x/tools/gopls@v0.24.0   # ビルドに Go 1.27 以上が要る
//	KAIDOKU_GOPLS=$(go env GOPATH)/bin/gopls go test -count=1 -tags gopls ./internal/adapter/codenavigator/gopls/...
//
// KAIDOKU_GOPLS がなければ PATH の gopls を使う。gopls のキャッシュはテストごとの一時ディレクトリに置く。
func TestContractWithGopls(t *testing.T) {
	contract.RunCodeNavigator(t, func(t *testing.T) contract.CodeNavigatorFixture {
		return contract.CodeNavigatorFixture{Navigator: newReal(t, writeModule(t)), Cases: navCases()}
	})
}

func newReal(t *testing.T, root string, env ...string) *gopls.Navigator {
	t.Helper()
	n, err := gopls.New(gopls.Config{
		Root:   root,
		Gopls:  os.Getenv("KAIDOKU_GOPLS"),
		Env:    append([]string{"GOPLSCACHE=" + t.TempDir()}, env...),
		Stderr: testWriter{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	return n
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(b []byte) (int, error) {
	w.t.Logf("gopls: %s", b)
	return len(b), nil
}
