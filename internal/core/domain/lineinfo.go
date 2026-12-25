package domain

import "time"

// KEP は Kubernetes Enhancement Proposal。
type KEP struct {
	Number int
	Title  string
	URL    string
}

// PullRequest は、行を変更した PR。
type PullRequest struct {
	Number   int
	Title    string
	URL      string
	MergedAt time.Time
	KEPs     []KEP
}

// DocLink は公式ドキュメントへのリンク。
type DocLink struct {
	Title string
	URL   string
}

// LineInfo は、ソースコードの1行の周辺情報。
type LineInfo struct {
	PullRequests []PullRequest
	Docs         []DocLink
	// KEPsSkipped は、PR に書かれた KEP を調べていないこと（取得元が PR の本文を読めないとき）。false で KEPs が空の
	// PR には、KEP が書かれていない。
	KEPsSkipped bool
}

// FeatureStage は feature gate の段階。
type FeatureStage string

const (
	StageAlpha      FeatureStage = "alpha"
	StageBeta       FeatureStage = "beta"
	StageGA         FeatureStage = "ga"
	StageDeprecated FeatureStage = "deprecated"
)

// Valid は段階が既知の値かを返す。
func (s FeatureStage) Valid() bool {
	switch s {
	case StageAlpha, StageBeta, StageGA, StageDeprecated:
		return true
	}
	return false
}

// FeatureGate は、参照先での feature gate の定義。
type FeatureGate struct {
	Name          string
	Default       bool
	Stage         FeatureStage
	LockToDefault bool
	KEP           *KEP
	// Definition は、参照先で feature gate の名前を定義した位置（名前の const の宣言の識別子）。File はリポジトリからの
	// 相対パス。分からなければゼロ値。
	Definition Position
}

// FlagDoc は設定値の説明。
type FlagDoc struct {
	Name        string
	Type        string
	Default     string
	Description string
	Section     string
}

// Language は言語のコード（BCP 47 の言語の部分）。
type Language string

const (
	LanguageJapanese Language = "ja"
	LanguageEnglish  Language = "en"
)

// Translation は翻訳した文と翻訳元の文。
type Translation struct {
	Source string
	Text   string
	From   Language
	To     Language
}
