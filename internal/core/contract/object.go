package contract

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ObjectTypeSourceFixture は ObjectTypeSource の契約テストの入力。
type ObjectTypeSourceFixture struct {
	Source port.ObjectTypeSource
	// MustInclude は ListKinds に含まれるべき種類（CRD で足した種類を含める）。
	MustInclude []domain.GroupVersionKind
}

// RunObjectTypeSource は ObjectTypeSource の契約テスト。
func RunObjectTypeSource(t *testing.T, newFixture func(t *testing.T) ObjectTypeSourceFixture) {
	t.Run("KindsHaveSchemaAndTemplate", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		kinds, err := f.Source.ListKinds(ctx)
		must(t, err, "ListKinds")
		seen := map[domain.GroupVersionKind]bool{}
		for _, k := range kinds {
			if seen[k] {
				t.Errorf("kind %+v is listed twice", k)
			}
			seen[k] = true
			s, err := f.Source.Schema(ctx, k)
			must(t, err, "Schema")
			if s.Type != "object" {
				t.Errorf("schema of %+v has root type %q, want object", k, s.Type)
			}
			tmpl, err := f.Source.Template(ctx, k)
			must(t, err, "Template")
			text := string(tmpl)
			if !strings.Contains(text, "apiVersion: "+k.APIVersion()) || !strings.Contains(text, "kind: "+k.Kind) {
				t.Errorf("template of %+v lacks apiVersion or kind:\n%s", k, text)
			}
		}
		for _, k := range f.MustInclude {
			if !seen[k] {
				t.Errorf("ListKinds lacks %+v", k)
			}
		}
	})

	t.Run("UnknownKind", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		unknown := domain.GroupVersionKind{Group: "contract.kaidoku.invalid", Version: "v1", Kind: "Unknown"}
		_, err := f.Source.Schema(ctx, unknown)
		expectErrorIs(t, err, domain.ErrNotFound, "Schema of an unknown kind")
		_, err = f.Source.Template(ctx, unknown)
		expectErrorIs(t, err, domain.ErrNotFound, "Template of an unknown kind")
	})
}

// ObjectSubmitterFixture は ObjectSubmitter の契約テストの入力。
type ObjectSubmitterFixture struct {
	Submitter port.ObjectSubmitter
	// Object はまだ存在しないオブジェクト。テストで作成、更新、削除する。
	Object domain.Object
	// Updated は Object と同じ名前で中身を変えたもの。
	Updated domain.Object
	// Patch は Object と同じ名前の差分（Manifest は Object の一部の値を変えるもの）。
	Patch domain.Object
}

// RunObjectSubmitter は ObjectSubmitter の契約テスト。
func RunObjectSubmitter(t *testing.T, newFixture func(t *testing.T) ObjectSubmitterFixture) {
	f := newFixture(t)
	s := f.Submitter
	ctx := testContext(t)

	_, err := s.Submit(ctx, f.Updated, domain.OperationUpdate)
	expectErrorIs(t, err, domain.ErrNotFound, "update before create")
	_, err = s.Submit(ctx, f.Object, domain.OperationDelete)
	expectErrorIs(t, err, domain.ErrNotFound, "delete before create")

	created, err := s.Submit(ctx, f.Object, domain.OperationCreate)
	must(t, err, "create")
	if created.UID == "" || created.ResourceVersion == "" || created.AuditID == "" {
		t.Errorf("create result %+v lacks UID, resourceVersion, or Audit-ID", created)
	}
	_, err = s.Submit(ctx, f.Object, domain.OperationCreate)
	expectErrorIs(t, err, domain.ErrAlreadyExists, "second create")

	updated, err := s.Submit(ctx, f.Updated, domain.OperationUpdate)
	must(t, err, "update")
	if updated.UID != created.UID {
		t.Errorf("update changed UID from %q to %q", created.UID, updated.UID)
	}
	if updated.ResourceVersion == created.ResourceVersion {
		t.Errorf("update kept resourceVersion %q", created.ResourceVersion)
	}
	if updated.AuditID == "" || updated.AuditID == created.AuditID {
		t.Errorf("update Audit-ID %q is empty or the same as create", updated.AuditID)
	}

	deleted, err := s.Submit(ctx, f.Object, domain.OperationDelete)
	must(t, err, "delete")
	if deleted.AuditID == "" {
		t.Error("delete result lacks Audit-ID")
	}
	_, err = s.Submit(ctx, f.Updated, domain.OperationUpdate)
	expectErrorIs(t, err, domain.ErrNotFound, "update after delete")

	runPatchAndApply(t, f)
}

// runPatchAndApply は、patch と apply を確かめる。f.Object がない状態から始め、最後に消す。
func runPatchAndApply(t *testing.T, f ObjectSubmitterFixture) {
	t.Helper()
	if len(f.Patch.Manifest) == 0 {
		t.Fatal("fixture lacks Patch")
	}
	s := f.Submitter
	ctx := testContext(t)

	_, err := s.Submit(ctx, f.Patch, domain.OperationPatch)
	expectErrorIs(t, err, domain.ErrNotFound, "patch before create")

	applied, err := s.Submit(ctx, f.Object, domain.OperationApply)
	must(t, err, "apply to create")
	if applied.UID == "" || applied.ResourceVersion == "" || applied.AuditID == "" {
		t.Errorf("apply result %+v lacks UID, resourceVersion, or Audit-ID", applied)
	}
	again, err := s.Submit(ctx, f.Object, domain.OperationApply)
	must(t, err, "second apply of the same object")
	if again.UID != applied.UID {
		t.Errorf("second apply changed UID from %q to %q", applied.UID, again.UID)
	}

	patched, err := s.Submit(ctx, f.Patch, domain.OperationPatch)
	must(t, err, "patch")
	if patched.UID != applied.UID {
		t.Errorf("patch changed UID from %q to %q", applied.UID, patched.UID)
	}
	if patched.ResourceVersion == again.ResourceVersion {
		t.Errorf("patch kept resourceVersion %q", again.ResourceVersion)
	}
	if patched.AuditID == "" || patched.AuditID == again.AuditID {
		t.Errorf("patch Audit-ID %q is empty or the same as apply", patched.AuditID)
	}

	updated, err := s.Submit(ctx, f.Updated, domain.OperationApply)
	must(t, err, "apply to update")
	if updated.UID != applied.UID {
		t.Errorf("apply to update changed UID from %q to %q", applied.UID, updated.UID)
	}
	if updated.ResourceVersion == patched.ResourceVersion {
		t.Errorf("apply to update kept resourceVersion %q", patched.ResourceVersion)
	}

	_, err = s.Submit(ctx, f.Object, domain.OperationDelete)
	must(t, err, "delete after apply")
}
