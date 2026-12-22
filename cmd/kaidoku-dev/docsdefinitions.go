package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"

// docsDefinitions は、外から置き換えることのできる、公式ドキュメントの読み方。取り出し元（docsSources）と「使い方」のタブの
// ユースケース（usecase.UsageDocs）が同じ読み方を使う。
var docsDefinitions = registerDefinitions(docsformat.Kind())
