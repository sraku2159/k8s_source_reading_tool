// Package binary は、port.FactSource の、ビルドしたバイナリ（ELF）を読む実装。ビルドした Go のバージョンと、DWARF の
// 構造体の型とその項目を調べる。バイナリは実行せず、ファイルだけを読む。
package binary

import (
	"context"
	"debug/dwarf"
	"debug/elf"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gobinary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "binary"

// Locate は、target をビルドしたバイナリの絶対パスを返す。まだビルドしていなくても、できる場所を返してよい。
type Locate func(ctx context.Context, target domain.FactTarget) (string, error)

// Source は port.FactSource の実装。
type Source struct {
	locate Locate
}

var _ port.FactSource = Source{}

// New は、locate の返すバイナリを読む Source を返す。
func New(locate Locate) (Source, error) {
	if locate == nil {
		return Source{}, fmt.Errorf("binary facts: no locate: %w", domain.ErrInvalidArgument)
	}
	return Source{locate: locate}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind {
	return []domain.FactKind{domain.FactGo, domain.FactDWARFType, domain.FactDWARFField}
}

// Facts は port.FactSource を満たす。デバッグ情報のないバイナリでは、DWARF の事実だけを「分からなかった」にする。
func (s Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	path, err := s.locate(ctx, target)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("binary facts: locate %s: %w", target.Component, err)
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return domain.Facts{}, fmt.Errorf("binary facts: %s is not built yet (%s): %w", target.Component, path, domain.ErrNotReady)
	} else if err != nil {
		return domain.Facts{}, fmt.Errorf("binary facts: %w", err)
	}

	var out domain.Facts
	wanted := structQueries{}
	for _, k := range keys {
		switch kind, subject := k.Split(); {
		case k == domain.FactGoVersion:
			setGoVersion(&out, path)
		case kind == domain.FactDWARFType || kind == domain.FactDWARFField:
			if err := wanted.add(k); err != nil {
				out.SetUnknown(k, err.Error())
			}
		default:
			out.SetUnknown(k, fmt.Sprintf("%q is not a fact of a binary", subject))
		}
	}
	if len(wanted) == 0 {
		return out, nil
	}
	found, err := findStructs(ctx, path, wanted)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return domain.Facts{}, ctxErr
	}
	return out.Merge(wanted.facts(found, err)), nil
}

func setGoVersion(out *domain.Facts, path string) {
	info, err := gobinary.ReadInfo(path)
	if err != nil {
		out.SetUnknown(domain.FactGoVersion, err.Error())
		return
	}
	out.Set(domain.FactGoVersion, info.GoVersion)
}

// structQueries は、調べる構造体の型の名前から、その型について調べる事実へ。
type structQueries map[string][]structQuery

// structQuery は、構造体の型についての事実1つ。field が空なら、型があるか。
type structQuery struct {
	key   domain.FactKey
	field string
}

func (q structQueries) add(k domain.FactKey) error {
	kind, subject := k.Split()
	name, field, hasField := strings.Cut(subject, "#")
	if name == "" || hasField != (kind == domain.FactDWARFField) || hasField && field == "" {
		return fmt.Errorf("%q is not a type (path.Name) or a field (path.Name#field)", subject)
	}
	name = unvendored(name)
	q[name] = append(q[name], structQuery{key: k, field: unvendored(field)})
	return nil
}

// vendorDir は、型の名前の中の、vendor の下のパッケージのパスに付く頭（<vendor のある所>/vendor/）。標準ライブラリの中の
// vendor（頭に / のない vendor/golang.org/x/...）には合わない。
var vendorDir = regexp.MustCompile(`[^\s*,;(){}\[\]]+/vendor/`)

// unvendored は、型の名前から vendorDir を除く。GOPATH の形のビルド（Kubernetes v1.24 以前と etcd 3.3）では、DWARF の型の
// 名前が k8s.io/kubernetes/vendor/k8s.io/api/core/v1.Pod のようになるが、事実の名前はどのビルドでも同じにする。
func unvendored(name string) string {
	if !strings.Contains(name, "/vendor/") {
		return name
	}
	return vendorDir.ReplaceAllString(name, "")
}

// structFields は、構造体の項目の名前から、その型の名前へ。
type structFields map[string]string

// facts は、見つかった構造体 found から事実を作る。err が nil でなければ、すべて「分からなかった」にする。
func (q structQueries) facts(found map[string]structFields, err error) domain.Facts {
	var out domain.Facts
	for name, queries := range q {
		fields, hasType := found[name]
		for _, s := range queries {
			fieldType, hasField := fields[s.field]
			switch {
			case err != nil:
				out.SetUnknown(s.key, err.Error())
			case hasType && s.field == "":
				out.Set(s.key, "")
			case hasField:
				out.Set(s.key, fieldType)
			default:
				out.SetAbsent(s.key)
			}
		}
	}
	return out
}

// findStructs は、バイナリ path の DWARF から、wanted の名前の構造体を探して項目を返す。ない構造体は入れない。
// すべて見つかったら、残りは読まない。
func findStructs(ctx context.Context, path string, wanted structQueries) (map[string]structFields, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := f.DWARF()
	if err != nil {
		return nil, fmt.Errorf("no DWARF: %w", err)
	}
	found := map[string]structFields{}
	units := 0
	r := d.Reader()
	for len(found) < len(wanted) {
		e, err := r.Next()
		if err != nil {
			return nil, fmt.Errorf("read DWARF: %w", err)
		}
		if e == nil {
			break
		}
		if e.Tag == dwarf.TagCompileUnit {
			units++
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			continue // 型は、コンパイル単位のすぐ下にある
		}
		name, _ := e.Val(dwarf.AttrName).(string)
		name = unvendored(name)
		if _, ok := wanted[name]; !ok || e.Tag != dwarf.TagStructType {
			r.SkipChildren()
			continue
		}
		if found[name], err = readFields(d, r, e); err != nil {
			return nil, fmt.Errorf("read type %s: %w", name, err)
		}
	}
	if units == 0 {
		return nil, errors.New("no DWARF (built with -ldflags=-w?)")
	}
	return found, nil
}

// readFields は、構造体 e の項目を読む。r は e の次を指していて、読み終わると e の子の次を指す。
func readFields(d *dwarf.Data, r *dwarf.Reader, e *dwarf.Entry) (structFields, error) {
	fields := structFields{}
	if !e.Children {
		return fields, nil
	}
	for {
		m, err := r.Next()
		if err != nil {
			return nil, err
		}
		if m == nil || m.Tag == 0 {
			return fields, nil
		}
		if name, ok := m.Val(dwarf.AttrName).(string); ok && m.Tag == dwarf.TagMember {
			fields[unvendored(name)] = unvendored(typeName(d, m))
		}
		r.SkipChildren()
	}
}

// typeName は、項目 m の型の名前を返す。Go のコンパイラは、ポインタや slice の型にも名前（例: *runtime.m）を付ける。
// 名前がなければ空を返す。
func typeName(d *dwarf.Data, m *dwarf.Entry) string {
	off, ok := m.Val(dwarf.AttrType).(dwarf.Offset)
	if !ok {
		return ""
	}
	r := d.Reader()
	r.Seek(off)
	t, err := r.Next()
	if err != nil || t == nil {
		return ""
	}
	name, _ := t.Val(dwarf.AttrName).(string)
	return name
}
