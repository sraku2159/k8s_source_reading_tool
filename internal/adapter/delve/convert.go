package delve

import (
	"debug/buildinfo"
	"fmt"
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

// absolutePath は relativePath の逆。root からの相対パスを、デバッグ情報の絶対パスに戻す。
func absolutePath(root, file string) string {
	if root == "" || filepath.IsAbs(file) {
		return file
	}
	return filepath.Join(root, filepath.FromSlash(file))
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

// refFunc は、読みきれなかった値 v に、続きを読む式 expr を覚えた参照を付けて返す。
type refFunc func(v *api.Variable, expr string) domain.ValueRef

func convertValues(vs []api.Variable, ref refFunc) []domain.Value {
	if len(vs) == 0 {
		return nil
	}
	out := make([]domain.Value, 0, len(vs))
	for i := range vs {
		out = append(out, convertValue(&vs[i], ref))
	}
	return out
}

// convertValue は Delve の値を domain.Value にする。中身は LoadConfig で読んだ深さまで。
// ref が nil でなければ、読みきれなかった値に Ref を付ける。Tracer はあとから開く手段を持たないので nil を渡す。
func convertValue(v *api.Variable, ref refFunc) domain.Value {
	out := domain.Value{Name: v.Name, Type: v.Type, Text: v.SinglelineString(), Children: convertValues(v.Children, ref)}
	if v.Kind == reflect.Interface && len(v.Children) == 1 {
		out.ConcreteType = v.Children[0].Type
	}
	if ref != nil {
		if expr, ok := loadMoreExpr(v); ok {
			out.Ref = ref(v, expr)
		}
	}
	return out
}

// loadMoreExpr は、v が読みきれていないとき、続きを読む式を返す。読みきれていないことの見分け方と式は、
// Delve の Client HowTo の「Looking into variables」に従う
// （https://github.com/go-delve/delve/blob/v1.27.2/Documentation/api/ClientHowto.md#looking-into-variables）。
// 式はアドレスで値を指すので、どのフレームのスコープでも評価できる。対象が動くと指す先が変わりうるので、
// 止まっているあいだだけ使う。
func loadMoreExpr(v *api.Variable) (string, bool) {
	if v.Addr == 0 || v.Unreadable != "" {
		return "", false
	}
	switch {
	case v.OnlyAddr, v.Kind == reflect.Struct && v.Len > int64(len(v.Children)):
		return fmt.Sprintf("*(*%q)(%#x)", v.Type, v.Addr), true
	case (v.Kind == reflect.Slice || v.Kind == reflect.Array) && v.Len > int64(len(v.Children)):
		return fmt.Sprintf("(*(*%q)(%#x))[%d:]", v.Type, v.Addr, len(v.Children)), true
	case v.Kind == reflect.Map && v.Len > int64(len(v.Children)/2):
		return fmt.Sprintf("(*(*%q)(%#x))[%d:]", v.Type, v.Addr, len(v.Children)/2), true
	}
	return "", false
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
