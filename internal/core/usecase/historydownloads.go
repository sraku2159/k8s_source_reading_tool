package usecase

import (
	"cmp"
	"maps"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// HistoryDownloads は、リポジトリごとの、残りの履歴のダウンロードの状態（domain.HistoryDownload）。ソースを取得する実装が記録し、画面の
// API が読む。メモリだけに保存する。ゼロ値で使える。
type HistoryDownloads struct {
	mu         sync.Mutex
	byLocation map[string]domain.HistoryDownload
}

// Report は、状態 d を記録する。domain.HistoryStopped なら、そのリポジトリの記録を消す。
func (h *HistoryDownloads) Report(d domain.HistoryDownload) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.State == domain.HistoryStopped {
		delete(h.byLocation, d.Location)
		return
	}
	if h.byLocation == nil {
		h.byLocation = map[string]domain.HistoryDownload{}
	}
	h.byLocation[d.Location] = d
}

// View は、終わっていないダウンロードを、リポジトリの場所の順に返す。
func (h *HistoryDownloads) View() []domain.HistoryDownload {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.SortedFunc(maps.Values(h.byLocation), func(a, b domain.HistoryDownload) int { return cmp.Compare(a.Location, b.Location) })
}
