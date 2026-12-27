package httpapi

import (
	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// unreadableToProto は、一覧に入れられなかったもの1つを画面に渡す形にする。一覧の API はどれも、読めたものと一緒に返す。
func unreadableToProto(u domain.Unreadable) *uiv1.Unreadable {
	return &uiv1.Unreadable{Kind: string(u.Kind), Id: u.ID, Path: u.Path, Error: u.Err.Error()}
}

// addUnreadable は、読めなかったもの items をエラー ce の詳細に付ける。1つを読む API（GetTrace など）のエラーでも、画面が一覧と
// 同じ知らせ（種類、ID、場所、理由）を出せるように。
func addUnreadable(ce *connect.Error, items []domain.Unreadable) {
	for _, u := range items {
		if d, err := connect.NewErrorDetail(unreadableToProto(u)); err == nil {
			ce.AddDetail(d)
		}
	}
}
