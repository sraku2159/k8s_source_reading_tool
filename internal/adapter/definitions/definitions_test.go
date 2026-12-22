package definitions_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

type table struct{ id, value string }

// tableKind は、試験用の種類。ファイルの形は SourceCatalog を借り、refPrefix を値にする。
func tableKind() definitions.Kind[table] {
	return definitions.Kind[table]{
		Name:    "tables",
		Builtin: func() []table { return []table{{"a", "builtin"}, {"b", "builtin"}} },
		Parse: func(b []byte) ([]table, error) {
			var c catalogv1.SourceCatalog
			if err := catalogpb.Unmarshal(b, &c); err != nil {
				return nil, err
			}
			var out []table
			for _, s := range c.GetSources() {
				out = append(out, table{s.GetName(), s.GetFollow().GetRefPrefix()})
			}
			return out, nil
		},
		ID: func(t table) string { return t.id },
		Validate: func(ts []table) error {
			if slices.ContainsFunc(ts, func(t table) bool { return t.value == "invalid" }) {
				return errors.New("invalid value")
			}
			return nil
		},
		External: func(t table) error {
			if t.value == "forbidden" {
				return errors.New("forbidden value")
			}
			return nil
		},
	}
}

func entry(id, value string) string {
	return "sources:\n  - name: " + id + "\n    follow: {refPrefix: " + value + "}\n"
}

// write は、dir の下に files（相対パスから中身へ）を書く。
func write(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestOverlayReplacesAndAdds(t *testing.T) {
	dir := write(t, t.TempDir(), map[string]string{
		"tables/1.yaml":     entry("b", "external"),
		"tables/2.json":     `{"sources": [{"name": "c", "follow": {"refPrefix": "external"}}]}`,
		"tables/README.md":  "not a definition",
		"tables/.1.yaml.sw": "editor file",
		".DS_Store":         "x",
	})
	s := definitions.Read(dir)
	o, err := tableKind().Overlay(s)
	if err != nil {
		t.Fatal(err)
	}
	if want := []table{{"a", "builtin"}, {"b", "external"}, {"c", "external"}}; !slices.Equal(o.Items, want) {
		t.Errorf("got %v, want %v", o.Items, want)
	}
	r, err := tableKind().Report(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Files) != 2 || r.Files[0].Path != "tables/1.yaml" || len(r.Files[0].SHA256) != 64 ||
		!slices.Equal(r.Replaced, []string{"b"}) || !slices.Equal(r.Added, []string{"c"}) || len(r.Errors) != 0 {
		t.Errorf("report = %+v", r)
	}
	if u := s.Unused([]domain.DefinitionKind{"tables"}); len(u) != 0 {
		t.Errorf("unused = %v, want none", u)
	}
}

// 外の定義を渡さないときと、種類のディレクトリがないときは、同梱の定義のまま。
func TestWithoutExternalDefinitions(t *testing.T) {
	for name, s := range map[string]definitions.Set{"zero": {}, "no directory given": definitions.Read(""), "empty directory": definitions.Read(t.TempDir())} {
		o, err := tableKind().Overlay(s)
		if err != nil || !slices.Equal(o.Items, tableKind().Builtin()) || o.UsedExternal || len(o.Errors) > 0 {
			t.Errorf("%s: got %+v, %v", name, o, err)
		}
	}
}

// 誤りが1つでもあれば、その種類は同梱の定義だけにし、どのファイルのどの項目が誤りかを返す。
func TestErrorsKeepTheBuiltinDefinitions(t *testing.T) {
	good := map[string]string{"tables/0.yaml": entry("b", "external")}
	outside := filepath.Join(write(t, t.TempDir(), map[string]string{"secret.yaml": entry("a", "outside")}), "secret.yaml")
	for name, tc := range map[string]struct {
		files              map[string]string
		links              map[string]string
		file, field, wants string
	}{
		"unknown field":       {files: map[string]string{"tables/x.yaml": "sources:\n  - name: c\n  - nme: d\n"}, file: "tables/x.yaml", field: "sources[1]", wants: `"nme"`},
		"broken yaml":         {files: map[string]string{"tables/x.yaml": "sources: ["}, file: "tables/x.yaml", wants: "yaml"},
		"forbidden outside":   {files: map[string]string{"tables/x.yaml": entry("c", "forbidden")}, file: "tables/x.yaml", wants: `"c": forbidden value`},
		"invalid together":    {files: map[string]string{"tables/x.yaml": entry("c", "invalid")}, wants: "invalid value"},
		"same ID twice":       {files: map[string]string{"tables/x.yaml": entry("b", "again")}, wants: "duplicate IDs b"},
		"too large":           {files: map[string]string{"tables/x.yaml": "#" + strings.Repeat("x", 1<<20)}, file: "tables/x.yaml", wants: "larger than"},
		"nested directory":    {files: map[string]string{"tables/deep/x.yaml": entry("c", "v")}, file: "tables/deep", wants: "not read"},
		"link to a file":      {links: map[string]string{"tables/x.yaml": outside}, file: "tables/x.yaml", wants: "symbolic links"},
		"link with dots":      {links: map[string]string{"tables/x.yaml": "../../" + filepath.Base(filepath.Dir(outside)) + "/secret.yaml"}, file: "tables/x.yaml", wants: "symbolic links"},
		"link inside the dir": {links: map[string]string{"tables/x.yaml": "0.yaml"}, file: "tables/x.yaml", wants: "symbolic links"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := write(t, write(t, t.TempDir(), good), tc.files)
			for from, to := range tc.links {
				if err := os.Symlink(to, filepath.Join(dir, from)); err != nil {
					t.Fatal(err)
				}
			}
			checkBuiltinWithError(t, definitions.Read(dir), tc.file, tc.field, tc.wants)
		})
	}
	t.Run("the kind is a link", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "tables")); err != nil {
			t.Fatal(err)
		}
		checkBuiltinWithError(t, definitions.Read(dir), "tables", "", "symbolic links")
	})
	t.Run("no such directory", func(t *testing.T) {
		checkBuiltinWithError(t, definitions.Read(filepath.Join(t.TempDir(), "missing")), "", "", "no such file")
	})
}

func checkBuiltinWithError(t *testing.T, s definitions.Set, file, field, reason string) {
	t.Helper()
	o, err := tableKind().Overlay(s)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.Items, tableKind().Builtin()) || o.UsedExternal {
		t.Errorf("got %+v, want only the builtin definitions", o)
	}
	if len(o.Errors) != 1 {
		t.Fatalf("got errors %v, want one", o.Errors)
	}
	if e := o.Errors[0]; e.Kind != "tables" || e.File != file || e.Field != field || !strings.Contains(e.Reason, reason) {
		t.Errorf("got %+v, want file %q, field %q and a reason with %q", e, file, field, reason)
	}
}

// 名前を間違えたディレクトリと、種類のディレクトリに入れていないファイルを、黙って無視しない。
func TestUnused(t *testing.T) {
	dir := write(t, t.TempDir(), map[string]string{"table/x.yaml": entry("c", "v"), "x.yaml": entry("c", "v"), "README.md": "x"})
	u := definitions.Read(dir).Unused([]domain.DefinitionKind{"tables"})
	if len(u) != 2 || u[0].File != "x.yaml" || u[1].File != "table" || !strings.Contains(u[1].Reason, "tables") {
		t.Errorf("unused = %v, want x.yaml and table", u)
	}
}

// Current は、読み直したあとの定義で答える。
func TestCurrentFollowsReload(t *testing.T) {
	dir := t.TempDir()
	store := definitions.Open(dir)
	current, err := tableKind().Current(store)
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"tables/x.yaml": entry("a", "external")})
	if got := current()[0].value; got != "builtin" {
		t.Errorf("before the reload: got %q, want builtin", got)
	}
	store.Reload()
	if got := current()[0].value; got != "external" {
		t.Errorf("after the reload: got %q, want external", got)
	}
	var none *definitions.Store
	if current, err = tableKind().Current(none); err != nil || !slices.Equal(current(), tableKind().Builtin()) {
		t.Errorf("nil store: got %v, %v", current(), err)
	}
}

// 確かめのない種類は使えない。
func TestKindNeedsValidate(t *testing.T) {
	k := tableKind()
	k.Validate = nil
	if _, err := k.Overlay(definitions.Set{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("got %v, want ErrInvalidArgument", err)
	}
}

// Whole の種類は、1つのファイルで表をまるごと置き換える。2つ置くと、どちらを使うか決まらないので、同梱の表を使う。
func TestWholeTakesOneFile(t *testing.T) {
	k := definitions.Whole("notes", func() string { return "builtin" }, func(b []byte) (string, error) {
		if len(b) == 0 {
			return "", errors.New("empty")
		}
		return string(b), nil
	})
	for name, tc := range map[string]struct {
		files    map[string]string
		want     string
		replaced []string
		errors   int
	}{
		"no file":      {nil, "builtin", nil, 0},
		"one file":     {map[string]string{"notes/a.yaml": "external"}, "external", []string{"notes"}, 0},
		"two files":    {map[string]string{"notes/a.yaml": "x", "notes/b.yaml": "y"}, "builtin", nil, 1},
		"invalid file": {map[string]string{"notes/a.yaml": ""}, "builtin", nil, 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			store := definitions.Open(dir)
			current, err := k.CurrentWhole(store)
			if err != nil {
				t.Fatal(err)
			}
			if got := current(); got != "builtin" {
				t.Errorf("before the reload: got %q, want builtin", got)
			}
			write(t, dir, tc.files)
			r, err := k.Report(store.Reload())
			if err != nil {
				t.Fatal(err)
			}
			if got := current(); got != tc.want || !slices.Equal(r.Replaced, tc.replaced) || len(r.Errors) != tc.errors {
				t.Errorf("got %q, replaced %q, errors %v; want %q, %q, %d errors", got, r.Replaced, r.Errors, tc.want, tc.replaced, tc.errors)
			}
		})
	}
	if _, err := tableKind().CurrentWhole(nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("CurrentWhole of a kind with two definitions: %v, want ErrInvalidArgument", err)
	}
}
