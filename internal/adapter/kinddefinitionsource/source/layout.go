package source

import (
	"cmp"
	_ "embed"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// layoutsYAML は、組み込みの置き場所の定義（api/catalog/v1/kinddefinition.proto の KindDefinitionCatalog を YAML で書いたもの）。
//
//go:embed layouts.yaml
var layoutsYAML []byte

// Layout は、1種類の参照先（リポジトリと、その時期の構成）での、種類の型の置き場所。
type Layout struct {
	// Name は置き場所の名前。
	Name string
	// Conditions は、参照先がこの置き場所かを決める条件。事実は file のもの、比べ方は present か absent だけ。
	Conditions []domain.Condition
	// Roots は、型を探すディレクトリ。同じグループとバージョンが2つ以上にあれば、前のものを使う。
	Roots []Root
}

// Root は、API の型のディレクトリの場所。GroupsDir と GroupDir のどちらか1つを書く。
type Root struct {
	// GroupsDir は、グループのディレクトリを並べたディレクトリ。型は <GroupsDir>/<グループ>/<バージョン>/ にある。
	GroupsDir string
	// GroupDir は、1つのグループのディレクトリ。型は <GroupDir>/<バージョン>/ にある。
	GroupDir string
	// Informers は、この型の informer を取り出す Interface の場所。ゼロ値なら informer がない。
	Informers Informers
}

// Informers は、informer を取り出す Interface のファイル（<Dir>/<グループ>/<バージョン>/interface.go）の場所。
type Informers struct {
	// Dir は、informer のファクトリーのディレクトリ。
	Dir string
	// Group は、Dir の下のグループのディレクトリの名前。空なら、型のグループのディレクトリと同じ名前。
	Group string
}

// Kind は、種類の型の置き場所を外から足す・置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。足した置き場所は、組み込みのあとに試す。
func Kind() definitions.Kind[Layout] {
	return definitions.Kind[Layout]{
		Name:    "kind-definitions",
		Builtin: Layouts,
		Parse:   LoadLayouts,
		ID:      func(l Layout) string { return l.Name },
		Validate: func(ls []Layout) error {
			_, err := candidates(ls)
			return err
		},
	}
}

// Layouts は、組み込みの置き場所（layouts.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのは
// プログラムの誤りなので（テストで確かめる）、そのときは panic する。
func Layouts() []Layout {
	ls, err := LoadLayouts(layoutsYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in kind definition layouts (layouts.yaml): %v", err))
	}
	return ls
}

// LoadLayouts は、KindDefinitionCatalog を YAML か JSON（protojson）で書いたファイルの中身を、置き場所に直す。知らない項目は
// 誤りにする。置き場所の名前、条件、パスは New で検証する。
func LoadLayouts(b []byte) ([]Layout, error) {
	var c catalogv1.KindDefinitionCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("kind definition layouts: %w", err)
	}
	out := make([]Layout, len(c.GetLayouts()))
	for i, p := range c.GetLayouts() {
		conds, err := catalogpb.Conditions(p.GetConditions())
		if err != nil {
			return nil, fmt.Errorf("kind definition layouts[%d] %q: %w", i, p.GetName(), err)
		}
		roots := make([]Root, len(p.GetRoots()))
		for j, r := range p.GetRoots() {
			roots[j] = Root{
				GroupsDir: r.GetGroupsDir(),
				GroupDir:  r.GetGroupDir(),
				Informers: Informers{Dir: r.GetInformers().GetDir(), Group: r.GetInformers().GetGroup()},
			}
		}
		out[i] = Layout{Name: p.GetName(), Conditions: conds, Roots: roots}
	}
	return out, nil
}

// candidates は、layouts を検証して、書いた順の候補にする。
func candidates(layouts []Layout) ([]domain.Candidate[Layout], error) {
	out := make([]domain.Candidate[Layout], len(layouts))
	for i, l := range layouts {
		if err := l.validate(); err != nil {
			return nil, fmt.Errorf("layouts[%d] %q: %w", i, l.Name, err)
		}
		out[i] = domain.Candidate[Layout]{ID: l.Name, When: l.Conditions, Value: l}
	}
	if err := sourcefacts.ValidateCandidates(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (l Layout) validate() error {
	// 条件がないと、どの参照先にも当てはまり、うしろの置き場所を使えなくなる。
	if len(l.Conditions) == 0 || len(l.Roots) == 0 {
		return fmt.Errorf("conditions and roots are required: %w", domain.ErrInvalidArgument)
	}
	for _, c := range l.Conditions {
		if c.Op != domain.OpPresent && c.Op != domain.OpAbsent {
			return fmt.Errorf("condition %s: only present and absent can be used: %w", c, domain.ErrInvalidArgument)
		}
	}
	for i, r := range l.Roots {
		if err := r.validate(); err != nil {
			return fmt.Errorf("roots[%d]: %w", i, err)
		}
	}
	return nil
}

func (r Root) validate() error {
	if (r.GroupsDir == "") == (r.GroupDir == "") {
		return fmt.Errorf("write either groupsDir or groupDir: %w", domain.ErrInvalidArgument)
	}
	if r.Informers.Dir == "" && r.Informers.Group != "" {
		return fmt.Errorf("informers.group %q has no informers.dir: %w", r.Informers.Group, domain.ErrInvalidArgument)
	}
	if strings.Contains(r.Informers.Group, "/") {
		return fmt.Errorf("informers.group %q is not a directory name: %w", r.Informers.Group, domain.ErrInvalidArgument)
	}
	for _, p := range []string{r.GroupsDir, r.GroupDir, r.Informers.Dir, r.Informers.Group} {
		if p != "" && !sourcefacts.ValidPath(p) {
			return fmt.Errorf("%q is not a clean path inside the source: %w", p, domain.ErrInvalidPath)
		}
	}
	return nil
}

// equal は、l と o が同じ置き場所かを返す。
func (l Layout) equal(o Layout) bool {
	return l.Name == o.Name && slices.Equal(l.Conditions, o.Conditions) && slices.Equal(l.Roots, o.Roots)
}

// InformerFile は、layouts の置き場所で、種類の型を定義したファイル typeFile（例: staging/src/k8s.io/api/apps/v1/types.go）と
// 同じグループとバージョンの informer を取り出す Interface のファイルと、informer のファクトリーのディレクトリを返す。
// informer のない型なら ok が false。
func InformerFile(layouts []Layout, typeFile string) (file, factoryDir string, ok bool) {
	for _, l := range layouts {
		for _, r := range l.Roots {
			if file, ok := r.informerFile(typeFile); ok {
				return file, r.Informers.Dir, true
			}
		}
	}
	return "", "", false
}

func (r Root) informerFile(typeFile string) (string, bool) {
	if r.Informers.Dir == "" {
		return "", false
	}
	versionDir := path.Dir(typeFile)
	groupDir, version := path.Split(versionDir)
	groupDir = strings.TrimSuffix(groupDir, "/")
	if groupDir == "" || (r.GroupDir != groupDir && (r.GroupsDir == "" || r.GroupsDir != path.Dir(groupDir))) {
		return "", false
	}
	return path.Join(r.Informers.Dir, cmp.Or(r.Informers.Group, path.Base(groupDir)), version, "interface.go"), true
}
