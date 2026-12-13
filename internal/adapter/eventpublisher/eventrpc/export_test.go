package eventrpc

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// Cursor は、p が id のイベントに付ける id（WatchEventsRequest.after に渡す値）を返す。テストだけで使う。
func Cursor(p *Publisher, id domain.UIEventID) string { return p.cursor(id) }
