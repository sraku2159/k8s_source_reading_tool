package usecasetest_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	goalstorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/file"
	notestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/notestore/fake"
	notestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/notestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	goalv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/goal/v1"
)

// newGoalsWithNotes は goals と notes を保存先にする、ゴールの操作とメモの操作を返す。
func newGoalsWithNotes(t *testing.T, goals port.GoalStore, notes port.NoteStore) (*usecase.Goals, *usecase.Notes) {
	t.Helper()
	n, err := usecase.NewNotes(notes)
	if err != nil {
		t.Fatal(err)
	}
	g, err := usecase.NewGoals(usecase.GoalsConfig{Store: goals, Notes: n})
	if err != nil {
		t.Fatal(err)
	}
	return g, n
}

// ゴールを消しても、付いていたメモは残る。そのゴールとサブゴールだけが外れ、ほかの先は残る。
func TestDeletingAGoalKeepsItsNotes(t *testing.T) {
	ctx := t.Context()
	store := notestorefake.New()
	goals, notes := newGoalsWithNotes(t, goalstorefake.New(), store)
	gone, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "消す", Subgoals: []domain.Subgoal{{Title: "a"}}}})
	if err != nil {
		t.Fatal(err)
	}
	code := domain.CodeLink{Source: "kubernetes", Commit: "abc", File: "pkg/a.go", Line: 3}
	keep := domain.GoalLink{Goal: "goal-other"}
	note, err := notes.Create(ctx, "メモ", []domain.NoteLink{domain.GoalLink{Goal: gone}, code, domain.SubgoalLink{Goal: gone, Subgoal: "sg"}, keep})
	if err != nil {
		t.Fatal(err)
	}
	broken, err := notes.Create(ctx, "読めなくなるメモ", []domain.NoteLink{domain.GoalLink{Goal: gone}})
	if err != nil {
		t.Fatal(err)
	}
	store.Break(broken.ID, errors.New("broken"))

	if err := goals.Delete(ctx, gone); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	got, err := store.Get(ctx, note.ID)
	if err != nil || got.Body != "メモ" || !slices.Equal(got.Links, []domain.NoteLink{code, keep}) {
		t.Errorf("the note after deleting its goal = %+v, %v, want it with the links %v", got, err, []domain.NoteLink{code, keep})
	}
	if _, err := goals.Get(ctx, gone); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get after Delete = %v, want ErrNotFound", err)
	}
}

// ゴールを消せなかったら、メモはそのゴールに付いたまま残る。消せたのにメモから外せなかったときは、もう一度消すと外れる。
func TestFailingToDeleteAGoalKeepsTheLinks(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	writeSavedGoals(t, filepath.Join(dir, "goals"))
	store, noteStore := openStores(t, dir)
	failGoal, failNote := errCrash, errCrash
	goals, notes := newGoalsWithNotes(t, undeletable{store, &failGoal}, unwritable{noteStore, &failNote})
	link := domain.GoalLink{Goal: "goal-6"}
	note, err := notes.Create(ctx, "メモ", []domain.NoteLink{link})
	if err != nil {
		t.Fatal(err)
	}
	links := func() []domain.NoteLink {
		t.Helper()
		n, err := noteStore.Get(ctx, note.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n.Links
	}
	if err := goals.Delete(ctx, "goal-6"); !errors.Is(err, errCrash) || len(links()) != 1 {
		t.Errorf("Delete = %v with the links %v, want the error and the link kept", err, links())
	}
	failGoal = nil
	if err := goals.Delete(ctx, "goal-6"); !errors.Is(err, errCrash) || len(links()) != 1 {
		t.Errorf("Delete that cannot write the note = %v with the links %v, want the error and the link kept", err, links())
	}
	failNote = nil
	if err := goals.Delete(ctx, "goal-6"); !errors.Is(err, domain.ErrNotFound) || len(links()) != 0 {
		t.Errorf("Delete again = %v with the links %v, want ErrNotFound and no links", err, links())
	}
}

// undeletable は、*err が nil でなければゴールを消さずに返す保存先。
type undeletable struct {
	port.GoalStore
	err *error
}

func (s undeletable) Delete(ctx context.Context, id domain.GoalID) error {
	if *s.err != nil {
		return *s.err
	}
	return s.GoalStore.Delete(ctx, id)
}

// unwritable は、*err が nil でなければメモを書き換えずに返す保存先。
type unwritable struct {
	port.NoteStore
	err *error
}

func (s unwritable) Update(ctx context.Context, n domain.Note) error {
	if *s.err != nil {
		return *s.err
	}
	return s.NoteStore.Update(ctx, n)
}

// 前のバージョンのツールが保存したゴール（サブゴールの ID も notesMoved もない）。
var savedGoals = map[string]string{
	"goal-2": `{
  "format": "kaidoku-dev/goal",
  "version": 1,
  "id": "goal-2",
  "title": "Deployment を作ると、だれが Pod を作るか",
  "object": "kind: Deployment\n",
  "subgoals": [
    {"title": "kube-apiserver → etcd", "done": true, "note": "etcd が保存する", "steps": {"trace": "t1", "from": "s1", "to": "s2", "stepIds": ["s1", "s2"]}},
    {"title": "手で足したもの"},
    {"title": "説明だけのもの", "note": "etcd が保存する"}
  ],
  "note": "# メモ\n\n- \"引用\" と 日本語\n",
  "conclusion": "ReplicaSet の controller",
  "traces": ["t1"],
  "stepNotes": [{"trace": "t1", "step": "s1", "note": "最初の書き込み"}],
  "snapshots": ["snap-1"],
  "createdAt": "2026-12-20T10:00:00Z",
  "updatedAt": "2026-12-21T10:00:00Z",
  "seq": "3"
}`,
	"goal-1": `{"format": "kaidoku-dev/goal", "version": 1, "id": "goal-1", "title": "何もないゴール", "note": " \n",
  "createdAt": "2026-12-19T10:00:00Z", "updatedAt": "2026-12-19T10:00:00Z", "seq": "1"}`,
	"goal-5": `{"format": "kaidoku-dev/goal", "version": 1, "id": "goal-5", "title": "メモのないゴール", "subgoals": [{"title": "a"}], "note": " \n",
  "createdAt": "2026-12-22T10:00:00Z", "updatedAt": "2026-12-22T10:00:00Z", "seq": "5"}`,
	"goal-6": `{"format": "kaidoku-dev/goal", "version": 1, "id": "goal-6", "title": "新しいゴール", "note": "短いメモ",
  "createdAt": "2026-12-23T10:00:00Z", "updatedAt": "2026-12-23T10:00:00Z", "seq": "6"}`,
}

// writeSavedGoals は savedGoals を保存先 root に置く。
func writeSavedGoals(t *testing.T, root string) {
	t.Helper()
	for id, content := range savedGoals {
		if err := os.MkdirAll(filepath.Join(root, id), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, id, "goal.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// openStores は dir の下のファイルの保存先を開く。
func openStores(t *testing.T, dir string) (*goalstorefile.Store, *notestorefile.Store) {
	t.Helper()
	goals, err := goalstorefile.New(filepath.Join(dir, "goals"))
	if err != nil {
		t.Fatal(err)
	}
	notes, err := notestorefile.New(filepath.Join(dir, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	return goals, notes
}

// expectMoved は dir の保存先で、savedGoals のメモが1件ずつ独立したメモになり、goal.json の元の中身がすべて残っていることを確かめる。
func expectMoved(t *testing.T, dir string) {
	t.Helper()
	goals, notes := openStores(t, dir)
	g, err := goals.Get(t.Context(), "goal-2")
	if err != nil {
		t.Fatal(err)
	}
	ns, err := notes.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range g.Subgoals {
		if s.ID == "" {
			t.Errorf("the subgoal %q has no ID, want one to attach notes to", s.Title)
		}
	}
	goal := domain.GoalLink{Goal: "goal-2"}
	want := map[domain.NoteLink]string{
		goal:                                     "# メモ\n\n- \"引用\" と 日本語\n",
		domain.StepLink{Trace: "t1", Step: "s1"}: "最初の書き込み",
		domain.GoalLink{Goal: "goal-6"}:          "短いメモ",
	}
	got := map[domain.NoteLink]string{}
	for _, n := range ns {
		if _, ok := got[n.Links[0]]; ok {
			t.Errorf("%+v has two notes", n.Links[0])
		}
		got[n.Links[0]] = n.Body
		if _, step := n.Links[0].(domain.StepLink); step && !slices.Equal(n.Links[1:], []domain.NoteLink{goal}) {
			t.Errorf("the note of a step has the links %+v, want the goal too", n.Links)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("notes = %q, want %q", got, want)
	}

	for id, saved := range savedGoals {
		before, after := new(goalv1.Goal), new(goalv1.Goal)
		data, err := os.ReadFile(filepath.Join(dir, "goals", id, "goal.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(protojson.Unmarshal([]byte(saved), before), protojson.Unmarshal(data, after)); err != nil {
			t.Fatal(err)
		}
		if id == "goal-1" && string(data) != saved {
			t.Errorf("the goal with nothing to do became %s, want its file untouched", data)
		}
		if want := id == "goal-2" || id == "goal-6"; after.GetNotesMoved() != want {
			t.Errorf("%s is marked as moved = %v, want %v", id, !want, want)
		}
		// 足した項目と、書いた時刻と番号のほかは、前のまま残る。
		after.NotesMoved, after.UpdatedAt, after.Seq = false, before.GetUpdatedAt(), before.GetSeq()
		for _, s := range after.GetSubgoals() {
			s.Id = ""
		}
		if b, a := protojson.Format(before), protojson.Format(after); a != b {
			t.Errorf("%s became %s, want everything in %s kept", id, a, b)
		}
	}
}

func TestMoveNotes(t *testing.T) {
	dir := t.TempDir()
	writeSavedGoals(t, filepath.Join(dir, "goals"))
	store, noteStore := openStores(t, dir)
	goals, notes := newGoalsWithNotes(t, store, noteStore)
	if n, err := goals.MoveNotes(t.Context()); n != 3 || err != nil {
		t.Fatalf("MoveNotes = %d, %v, want 3", n, err)
	}
	expectMoved(t, dir)
	// 書き換えた時刻は変わるが、一覧の順番は変わらない。
	list, err := goals.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var order []domain.GoalID
	for _, g := range list {
		order = append(order, g.ID)
	}
	if want := []domain.GoalID{"goal-6", "goal-5", "goal-2", "goal-1"}; !slices.Equal(order, want) {
		t.Errorf("the goals are in the order %v, want %v as before", order, want)
	}

	// もう一度呼んでも（次の起動）、何も変わらず、消したメモも戻らない。
	ns, err := notes.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := notes.Delete(t.Context(), ns[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, err := goals.MoveNotes(t.Context()); n != 0 || err != nil {
		t.Errorf("MoveNotes again = %d, %v, want 0", n, err)
	}
	if again, err := notes.List(t.Context()); err != nil || len(again) != 2 {
		t.Errorf("notes after moving again = %d, %v, want the 2 that were not deleted", len(again), err)
	}
}

// errCrash は途中で止まったことの代わり。
var errCrash = errors.New("crash")

// crashing は書き込みを left 回だけ通し、そのあとは errCrash で断る保存先。
type crashing struct {
	port.GoalStore
	port.NoteStore
	left *int
}

func (c crashing) write(f func() error) error {
	if *c.left == 0 {
		return errCrash
	}
	*c.left--
	return f()
}

type crashingGoals struct{ crashing }

func (c crashingGoals) Create(ctx context.Context, g domain.Goal) (domain.GoalID, error) {
	return c.GoalStore.Create(ctx, g)
}
func (c crashingGoals) Get(ctx context.Context, id domain.GoalID) (domain.Goal, error) {
	return c.GoalStore.Get(ctx, id)
}
func (c crashingGoals) List(ctx context.Context) ([]domain.Goal, error) { return c.GoalStore.List(ctx) }
func (c crashingGoals) Delete(ctx context.Context, id domain.GoalID) error {
	return c.GoalStore.Delete(ctx, id)
}
func (c crashingGoals) Update(ctx context.Context, g domain.Goal) error {
	return c.write(func() error { return c.GoalStore.Update(ctx, g) })
}

type crashingNotes struct{ crashing }

func (c crashingNotes) Get(ctx context.Context, id domain.NoteID) (domain.Note, error) {
	return c.NoteStore.Get(ctx, id)
}
func (c crashingNotes) List(ctx context.Context) ([]domain.Note, error) { return c.NoteStore.List(ctx) }
func (c crashingNotes) Delete(ctx context.Context, id domain.NoteID) error {
	return c.NoteStore.Delete(ctx, id)
}
func (c crashingNotes) Update(ctx context.Context, n domain.Note) error {
	return c.NoteStore.Update(ctx, n)
}
func (c crashingNotes) Create(ctx context.Context, n domain.Note) (id domain.NoteID, err error) {
	err = c.write(func() error {
		id, err = c.NoteStore.Create(ctx, n)
		return err
	})
	return id, err
}

// どの書き込みの前で止まっても、もう一度動かすと、続きからコピーし終え、2件になるメモも、消える元の本文もない。
func TestMoveNotesAfterACrashAtEveryWrite(t *testing.T) {
	for writes := range 20 {
		dir := t.TempDir()
		writeSavedGoals(t, filepath.Join(dir, "goals"))
		store, noteStore := openStores(t, dir)
		left := writes
		c := crashing{GoalStore: store, NoteStore: noteStore, left: &left}
		goals, _ := newGoalsWithNotes(t, crashingGoals{c}, crashingNotes{c})
		_, err := goals.MoveNotes(t.Context())
		if err != nil && !errors.Is(err, errCrash) {
			t.Fatalf("MoveNotes that stops after %d writes = %v, want the crash", writes, err)
		}
		finished := err == nil

		store, noteStore = openStores(t, dir)
		goals, _ = newGoalsWithNotes(t, store, noteStore)
		if _, err := goals.MoveNotes(t.Context()); err != nil {
			t.Fatalf("MoveNotes after stopping after %d writes = %v", writes, err)
		}
		expectMoved(t, dir)
		if t.Failed() {
			t.Fatalf("stopped after %d writes", writes)
		}
		if finished {
			if writes != 6 { // ゴール3つと、メモ3件
				t.Errorf("MoveNotes finished with %d writes, want 6", writes)
			}
			return
		}
	}
	t.Error("MoveNotes did not finish in 20 writes")
}

// 読めないゴールがあっても、ほかのゴールのメモはコピーし、読めないゴールのファイルは変えずに、読めなかったことを返す。
func TestMoveNotesWithAnUnreadableGoal(t *testing.T) {
	dir := t.TempDir()
	writeSavedGoals(t, filepath.Join(dir, "goals"))
	broken := filepath.Join(dir, "goals", "goal-9", "goal.json")
	if err := errors.Join(os.Mkdir(filepath.Dir(broken), 0o700), os.WriteFile(broken, []byte("{"), 0o600)); err != nil {
		t.Fatal(err)
	}
	store, noteStore := openStores(t, dir)
	goals, _ := newGoalsWithNotes(t, store, noteStore)
	n, err := goals.MoveNotes(t.Context())
	if _, ok := errors.AsType[*domain.UnreadableError](err); n != 3 || !ok {
		t.Errorf("MoveNotes = %d, %v, want 3 and the unreadable goal", n, err)
	}
	if data, err := os.ReadFile(broken); err != nil || string(data) != "{" {
		t.Errorf("the unreadable goal became %q (%v), want it untouched", data, err)
	}
}

// コピーし終えたゴールを保存しても、ゴールの中の元のメモは変わらない。前のバージョンのツールがゴールを書き換えて notesMoved が消えると、
// 直した本文だけを、もう1件のメモにする。
func TestGoalsSavedAfterMovingTheirNotes(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	writeSavedGoals(t, filepath.Join(dir, "goals"))
	store, noteStore := openStores(t, dir)
	goals, notes := newGoalsWithNotes(t, store, noteStore)
	if _, err := goals.MoveNotes(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := goals.Get(ctx, "goal-2")
	if err != nil {
		t.Fatal(err)
	}
	change := before.Clone()
	change.Note, change.StepNotes, change.NotesMoved = "", nil, false
	if err := goals.Update(ctx, "goal-2", goals.Revision(before), usecase.GoalChange{Goal: change}); err != nil {
		t.Fatal(err)
	}
	after, err := goals.Get(ctx, "goal-2")
	if err != nil {
		t.Fatal(err)
	}
	if !after.NotesMoved || after.Note != before.Note || !slices.Equal(after.StepNotes, before.StepNotes) {
		t.Errorf("the goal after saving = %+v, want the notes in it kept", after)
	}
	path := filepath.Join(dir, "goals", "goal-6", "goal.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := new(goalv1.Goal)
	if err := protojson.Unmarshal(data, m); err != nil {
		t.Fatal(err)
	}
	m.NotesMoved, m.Note = false, "前のバージョンのツールで直したメモ"
	if data, err = protojson.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := goals.MoveNotes(ctx); n != 1 || err != nil {
		t.Errorf("MoveNotes after an old tool edited a goal = %d, %v, want 1", n, err)
	}
	ns, err := notes.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, n := range ns {
		if slices.Contains(n.Links, domain.NoteLink(domain.GoalLink{Goal: "goal-6"})) {
			bodies = append(bodies, n.Body)
		}
	}
	slices.Sort(bodies)
	if want := []string{"前のバージョンのツールで直したメモ", "短いメモ"}; strings.Join(bodies, "|") != strings.Join(want, "|") {
		t.Errorf("the notes of goal-6 = %q, want %q", bodies, want)
	}
}
