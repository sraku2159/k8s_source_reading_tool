// Package domain は kaidoku-dev の中心の型を定義する。
//
// このパッケージと internal/core 配下のほかのパッケージが import するのは、
// 標準ライブラリと internal/core 配下のパッケージだけにする（CLAUDE.md の「構造の決まり」）。
// Delve、client-go、gopls などの型は、外側のパッケージ（internal/adapter 配下）で
// このパッケージの型に変換する。依存の向きは internal/archtest のテストで検査する。
package domain
