package usecase_test

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func TestHistoryDownloadsKeepsTheLastStateOfEachRepository(t *testing.T) {
	var h usecase.HistoryDownloads
	if got := h.View(); len(got) != 0 {
		t.Errorf("View() = %v before any download", got)
	}
	for _, d := range []domain.HistoryDownload{
		{Location: "k", State: domain.HistoryWaiting},
		{Location: "e", State: domain.HistoryDownloading},
		{Location: "k", State: domain.HistoryDownloading},
		{Location: "gone", State: domain.HistoryDownloading},
		{Location: "gone", State: domain.HistoryStopped},
	} {
		h.Report(d)
	}
	want := []domain.HistoryDownload{{Location: "e", State: domain.HistoryDownloading}, {Location: "k", State: domain.HistoryDownloading}}
	if got := h.View(); !reflect.DeepEqual(got, want) {
		t.Errorf("View() = %v, want %v", got, want)
	}
}
