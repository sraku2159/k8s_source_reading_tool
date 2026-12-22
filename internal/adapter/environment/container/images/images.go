// Package images は、コンテナのイメージの定義（役割ごとに、Dockerfile のステージから作るか、作り済みのイメージを使うか）を持つ。
//
// 組み込みの定義は images.yaml（api/catalog/v1/image.proto の ImageCatalog を YAML で書いたもの）で、up -definitions の
// images/ で役割ごとに置き換えられる（docs/decisions/0036-dynamic-capabilities.md の「コンテナイメージ」、#828）。
package images

import (
	_ "embed"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// imagesYAML は、組み込みのイメージの定義。
//
//go:embed images.yaml
var imagesYAML []byte

// 役割の名前（cmd/kaidoku-dev の layout.yaml の image）。
const (
	Component = "component"
	Build     = "build"
	Backend   = "backend"
)

// defaultDockerfile は、定義に Dockerfile を書かないときのもの。
const defaultDockerfile = "Dockerfile"

// Definition は、1つの役割のイメージ。Image が空なら、Dockerfile のステージ Target から作る。
type Definition struct {
	Role string
	// Image は、作り済みのイメージの名前。
	Image string
	// Dockerfile は、リポジトリからの相対パス。Args は ARG の値。
	Dockerfile string
	Target     string
	Args       map[string]string
}

// Kind は、イメージの定義を外から置き換えるときの決まり。役割は決まっているので、足すことはできない。
func Kind() definitions.Kind[Definition] {
	return definitions.Kind[Definition]{
		Name:     "images",
		Builtin:  Definitions,
		Parse:    Load,
		ID:       func(d Definition) string { return d.Role },
		Validate: validate,
	}
}

// Definitions は、組み込みのイメージの定義を返す。読めないのはプログラムの誤りなので（テストで確かめる）、panic する。
func Definitions() []Definition {
	defs, err := Load(imagesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in images (images.yaml): %v", err))
	}
	return defs
}

// Load は、ImageCatalog を YAML か JSON で書いたファイルの中身を、定義に直す。
func Load(b []byte) ([]Definition, error) {
	var c catalogv1.ImageCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("images: %w", err)
	}
	out := make([]Definition, 0, len(c.GetImages()))
	for i, p := range c.GetImages() {
		if (p.GetBuild() == nil) == (p.GetImage() == "") {
			return nil, fmt.Errorf("images[%d] %q: write either build or image: %w", i, p.GetRole(), domain.ErrInvalidArgument)
		}
		d := Definition{Role: p.GetRole(), Image: p.GetImage()}
		if b := p.GetBuild(); b != nil {
			d.Dockerfile, d.Target, d.Args = b.GetDockerfile(), b.GetTarget(), maps.Clone(b.GetArgs())
			if d.Dockerfile == "" {
				d.Dockerfile = defaultDockerfile
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// imageArgs は、定義で値を決めてよい Dockerfile の ARG（Dockerfile の先頭のバージョン）。
var imageArgs = []string{"GO_VERSION", "NODE_VERSION", "MISE_VERSION", "DEBIAN", "GOPLS_VERSION"}

// Args は、定義で値を決めてよい ARG を返す。
func Args() []string { return slices.Clone(imageArgs) }

var (
	// imageArgValue は、ARG の値の形。値は Dockerfile の FROM と RUN に入るので、バージョンに使う文字だけにする。
	imageArgValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	imageTarget   = regexp.MustCompile(`^[a-z][a-z0-9_.-]*$`)
	// imageName は、作り済みのイメージの名前の形（<ホスト>:<ポート>/<パス>:<タグ>@<ダイジェスト>）。
	imageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]*$`)
)

// validate は、役割がちょうどそろっていて、どの定義も docker に渡してよい形であることを確かめる。
func validate(defs []Definition) error {
	roles := make([]string, len(defs))
	for i, d := range defs {
		roles[i] = d.Role
	}
	slices.Sort(roles)
	if want := []string{Backend, Build, Component}; !slices.Equal(roles, want) {
		return fmt.Errorf("images: roles %v, want %v: %w", roles, want, domain.ErrInvalidArgument)
	}
	for _, d := range defs {
		if err := d.validate(); err != nil {
			return fmt.Errorf("images: %q: %w: %w", d.Role, err, domain.ErrInvalidArgument)
		}
	}
	return nil
}

func (d Definition) validate() error {
	if d.Image != "" {
		if !imageName.MatchString(d.Image) {
			return fmt.Errorf("image %q is not an image name", d.Image)
		}
		return nil
	}
	if !imageTarget.MatchString(d.Target) {
		return fmt.Errorf("target %q is not the name of a stage", d.Target)
	}
	if !filepath.IsLocal(d.Dockerfile) {
		return fmt.Errorf("dockerfile %q must be a path in the repository", d.Dockerfile)
	}
	for _, k := range slices.Sorted(maps.Keys(d.Args)) {
		if !slices.Contains(imageArgs, k) {
			return fmt.Errorf("arg %q cannot be set (known: %v)", k, imageArgs)
		}
		if !imageArgValue.MatchString(d.Args[k]) {
			return fmt.Errorf("arg %s=%q is not a version", k, d.Args[k])
		}
	}
	return nil
}
