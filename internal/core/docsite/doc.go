// Package docsite は、公式ドキュメント（kubernetes/website）のページを、説明パネルの「使い方」のタブで読める形にする。
// ページの本文を画面が描ける Markdown に直し（Site.Markdown）、名前が出てくるページを探して並べる（Query.Search）。
//
// Hugo と Jekyll の書き方の読み方は、ここに置く。どれもファイルの中身を受け取って値を返す計算で、I/O は持たない。ファイルの
// 置き場所とショートコードの名前は、domain.DocsFormat で受け取る。
package docsite
