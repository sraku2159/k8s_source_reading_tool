package contract

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// NoteStoreFixture は NoteStore の契約テストの入力。
type NoteStoreFixture struct {
	Store port.NoteStore
	// Clock は Create と Update が使う時刻を決める。
	Clock func(now time.Time)
	// Reopen は同じ保存先を開き直したものを返す（nil なら確かめない）。
	Reopen func(t *testing.T) port.NoteStore
	// Break は残してあるメモ id を読めなくする（ファイルを壊すなど）。
	Break func(t *testing.T, id domain.NoteID)
}

// sampleNote はすべての種類の先に付いたメモ。
func sampleNote(body string) domain.Note {
	return domain.Note{
		Body: body,
		Links: []domain.NoteLink{
			domain.GoalLink{Goal: "goal-1"},
			domain.SubgoalLink{Goal: "goal-1", Subgoal: "sg-1"},
			domain.StepLink{Trace: "t1", Step: "s1"},
			domain.CodeLink{
				Source: "kubernetes", Commit: "abc123", Ref: "v1.38.0", File: "pkg/controller/replicaset/replica_set.go", Line: 677,
				Function: "k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).manageReplicas",
				Text:     "\tdiff := len(activePods) - int(*(rs.Spec.Replicas))",
			},
			domain.CodeLink{Source: "etcd", Commit: "def456", File: "server/main.go", Line: 1},
		},
	}
}

// sameNoteContent は、保存先が決める ID と時刻を除いて a と b が同じかを返す。
func sameNoteContent(a, b domain.Note) bool {
	return a.Body == b.Body && slices.Equal(a.Links, b.Links)
}

func createNote(t *testing.T, s port.NoteStore, n domain.Note) domain.NoteID {
	t.Helper()
	id, err := s.Create(testContext(t), n)
	must(t, err, "Create")
	if !id.Valid() {
		t.Fatalf("Create returned the ID %q, want a valid one", id)
	}
	return id
}

func noteIDs(ns []domain.Note) []domain.NoteID {
	ids := make([]domain.NoteID, len(ns))
	for i, n := range ns {
		ids[i] = n.ID
	}
	return ids
}

// RunNoteStore は NoteStore の契約テスト。
func RunNoteStore(t *testing.T, newFixture func(t *testing.T) NoteStoreFixture) {
	t0 := time.Date(2027, 1, 3, 10, 0, 0, 0, time.UTC)

	t.Run("CreateThenGet", func(t *testing.T) {
		f := newFixture(t)
		f.Clock(t0)
		n := sampleNote("# ここで Pod の数を比べる\n")
		n.CreatedAt = t0.Add(-time.Hour)
		before := n.Clone()
		id := createNote(t, f.Store, n)
		if !reflect.DeepEqual(n, before) {
			t.Errorf("Create changed its argument to %+v, want %+v", n, before)
		}
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if got.ID != id || !got.CreatedAt.Equal(t0) || !got.UpdatedAt.Equal(t0) {
			t.Errorf("Get = ID %s, CreatedAt %v, UpdatedAt %v, want %s, %v, %v", got.ID, got.CreatedAt, got.UpdatedAt, id, t0, t0)
		}
		if !sameNoteContent(got, n) {
			t.Errorf("Get = %+v, want the created %+v", got, n)
		}
		if again := createNote(t, f.Store, n); again == id {
			t.Errorf("Create returned %s twice, want distinct IDs", id)
		}
	})

	t.Run("CreateWithID", func(t *testing.T) {
		f := newFixture(t)
		n := sampleNote("引き継いだメモ")
		n.ID = "from-goal-1-note"
		if id := createNote(t, f.Store, n); id != n.ID {
			t.Fatalf("Create = %s, want the given ID %s", id, n.ID)
		}
		other := sampleNote("別の本文")
		other.ID = n.ID
		if _, err := f.Store.Create(testContext(t), other); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("Create with a used ID = %v, want ErrAlreadyExists", err)
		}
		got, err := f.Store.Get(testContext(t), n.ID)
		must(t, err, "Get")
		if !sameNoteContent(got, n) {
			t.Errorf("Create with a used ID changed the note to %+v", got)
		}
		must(t, f.Store.Delete(testContext(t), n.ID), "Delete")
		if id := createNote(t, f.Store, n); id != n.ID {
			t.Errorf("Create after Delete = %s, want %s", id, n.ID)
		}
		f.Break(t, n.ID)
		if _, err := f.Store.Create(testContext(t), n); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("Create with the ID of an unreadable note = %v, want ErrAlreadyExists", err)
		}
	})

	t.Run("CreateRejectsInvalid", func(t *testing.T) {
		f := newFixture(t)
		twice := sampleNote("a")
		twice.Links = append(twice.Links, twice.Links[0])
		path := sampleNote("a")
		path.ID = "../outside"
		for name, n := range map[string]domain.Note{
			"blank body":     {Body: " \n"},
			"same link":      twice,
			"ID with a path": path,
			"upper case ID":  {ID: "Note", Body: "a"},
			"too long ID":    {ID: domain.NoteID(strings.Repeat("a", 300)), Body: "a"},
		} {
			if _, err := f.Store.Create(testContext(t), n); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("%s: Create = %v, want ErrInvalidArgument", name, err)
			}
		}
		ns, err := f.Store.List(testContext(t))
		must(t, err, "List")
		if len(ns) != 0 {
			t.Errorf("List after rejected Creates = %v, want empty", noteIDs(ns))
		}
	})

	t.Run("ReturnedNoteIsACopy", func(t *testing.T) {
		f := newFixture(t)
		n := sampleNote("a")
		id := createNote(t, f.Store, n)
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		got.Links[0] = domain.GoalLink{Goal: "changed"}
		again, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get again")
		if !sameNoteContent(again, n) {
			t.Errorf("changing a returned note changed the stored one to %+v", again)
		}
	})

	t.Run("ListOrder", func(t *testing.T) {
		f := newFixture(t)
		ns, err := f.Store.List(testContext(t))
		must(t, err, "List")
		if len(ns) != 0 {
			t.Fatalf("List of an empty store = %v, want empty", noteIDs(ns))
		}
		create := func(id domain.NoteID, at time.Time) {
			f.Clock(at)
			n := sampleNote(string(id))
			n.ID = id
			createNote(t, f.Store, n)
		}
		create("a", t0)
		create("c", t0.Add(time.Minute))
		create("b", t0.Add(time.Minute)) // c と同じ時刻
		expect := func(what string, want ...domain.NoteID) {
			t.Helper()
			ns, err := f.Store.List(testContext(t))
			must(t, err, what)
			if got := noteIDs(ns); !slices.Equal(got, want) {
				t.Fatalf("%s = %v, want %v", what, got, want)
			}
			for _, n := range ns {
				if !sameNoteContent(n, sampleNote(string(n.ID))) {
					t.Errorf("%s has %+v, want the created content", what, n)
				}
			}
		}
		expect("List", "b", "c", "a")
		f.Clock(t0.Add(2 * time.Minute))
		a, err := f.Store.Get(testContext(t), "a")
		must(t, err, "Get")
		must(t, f.Store.Update(testContext(t), a), "Update")
		expect("List after updating a", "a", "b", "c")
	})

	t.Run("ListWithAnUnreadableNote", func(t *testing.T) {
		f := newFixture(t)
		a, b := createNote(t, f.Store, sampleNote("a")), createNote(t, f.Store, sampleNote("b"))
		f.Break(t, b)
		ns, err := f.Store.List(testContext(t))
		expectUnreadable(t, err, domain.UnreadableNote, b, "List")
		if got, want := noteIDs(ns), []domain.NoteID{a}; !slices.Equal(got, want) {
			t.Errorf("List = %v, want the readable notes %v", got, want)
		}
		if _, err := f.Store.Get(testContext(t), b); err == nil || errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Get(unreadable) = %v, want an error other than ErrNotFound", err)
		}
		n := sampleNote("new")
		n.ID = b
		if err := f.Store.Update(testContext(t), n); err == nil || errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Update(unreadable) = %v, want an error other than ErrNotFound", err)
		}
	})

	t.Run("UpdateReplaces", func(t *testing.T) {
		f := newFixture(t)
		f.Clock(t0)
		id := createNote(t, f.Store, sampleNote("a"))
		n := domain.Note{ID: id, Body: "b", CreatedAt: t0.Add(-time.Hour), Links: []domain.NoteLink{domain.GoalLink{Goal: "goal-2"}}}
		before := n.Clone()
		f.Clock(t0.Add(time.Hour))
		must(t, f.Store.Update(testContext(t), n), "Update")
		if !reflect.DeepEqual(n, before) {
			t.Errorf("Update changed its argument to %+v, want %+v", n, before)
		}
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if !sameNoteContent(got, n) || !got.CreatedAt.Equal(t0) || !got.UpdatedAt.Equal(t0.Add(time.Hour)) {
			t.Errorf("Get after Update = %+v, want %+v created at %v and updated at %v", got, n, t0, t0.Add(time.Hour))
		}
		// 付いている先をすべて外しても、メモは残る。
		n.Links = nil
		must(t, f.Store.Update(testContext(t), n), "Update without links")
		got, err = f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if got.Body != "b" || len(got.Links) != 0 {
			t.Errorf("Get after removing the links = %+v, want the body without links", got)
		}
	})

	t.Run("UpdateRejects", func(t *testing.T) {
		f := newFixture(t)
		id := createNote(t, f.Store, sampleNote("a"))
		if err := f.Store.Update(testContext(t), domain.Note{ID: "unknown", Body: "a"}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Update(unknown) = %v, want ErrNotFound", err)
		}
		if err := f.Store.Update(testContext(t), domain.Note{ID: id, Body: " "}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Update(blank body) = %v, want ErrInvalidArgument", err)
		}
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if !sameNoteContent(got, sampleNote("a")) {
			t.Errorf("a rejected Update changed the note to %+v", got)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		f := newFixture(t)
		a, b := createNote(t, f.Store, sampleNote("a")), createNote(t, f.Store, sampleNote("b"))
		must(t, f.Store.Delete(testContext(t), a), "Delete")
		if _, err := f.Store.Get(testContext(t), a); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Get after Delete = %v, want ErrNotFound", err)
		}
		if err := f.Store.Delete(testContext(t), a); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Delete twice = %v, want ErrNotFound", err)
		}
		ns, err := f.Store.List(testContext(t))
		must(t, err, "List")
		if got, want := noteIDs(ns), []domain.NoteID{b}; !slices.Equal(got, want) {
			t.Errorf("List after Delete = %v, want %v", got, want)
		}
	})

	t.Run("Reopen", func(t *testing.T) {
		f := newFixture(t)
		if f.Reopen == nil {
			t.Skip("the store does not outlive the process")
		}
		id := createNote(t, f.Store, sampleNote("a"))
		want, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		got, err := f.Reopen(t).Get(testContext(t), id)
		must(t, err, "Get after reopening")
		if !sameNoteContent(got, want) || !got.CreatedAt.Equal(want.CreatedAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
			t.Errorf("Get after reopening = %+v, want %+v", got, want)
		}
	})
}
