package delve

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	validConditions = `conditions: [{fact: "go:version", op: go-at-least, value: "1.25"}, {fact: "go:version", op: go-below, value: "1.99"}]`
	validVersion    = "{version: v9.9.9, " + validConditions + ", listen: unix}"
)

func TestLoadDefinitionRejectsInvalidFiles(t *testing.T) {
	file := func(versions ...string) string { return "versions: [" + strings.Join(versions, ", ") + "]\n" }
	if _, err := LoadDefinition([]byte(file(validVersion))); err != nil {
		t.Fatalf("LoadDefinition of a valid file: %v", err)
	}
	condition := func(c string) string { return file("{version: v1.0.0, conditions: [{" + c + "}], listen: unix}") }
	for name, body := range map[string]string{
		"not yaml":            "versions: [",
		"no versions":         "versions: []",
		"unknown field":       file("{" + validConditions + ", version: v1.0.0, listen: unix, path: /tmp/dlv}"),
		"no version":          file("{" + validConditions + ", listen: unix}"),
		"duplicate versions":  file(validVersion, validVersion),
		"a branch":            file("{" + validConditions + ", version: master, listen: unix}"),
		"a path":              file("{" + validConditions + ", version: v1.0.0/../x, listen: unix}"),
		"no conditions":       file("{version: v1.0.0, listen: unix}"),
		"no listen":           file("{" + validConditions + ", version: v1.0.0}"),
		"listen on all hosts": file("{" + validConditions + ", version: v1.0.0, listen: tcp}"),
		"unknown operator":    condition(`fact: "go:version", op: newer, value: "1.25"`),
		"another operator":    condition(`fact: "go:version", op: equals, value: "1.25"`),
		"another fact":        condition(`fact: "file:go.mod", op: go-below, value: "1.25"`),
		"a patch version":     condition(`fact: "go:version", op: go-below, value: "1.25.3"`),
		"a minor minBuildGo":  file("{" + validConditions + `, version: v1.0.0, listen: unix, minBuildGo: "1.12"}`),
		"a command":           file("{" + validConditions + `, version: v1.0.0, listen: unix, minBuildGo: "1.12.17 -- sh"}`),
	} {
		if _, err := LoadDefinition([]byte(body)); err == nil {
			t.Errorf("%s: LoadDefinition returned no error", name)
		}
	}
}

// 選ぶのはマイナーバージョンだけで決まり、後ろに付いた文字によらない。
func TestVersionForIgnoresSuffixes(t *testing.T) {
	for goVersion, want := range map[string]string{
		"go1.25.0 X:greenteagc": "v1.27.2",
		"go1.24.3-custom":       "v1.26.3",
		"go1.18beta1":           "v1.21.0",
	} {
		if got, err := Builtin().VersionFor(goVersion); err != nil || got != want {
			t.Errorf("VersionFor(%q) = %q, %v; want %q", goVersion, got, err, want)
		}
	}
}

// Delve の Go のバージョンの検査は、公式の範囲の外の Go にも使う v1.5.0 だけで外す。
func TestOnlyOneVersionSkipsTheGoVersionCheck(t *testing.T) {
	const flag = "--check-go-version=false"
	for _, v := range Builtin().versions {
		if got, want := slices.Contains(v.Value.args("/d/dlv.sock"), flag), v.ID == "v1.5.0"; got != want {
			t.Errorf("Delve %s gets %s = %v, want %v", v.ID, flag, got, want)
		}
	}
}

// Installer と、アタッチする側（Config）は、渡した定義の Delve を使う。
func TestDefinitionIsUsed(t *testing.T) {
	d, err := LoadDefinition([]byte("versions: [" + validVersion + "]"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var asked string
	i, err := NewInstaller(InstallerConfig{Dir: dir, Definition: func() Definition { return d }, Command: func(_, version string) []string {
		asked = version
		return []string{"sh", "-c", `touch "$GOBIN/dlv"`}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if path, err := i.Install(context.Background(), "1.26.2", io.Discard); err != nil || path != filepath.Join(dir, "v9.9.9", "dlv") || asked != "v9.9.9" {
		t.Errorf("Install = %q, %v (asked for %q), want Delve v9.9.9", path, err, asked)
	}
	// テストのプロセス自身にアタッチしようとする。dlv の代わりに false を動かすので、アタッチは失敗する。
	var launched string
	tr := NewTracer(Config{Definition: func() Definition { return d }, SocketParent: t.TempDir(), Launcher: func(version string) []string {
		launched = version
		return []string{"false"}
	}})
	if _, err := tr.Attach(context.Background(), domain.Process{Component: "self", PID: os.Getpid()}); err == nil || launched != "v9.9.9" {
		t.Errorf("Attach = %v with Delve %q, want an error with v9.9.9", err, launched)
	}
}
