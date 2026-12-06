package web_test

import (
	"io/fs"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi/web"
)

// UI をビルドしたあとにコンパイルしたときは、index.html が埋め込まれている。
// ビルド前（dist が .gitkeep だけ）でも go test が通るよう、そのときは確かめない。
func TestEmbeddedUI(t *testing.T) {
	if _, err := fs.Stat(web.UI(), ".gitkeep"); err != nil {
		t.Fatalf("dist/.gitkeep is not embedded: %v", err)
	}
	if _, err := fs.Stat(web.UI(), "index.html"); err != nil {
		t.Skip("UI was not built before this binary was compiled (run `mise run build`)")
	}
}
