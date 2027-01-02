package git

import "time"

// SetFirstRetry は、残りの履歴の取り込みに最初に失敗してから、もう一度始めるまでの時間を変える。
func SetFirstRetry(f *Fetcher, d time.Duration) { f.later.firstRetry = d }
