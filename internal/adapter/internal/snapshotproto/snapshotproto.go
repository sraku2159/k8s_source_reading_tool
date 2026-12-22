// Package snapshotproto は、スナップショットの目録（domain.Snapshot）とダンプを、api/agent/v1 のメッセージに変換する。
// エージェントの API（agent/agentrpc）と、コンテナに残す目録のファイル（agent）で同じ形を使う
// （docs/decisions/0012-portable-formats.md）。どれも入力だけで決まる関数。
package snapshotproto

import (
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

// DumpToProto は、1つのコンポーネントのダンプを変換する。
func DumpToProto(d domain.ComponentDump) *agentv1.ComponentDump {
	return &agentv1.ComponentDump{Component: string(d.Component), Pid: int64(d.PID), Size: d.Size, DiskUsage: d.DiskUsage, Missing: d.Missing}
}

// DumpFromProto は DumpToProto の逆。
func DumpFromProto(d *agentv1.ComponentDump) domain.ComponentDump {
	return domain.ComponentDump{Component: domain.ComponentName(d.GetComponent()), PID: int(d.GetPid()), Size: d.GetSize(), DiskUsage: d.GetDiskUsage(), Missing: d.GetMissing()}
}

// RecordToProto は、取り終えたスナップショットの目録を変換する。
func RecordToProto(s domain.Snapshot) *agentv1.SnapshotRecord {
	return &agentv1.SnapshotRecord{
		Id:      string(s.ID),
		TakenAt: commonproto.TimeToProto(s.TakenAt),
		Paused:  durationpb.New(s.Paused),
		Dumps:   commonproto.Map(s.Dumps, DumpToProto),
	}
}

// RecordFromProto は RecordToProto の逆。
func RecordFromProto(r *agentv1.SnapshotRecord) domain.Snapshot {
	return domain.Snapshot{
		ID:      domain.SnapshotID(r.GetId()),
		TakenAt: commonproto.TimeFromProto(r.GetTakenAt()),
		Paused:  r.GetPaused().AsDuration(),
		Dumps:   commonproto.Map(r.GetDumps(), DumpFromProto),
	}
}
