package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// 中心のパッケージが encoding/json で作るイベントの data は、api/ui/v1 のメッセージの protojson の形と
// 項目名がそろっている（UIEvent.data の決まり）。知らない項目があれば protojson は断るので、名前のずれに気づける。
func TestEventDataMatchesProtoMessages(t *testing.T) {
	at := time.Date(2026, 12, 13, 19, 0, 0, 500, time.FixedZone("JST", 9*60*60))
	cases := []struct {
		name string
		v    any
		into proto.Message
		want proto.Message
	}{
		{
			name: "component-state",
			v: usecase.ComponentStateEvent{Component: "etcd", State: "build-failed", Process: "stopped", Build: "failed",
				BuildError: "exit 1", Time: at, Reason: "build"},
			into: &uiv1.ComponentState{},
			want: &uiv1.ComponentState{Component: "etcd", State: "build-failed", Process: "stopped", Build: "failed",
				BuildError: "exit 1", Time: timestamppb.New(at), Reason: "build"},
		},
		{
			name: "cluster-progress",
			v:    usecase.ProgressEvent{Step: usecase.StepBuild, Target: "kube-apiserver", Status: usecase.StatusFailed, Error: "boom"},
			into: &uiv1.ClusterProgress{},
			want: &uiv1.ClusterProgress{Step: "build", Target: "kube-apiserver", Status: "failed", Error: "boom"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := json.Marshal(c.v)
			if err != nil {
				t.Fatal(err)
			}
			if err := protojson.Unmarshal(data, c.into); err != nil {
				t.Fatalf("protojson cannot read %s: %v", data, err)
			}
			if !proto.Equal(c.into, c.want) {
				t.Errorf("got %v, want %v", c.into, c.want)
			}
		})
	}
}
