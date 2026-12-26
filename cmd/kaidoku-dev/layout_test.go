package main

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// layout.yaml に書いたパス、コンテナの名前、提供者、イメージの役割が、boxCommand と up が前提にする Go の値と合う。
func TestLayoutMatchesBoxCommand(t *testing.T) {
	l := phase1Layout()
	hasMount := func(b boxTemplate, path string, perBox bool) bool {
		for _, m := range b.Mounts {
			if m.Path == path && m.PerBox == perBox {
				return true
			}
		}
		return false
	}
	roles := phase1TestImages().byRole()
	check := func(what string, b boxTemplate, wantData bool) {
		t.Helper()
		if b.Provider != container.Name {
			t.Errorf("%s: provider %q, want %q", what, b.Provider, container.Name)
		}
		if _, ok := roles[b.Image]; !ok {
			t.Errorf("%s: image role %q is not one that up builds (%v)", what, b.Image, roles)
		}
		if !hasMount(b, sharedDir, false) {
			t.Errorf("%s: no shared volume at %s: %+v", what, sharedDir, b.Mounts)
		}
		if got := hasMount(b, boxDir, true); got != wantData {
			t.Errorf("%s: per-box data volume at %s: %v, want %v", what, boxDir, got, wantData)
		}
	}
	check("component box", l.ComponentBox, true)
	others := map[domain.WorkloadKind]boxTemplate{}
	for _, b := range l.OtherBoxes {
		others[b.Workload] = b
	}
	if b, ok := others[domain.WorkloadBuild]; !ok || b.Name != buildBox {
		t.Errorf("build box %+v, want one named %q", b, buildBox)
	} else {
		check("build box", b, false)
	}
	if b, ok := others[domain.WorkloadBackend]; !ok || b.Name != backendBox {
		t.Errorf("backend box %+v, want one named %q", b, backendBox)
	} else {
		check("backend box", b, true)
	}
}

// 組み込みの型で権限を足すコンポーネントは、組み込みのコンポーネントにある（名前の書き間違いで黙って使われなくならない）。
func TestLayoutComponentPermissionsNameBuiltinComponents(t *testing.T) {
	names := map[domain.ComponentName]bool{}
	for _, d := range componentbuiltin.ControlPlane() {
		names[d.Name] = true
	}
	for c := range phase1Layout().ComponentPermissions {
		if !names[c] {
			t.Errorf("layout.yaml gives permissions to %q, which is not a built-in component", c)
		}
	}
}

// layout は、up が作る構成の定義（組み込みのコンポーネントと up のイメージの名前）を JSON で書き出す。
func TestRunLayout(t *testing.T) {
	var out bytes.Buffer
	if err := runLayout(nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	want, _, err := phase1(phase1ImageNames(), definitions.Set{})
	if err != nil {
		t.Fatal(err)
	}
	var got domain.RuntimeDefinition
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out.String())
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("layout wrote\n%+v\nwant\n%+v", got, want)
	}
	if err := runLayout([]string{"extra"}, io.Discard, io.Discard); err == nil {
		t.Error("runLayout with an argument = nil, want an error")
	}
}
