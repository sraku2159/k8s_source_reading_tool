package domain_test

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func editVersion() domain.EditVersion {
	files := []domain.EditedFile{
		{Path: "pkg/scheduler/schedule_one.go", Content: []byte("package scheduler\n")},
		{Path: "pkg/scheduler/framework/plugins/noderesources/fit.go", Content: []byte("package noderesources\n")},
	}
	return domain.EditVersion{
		ID:        domain.NewEditVersionID("kubernetes", "0123456789abcdef0123456789abcdef01234567", files),
		Source:    "kubernetes",
		Commit:    "0123456789abcdef0123456789abcdef01234567",
		Files:     files,
		Author:    domain.EditByHuman,
		CreatedAt: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC),
	}
}

func TestNewEditVersionID(t *testing.T) {
	v := editVersion()
	swapped := []domain.EditedFile{v.Files[1], v.Files[0]}
	if got := domain.NewEditVersionID(v.Source, v.Commit, swapped); got != v.ID {
		t.Errorf("ID depends on the order of files: got %s, want %s", got, v.ID)
	}
	for name, id := range map[string]domain.EditVersionID{
		"source":  domain.NewEditVersionID("etcd", v.Commit, v.Files),
		"commit":  domain.NewEditVersionID(v.Source, "1123456789abcdef0123456789abcdef01234567", v.Files),
		"content": domain.NewEditVersionID(v.Source, v.Commit, []domain.EditedFile{v.Files[0], {Path: v.Files[1].Path, Content: []byte("package x\n")}}),
		"path":    domain.NewEditVersionID(v.Source, v.Commit, []domain.EditedFile{v.Files[0], {Path: "pkg/a.go", Content: v.Files[1].Content}}),
		"files":   domain.NewEditVersionID(v.Source, v.Commit, v.Files[:1]),
	} {
		if id == v.ID {
			t.Errorf("versions that differ in %s have the same ID", name)
		}
	}
	// パスと中身の区切りがずれても同じ ID にならない。
	a := domain.NewEditVersionID(v.Source, v.Commit, []domain.EditedFile{{Path: "a", Content: []byte("bc")}})
	b := domain.NewEditVersionID(v.Source, v.Commit, []domain.EditedFile{{Path: "ab", Content: []byte("c")}})
	if a == b {
		t.Error("moving bytes between a path and its content keeps the ID")
	}
}

func TestEditVersionValidate(t *testing.T) {
	if err := editVersion().Validate(); err != nil {
		t.Fatalf("Validate = %v, want nil", err)
	}
	cases := map[string]struct {
		change func(*domain.EditVersion)
		want   error
	}{
		"no source":    {func(v *domain.EditVersion) { v.Source = "" }, domain.ErrInvalidArgument},
		"no commit":    {func(v *domain.EditVersion) { v.Commit = "" }, domain.ErrInvalidArgument},
		"no author":    {func(v *domain.EditVersion) { v.Author = "" }, domain.ErrInvalidArgument},
		"other author": {func(v *domain.EditVersion) { v.Author = "robot" }, domain.ErrInvalidArgument},
		"no files":     {func(v *domain.EditVersion) { v.Files = nil }, domain.ErrInvalidArgument},
		"absolute":     {func(v *domain.EditVersion) { v.Files = []domain.EditedFile{{Path: "/etc/passwd"}} }, domain.ErrInvalidPath},
		"outside":      {func(v *domain.EditVersion) { v.Files = []domain.EditedFile{{Path: "../a.go"}} }, domain.ErrInvalidPath},
		"unclean":      {func(v *domain.EditVersion) { v.Files = []domain.EditedFile{{Path: "pkg/../pkg/a.go"}} }, domain.ErrInvalidPath},
		"two files":    {func(v *domain.EditVersion) { v.Files = []domain.EditedFile{v.Files[0], v.Files[0]} }, domain.ErrInvalidArgument},
		"wrong ID":     {func(v *domain.EditVersion) { v.ID = "x" }, domain.ErrInvalidArgument},
		"no time":      {func(v *domain.EditVersion) { v.CreatedAt = time.Time{} }, domain.ErrInvalidArgument},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			v := editVersion()
			c.change(&v)
			if err := v.Validate(); !errors.Is(err, c.want) {
				t.Errorf("Validate = %v, want %v", err, c.want)
			}
		})
	}
	// ValidateContent は ID と時刻を見ない。
	v := editVersion()
	v.ID, v.CreatedAt = "", time.Time{}
	if err := v.ValidateContent(); err != nil {
		t.Errorf("ValidateContent without ID and time = %v, want nil", err)
	}
}

func TestEditVersionFile(t *testing.T) {
	v := editVersion()
	if f, ok := v.File("pkg/scheduler/schedule_one.go"); !ok || string(f.Content) != "package scheduler\n" {
		t.Errorf("File = %+v, %v, want the edited schedule_one.go", f, ok)
	}
	if _, ok := v.File("pkg/scheduler/scheduler.go"); ok {
		t.Error("File found a file that the version does not have")
	}
}

func TestGoOverlayJSON(t *testing.T) {
	b, err := domain.GoOverlayJSON("/work/source/kubernetes/0123", []domain.OverlayFile{
		{Path: "pkg/scheduler/schedule_one.go", File: "/work/edits/abc/1.go"},
		{Path: "cmd/kube-scheduler/app/server.go", File: "/work/edits/abc/2.go"},
	})
	if err != nil {
		t.Fatalf("GoOverlayJSON = %v", err)
	}
	var got struct{ Replace map[string]string }
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	want := map[string]string{
		"/work/source/kubernetes/0123/pkg/scheduler/schedule_one.go":    "/work/edits/abc/1.go",
		"/work/source/kubernetes/0123/cmd/kube-scheduler/app/server.go": "/work/edits/abc/2.go",
	}
	if !maps.Equal(got.Replace, want) {
		t.Errorf("Replace = %v, want %v", got.Replace, want)
	}
	files, err := domain.ParseGoOverlayJSON("/work/source/kubernetes/0123", b)
	if wantFiles := []domain.OverlayFile{
		{Path: "cmd/kube-scheduler/app/server.go", File: "/work/edits/abc/2.go"},
		{Path: "pkg/scheduler/schedule_one.go", File: "/work/edits/abc/1.go"},
	}; err != nil || !slices.Equal(files, wantFiles) {
		t.Errorf("ParseGoOverlayJSON = %v, %v, want %v", files, err, wantFiles)
	}
	if _, err := domain.ParseGoOverlayJSON("/work/source/etcd/0123", b); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("ParseGoOverlayJSON for another directory = %v, want ErrInvalidPath", err)
	}
	again, _ := domain.GoOverlayJSON("/work/source/kubernetes/0123", []domain.OverlayFile{
		{Path: "cmd/kube-scheduler/app/server.go", File: "/work/edits/abc/2.go"},
		{Path: "pkg/scheduler/schedule_one.go", File: "/work/edits/abc/1.go"},
	})
	if string(again) != string(b) {
		t.Errorf("JSON depends on the order of files:\n%s\n%s", again, b)
	}

	for name, c := range map[string]struct {
		dir   string
		files []domain.OverlayFile
		want  error
	}{
		"relative dir":  {"work", []domain.OverlayFile{{Path: "a.go", File: "/e/a.go"}}, domain.ErrInvalidPath},
		"relative file": {"/work", []domain.OverlayFile{{Path: "a.go", File: "e/a.go"}}, domain.ErrInvalidPath},
		"outside":       {"/work", []domain.OverlayFile{{Path: "../a.go", File: "/e/a.go"}}, domain.ErrInvalidPath},
		"twice":         {"/work", []domain.OverlayFile{{Path: "a.go", File: "/e/1.go"}, {Path: "./a.go", File: "/e/2.go"}}, domain.ErrInvalidArgument},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := domain.GoOverlayJSON(c.dir, c.files); !errors.Is(err, c.want) {
				t.Errorf("GoOverlayJSON = %v, want %v", err, c.want)
			}
		})
	}
}
