package delve

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/go-delve/delve/service/api"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// sourceRoot は、main.main のファイルの絶対パスから、デバッグ情報のパスを相対パスに直すときのルートを推し量る。
// ビルドは手元のリポジトリで行うので（docs/experiments/0008 の案B）、デバッグ情報のパスはそのリポジトリの絶対パスになる。
// main.main のディレクトリから上にたどって .git のあるディレクトリをルートにする。etcd のように main のモジュールが
// リポジトリの下のディレクトリにあっても、ほかのモジュール（etcd の api など）のファイルを同じルートから表せる。
// .git が見つからなければ、ビルドの情報のパッケージのパスとモジュールのパスの差から、モジュールのルートにする。
// パスが絶対パスでなければ（-trimpath のビルド）、空を返し、パスを直さない。
func sourceRoot(mainFile string, info *buildinfo.BuildInfo) string {
	if !filepath.IsAbs(mainFile) {
		return ""
	}
	dir := filepath.Dir(mainFile)
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if info != nil && info.Main.Path != "" {
		if sub, ok := strings.CutPrefix(info.Path, info.Main.Path); ok && strings.HasPrefix(sub, "/") {
			if trimmed, ok := strings.CutSuffix(dir, filepath.FromSlash(sub)); ok {
				return trimmed
			}
		}
	}
	return dir
}

// relativePath は、root の下のファイルを root からの相対パスにする。root の外（Go のモジュールキャッシュ、
// GOROOT など）のファイルは、そのまま返す。
func relativePath(root, file string) string {
	if root == "" {
		return file
	}
	if rel, ok := strings.CutPrefix(file, root+string(filepath.Separator)); ok {
		return filepath.ToSlash(rel)
	}
	return file
}

func convertFrames(root string, frames []api.Stackframe) []domain.Frame {
	out := make([]domain.Frame, 0, len(frames))
	for _, f := range frames {
		fr := domain.Frame{File: relativePath(root, f.File), Line: f.Line}
		if f.Function != nil {
			fr.Function = f.Function.Name()
		}
		out = append(out, fr)
	}
	return out
}

func convertValues(vs []api.Variable) []domain.Value {
	if len(vs) == 0 {
		return nil
	}
	out := make([]domain.Value, 0, len(vs))
	for i := range vs {
		out = append(out, convertValue(&vs[i]))
	}
	return out
}

// convertValue は Delve の値を domain.Value にする。中身は LoadConfig で読んだ深さまでで、Tracer は
// あとから開く手段を持たないので Ref は付けない。
func convertValue(v *api.Variable) domain.Value {
	out := domain.Value{Name: v.Name, Type: v.Type, Text: v.SinglelineString(), Children: convertValues(v.Children)}
	if v.Kind == reflect.Interface && len(v.Children) == 1 {
		out.ConcreteType = v.Children[0].Type
	}
	return out
}

// extractedText は、関連付けに使う値の文字列。文字列は引用符を付けずにそのまま、読めない値は空にする。
func extractedText(v *api.Variable) string {
	switch {
	case v.Unreadable != "":
		return ""
	case v.Kind == reflect.String:
		return v.Value
	default:
		return v.SinglelineString()
	}
}
