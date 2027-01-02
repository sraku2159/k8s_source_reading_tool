package httpapi_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	notestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/notestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) noteClient() uiv1connect.NoteServiceClient {
	return uiv1connect.NewNoteServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

func newNoteClient(t *testing.T, now time.Time) uiv1connect.NoteServiceClient {
	t.Helper()
	store := notestorefake.New()
	store.Now = func() time.Time { return now }
	notes, err := usecase.NewNotes(store)
	if err != nil {
		t.Fatal(err)
	}
	return newFixtureWith(t, nil, func(c *httpapi.Config) { c.Notes = notes }).noteClient()
}

// 残したメモが、すべての種類の付いている先を保ったまま一覧に出て、直せて、消せる。
func TestNoteService(t *testing.T) {
	now := time.Date(2027, 1, 3, 10, 0, 0, 0, time.UTC)
	client := newNoteClient(t, now)
	ctx := t.Context()
	links := []*uiv1.NoteLink{
		{Target: &uiv1.NoteLink_Goal{Goal: &uiv1.NoteGoalLink{GoalId: "goal-1"}}},
		{Target: &uiv1.NoteLink_Subgoal{Subgoal: &uiv1.NoteSubgoalLink{GoalId: "goal-1", SubgoalId: "sg-1"}}},
		{Target: &uiv1.NoteLink_Step{Step: &uiv1.NoteStepLink{TraceId: "t1", StepId: "s1"}}},
		{Target: &uiv1.NoteLink_Code{Code: &uiv1.NoteCodeLink{
			Source: "kubernetes", Commit: "abc", Ref: "v1.38.0", File: "pkg/a.go", Line: 3, Function: "a.F", Text: "\tx := 1",
		}}},
	}
	created, err := client.CreateNote(ctx, connect.NewRequest(&uiv1.CreateNoteRequest{Note: &uiv1.Note{Id: "ignored", Body: "ここ", Links: links}}))
	if err != nil {
		t.Fatal(err)
	}
	got := created.Msg.GetNote()
	if got.GetId() == "" || got.GetId() == "ignored" || got.GetRevision() == "" {
		t.Fatalf("CreateNote = %v, want a new ID and a revision", got)
	}
	want := &uiv1.Note{
		Id: got.GetId(), Body: "ここ", Links: links, Revision: got.GetRevision(),
		CreatedAt: timestamppb.New(now), UpdatedAt: timestamppb.New(now),
	}
	if !proto.Equal(got, want) {
		t.Errorf("CreateNote = %v, want %v", got, want)
	}
	list := func() *uiv1.ListNotesResponse {
		t.Helper()
		res, err := client.ListNotes(ctx, connect.NewRequest(&uiv1.ListNotesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if w := (&uiv1.ListNotesResponse{Notes: []*uiv1.Note{want}}); !proto.Equal(list(), w) {
		t.Errorf("ListNotes = %v, want %v", list(), w)
	}

	edited := &uiv1.Note{Id: want.GetId(), Body: "直した", Links: links[3:]}
	updated, err := client.UpdateNote(ctx, connect.NewRequest(&uiv1.UpdateNoteRequest{Note: edited, Revision: want.GetRevision()}))
	if err != nil {
		t.Fatal(err)
	}
	if n := updated.Msg.GetNote(); n.GetBody() != "直した" || len(n.GetLinks()) != 1 || n.GetRevision() == want.GetRevision() {
		t.Errorf("UpdateNote = %v, want the edited note with another revision", n)
	}
	// 直す前に読んだバージョンでは（別のタブのつもり）、書き換えない。
	_, err = client.UpdateNote(ctx, connect.NewRequest(&uiv1.UpdateNoteRequest{Note: want, Revision: want.GetRevision()}))
	if connect.CodeOf(err) != connect.CodeAborted || list().GetNotes()[0].GetBody() != "直した" {
		t.Errorf("UpdateNote with an old revision = %v, want aborted and the note unchanged", err)
	}
	if _, err := client.DeleteNote(ctx, connect.NewRequest(&uiv1.DeleteNoteRequest{Id: want.GetId()})); err != nil {
		t.Fatal(err)
	}
	if ns := list().GetNotes(); len(ns) != 0 {
		t.Errorf("ListNotes after DeleteNote = %v, want none", ns)
	}
}

func TestNoteServiceErrors(t *testing.T) {
	client := newNoteClient(t, time.Now())
	ctx := t.Context()
	create := func(n *uiv1.Note) error {
		_, err := client.CreateNote(ctx, connect.NewRequest(&uiv1.CreateNoteRequest{Note: n}))
		return err
	}
	update := func(n *uiv1.Note, rev string) error {
		_, err := client.UpdateNote(ctx, connect.NewRequest(&uiv1.UpdateNoteRequest{Note: n, Revision: rev}))
		return err
	}
	remove := func(id string) error {
		_, err := client.DeleteNote(ctx, connect.NewRequest(&uiv1.DeleteNoteRequest{Id: id}))
		return err
	}
	for name, tc := range map[string]struct {
		err  error
		want connect.Code
	}{
		"no body":                    {create(&uiv1.Note{Body: " "}), connect.CodeInvalidArgument},
		"link without target":        {create(&uiv1.Note{Body: "a", Links: []*uiv1.NoteLink{{}}}), connect.CodeInvalidArgument},
		"update without ID":          {update(&uiv1.Note{Body: "a"}, "r"), connect.CodeInvalidArgument},
		"update without revision":    {update(&uiv1.Note{Id: "n", Body: "a"}, ""), connect.CodeInvalidArgument},
		"update link without target": {update(&uiv1.Note{Id: "n", Body: "a", Links: []*uiv1.NoteLink{{}}}, "r"), connect.CodeInvalidArgument},
		"update of an unknown note":  {update(&uiv1.Note{Id: "n", Body: "a"}, "r"), connect.CodeNotFound},
		"delete without ID":          {remove(""), connect.CodeInvalidArgument},
		"delete of an unknown note":  {remove("n"), connect.CodeNotFound},
	} {
		if got := connect.CodeOf(tc.err); got != tc.want {
			t.Errorf("%s: %v, want %v", name, tc.err, tc.want)
		}
	}

	none := newFixtureWith(t, nil, func(*httpapi.Config) {}).noteClient()
	_, listed := none.ListNotes(ctx, connect.NewRequest(&uiv1.ListNotesRequest{}))
	_, created := none.CreateNote(ctx, connect.NewRequest(&uiv1.CreateNoteRequest{Note: &uiv1.Note{Body: "a"}}))
	_, updated := none.UpdateNote(ctx, connect.NewRequest(&uiv1.UpdateNoteRequest{Note: &uiv1.Note{Id: "n", Body: "a"}, Revision: "r"}))
	_, deleted := none.DeleteNote(ctx, connect.NewRequest(&uiv1.DeleteNoteRequest{Id: "n"}))
	for i, err := range []error{listed, created, updated, deleted} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("call %d without a note store = %v, want failed_precondition", i, err)
		}
	}
}
