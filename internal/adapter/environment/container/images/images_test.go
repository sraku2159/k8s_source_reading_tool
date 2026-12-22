package images_test

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container/images"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの定義は確かめを通り、ステージと、値を決めてよい ARG が Dockerfile にある。
func TestDefinitionsMatchTheDockerfile(t *testing.T) {
	b, err := os.ReadFile("../../../../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	defs := images.Definitions()
	if err := images.Kind().Validate(defs); err != nil {
		t.Fatal(err)
	}
	for _, d := range defs {
		if d.Dockerfile != "Dockerfile" || !regexp.MustCompile(`(?m)^FROM .* AS `+d.Target+`$`).Match(b) {
			t.Errorf("%s: no stage %q in %s", d.Role, d.Target, d.Dockerfile)
		}
	}
	for _, a := range images.Args() {
		if !regexp.MustCompile(`(?m)^ARG ` + a + `=`).Match(b) {
			t.Errorf("no ARG %s in the Dockerfile", a)
		}
	}
}

func TestLoad(t *testing.T) {
	defs, err := images.Load([]byte("images:\n  - role: build\n    build: {target: build, args: {GO_VERSION: 1.27.4}}\n  - role: component\n    image: localhost:5000/kaidoku-component:old-gdb\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d := defs[0]; d.Dockerfile != "Dockerfile" || d.Args["GO_VERSION"] != "1.27.4" || d.Image != "" {
		t.Errorf("build = %+v", d)
	}
	if d := defs[1]; d.Image != "localhost:5000/kaidoku-component:old-gdb" || d.Target != "" {
		t.Errorf("component = %+v", d)
	}
	for name, doc := range map[string]string{
		"both":          "images: [{role: build, image: x, build: {target: build}}]",
		"neither":       "images: [{role: build}]",
		"unknown field": "images: [{role: build, build: {target: build, run: id}}]",
	} {
		if _, err := images.Load([]byte(doc)); err == nil {
			t.Errorf("%s: Load returned no error", name)
		}
	}
}

// docker の引数と Dockerfile の中に入る値は、決めた形だけを受け付ける。
func TestValidateRejects(t *testing.T) {
	for name, change := range map[string]func(*images.Definition){
		"unknown role":           func(d *images.Definition) { d.Role = "other" },
		"option as an image":     func(d *images.Definition) { d.Image = "--privileged" },
		"space in an image":      func(d *images.Definition) { d.Image = "a b" },
		"option as a target":     func(d *images.Definition) { d.Target = "--push" },
		"no target":              func(d *images.Definition) { d.Target = "" },
		"dockerfile outside":     func(d *images.Definition) { d.Dockerfile = "../Dockerfile" },
		"absolute dockerfile":    func(d *images.Definition) { d.Dockerfile = "/etc/Dockerfile" },
		"unknown arg":            func(d *images.Definition) { d.Args = map[string]string{"BUILDKIT_SYNTAX": "x"} },
		"command in a value":     func(d *images.Definition) { d.Args = map[string]string{"GOPLS_VERSION": "v0.24.0; id"} },
		"other image in a value": func(d *images.Definition) { d.Args = map[string]string{"DEBIAN": "x/y:z"} },
	} {
		t.Run(name, func(t *testing.T) {
			defs := images.Definitions()
			change(&defs[slices.IndexFunc(defs, func(d images.Definition) bool { return d.Role == images.Build })])
			if err := images.Kind().Validate(defs); !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), "images") {
				t.Errorf("got %v, want ErrInvalidArgument", err)
			}
		})
	}
}
