package httpapi

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// unreadableToProto は、一覧に入れられなかったもの1つを画面に渡す形にする。一覧の API はどれも、読めたものと一緒に返す。
func unreadableToProto(u domain.Unreadable) *uiv1.Unreadable {
	return &uiv1.Unreadable{Kind: string(u.Kind), Id: u.ID, Path: u.Path, Error: u.Err.Error()}
}
