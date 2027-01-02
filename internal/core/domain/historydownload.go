package domain

import "time"

// HistoryDownloadState は、残りの履歴のダウンロードの段階。
type HistoryDownloadState string

const (
	// HistoryWaiting は、クラスタの操作が終わるのを待っていること。
	HistoryWaiting HistoryDownloadState = "waiting"
	// HistoryDownloading は、ダウンロードしていること。
	HistoryDownloading HistoryDownloadState = "downloading"
	// HistoryRetrying は、失敗したので、RetryAt にもう一度始めること。
	HistoryRetrying HistoryDownloadState = "retrying"
	// HistoryStopped は、終わったか、取りやめたこと。
	HistoryStopped HistoryDownloadState = "stopped"
)

// HistoryDownload は、起動に使うバージョンだけを先に取り込んだリポジトリの、残りの履歴のダウンロードの状態。残りの履歴がそろうまで、
// 行を変更した PR の履歴は読めない（ErrHistoryIncomplete）。
type HistoryDownload struct {
	// Location は、リポジトリの場所。URL のユーザー情報は *** にしてある。
	Location string
	State    HistoryDownloadState
	// Output は、コマンドの最後の進み具合。まだ届いていなければ nil。
	Output *CommandOutput
	// Error と RetryAt は、HistoryRetrying のときの、失敗の理由と、次に始める時刻。
	Error   string
	RetryAt time.Time
}
