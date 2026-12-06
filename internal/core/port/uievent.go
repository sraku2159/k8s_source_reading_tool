package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// EventPublisher は UI へのイベントの配信。中心のパッケージはイベントを出すだけにし、
// ブラウザへ届ける方式（Server-Sent Events、のちに WebSocket など）は外側の実装にする。
// 配信の方式ごとに、順序、取りこぼしたときの続きからの受け取り、1秒以内の到達を契約テストで確かめる。
type EventPublisher interface {
	// Publish はイベントに番号を振って配信し、振った番号を返す。番号は1から増える。
	Publish(ctx context.Context, kind domain.UIEventKind, data []byte) (domain.UIEventID, error)
}
