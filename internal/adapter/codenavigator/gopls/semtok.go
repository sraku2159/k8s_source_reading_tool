package gopls

import (
	"context"
	"fmt"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 語の種類（domain.SourceTokenKind）は gopls の semantic tokens から作る（docs/decisions/0034-source-token-colors.md）。
// gopls は、initialize で知らせた種類と修飾子だけを返し、返す値の意味（何番目が何か）は initialize の応答の legend で
// 知らせる。種類の名前は gopls v0.24.0 の internal/protocol/semtok/semtok.go のもの。

var _ port.TokenClassifier = (*Navigator)(nil)

// semanticTokenTypes は、gopls に返してほしい種類。operator と macro は色を付けないので頼まない。
var semanticTokenTypes = []string{
	"keyword", "comment", "string", "number", "namespace", "type", "typeParameter", "parameter",
	"variable", "property", "function", "method", "label",
}

// semanticTokenModifiers は、gopls に返してほしい修飾子。variable を定数、パッケージの変数、ローカル変数に分けるのに使う。
var semanticTokenModifiers = []string{"readonly", "static"}

// semanticTokensCapability は、initialize で知らせる textDocument.semanticTokens。複数行の語と重なる語には
// 対応しないと伝え、gopls にコメントや文字列を行ごとに分けて返させる。
func semanticTokensCapability() map[string]any {
	return map[string]any{
		"requests":                map[string]any{"full": true, "range": true},
		"tokenTypes":              semanticTokenTypes,
		"tokenModifiers":          semanticTokenModifiers,
		"formats":                 []string{"relative"},
		"multilineTokenSupport":   false,
		"overlappingTokenSupport": false,
	}
}

// semanticLegend は、gopls が initialize の応答で知らせた、返す値の意味。
type semanticLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

// kindOf は、gopls の種類 typ と修飾子 mods から、語の種類を決める。色を付けない種類は ok を false にする。
func kindOf(typ string, mods map[string]bool) (domain.SourceTokenKind, bool) {
	switch typ {
	case "keyword":
		return domain.SourceTokenKeyword, true
	case "comment":
		return domain.SourceTokenComment, true
	case "string":
		return domain.SourceTokenString, true
	case "number":
		return domain.SourceTokenNumber, true
	case "namespace":
		return domain.SourceTokenPackage, true
	case "type":
		return domain.SourceTokenType, true
	case "typeParameter":
		return domain.SourceTokenTypeParameter, true
	case "parameter":
		return domain.SourceTokenParameter, true
	case "variable":
		switch {
		case mods["readonly"]:
			return domain.SourceTokenConstant, true
		case mods["static"]:
			return domain.SourceTokenPackageVariable, true
		default:
			return domain.SourceTokenLocalVariable, true
		}
	case "property":
		return domain.SourceTokenField, true
	case "function":
		return domain.SourceTokenFunction, true
	case "method":
		return domain.SourceTokenMethod, true
	case "label":
		return domain.SourceTokenLabel, true
	}
	return 0, false
}

// decodeSemanticTokens は、gopls が返した data（5つずつの相対の値）を、text の語にする。encoding は位置の数え方
// （utf-8 か utf-16）。色を付けない種類、legend にない値、行の外にはみ出す語、前の語と重なる語は捨てる。結果は
// domain.CheckSourceTokens を満たす。
func decodeSemanticTokens(data []uint32, legend semanticLegend, text, encoding string) []domain.SourceToken {
	var (
		out        []domain.SourceToken
		line, char int // 0 から数える、前の語の行と位置
	)
	for i := 0; i+4 < len(data); i += 5 {
		deltaLine, deltaChar, length, typ, modBits := int(data[i]), int(data[i+1]), int(data[i+2]), int(data[i+3]), data[i+4]
		if deltaLine > 0 {
			line, char = line+deltaLine, deltaChar
		} else {
			char += deltaChar
		}
		if typ >= len(legend.TokenTypes) {
			continue
		}
		kind, ok := kindOf(legend.TokenTypes[typ], modifiers(modBits, legend.TokenModifiers))
		if !ok {
			continue
		}
		t, ok := byteToken(text, encoding, line, char, length, kind)
		if !ok || !follows(out, t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// modifiers は、修飾子のビット bits を、legend の名前の集まりにする。
func modifiers(bits uint32, names []string) map[string]bool {
	mods := map[string]bool{}
	for i, n := range names {
		if i < 32 && bits&(1<<i) != 0 {
			mods[n] = true
		}
	}
	return mods
}

// byteToken は、0 から数える行 line の位置 char から length の語を、1 から数えるバイトの列の語にする。行の外に
// はみ出すときは ok を false にする。
func byteToken(text, encoding string, line, char, length int, kind domain.SourceTokenKind) (domain.SourceToken, bool) {
	l, err := lineText(text, line+1)
	if err != nil || length < 1 {
		return domain.SourceToken{}, false
	}
	start, end := char+1, char+length+1 // 1 から数えるバイトの列（utf-8 のとき）
	if encoding == "utf-16" {
		if start, err = utf16ToByteColumn(text, line+1, char); err != nil {
			return domain.SourceToken{}, false
		}
		if end, err = utf16ToByteColumn(text, line+1, char+length); err != nil {
			return domain.SourceToken{}, false
		}
	}
	if start < 1 || end <= start || end-1 > len(l) {
		return domain.SourceToken{}, false
	}
	return domain.SourceToken{Line: line + 1, Column: start, Length: end - start, Kind: kind}, true
}

// follows は、t が out の最後の語より後ろにあり、重ならないこと。
func follows(out []domain.SourceToken, t domain.SourceToken) bool {
	if len(out) == 0 {
		return true
	}
	p := out[len(out)-1]
	return p.Line < t.Line || (p.Line == t.Line && p.End() <= t.Column)
}

// maxSemanticBytes は、gopls が1回の要求で語を返す中身の上限（gopls v0.24.0 の internal/golang/semtok.go の maxFullFileSize）。
const maxSemanticBytes = 100_000

// lineRange は、0 から数える行の範囲 [start, end)。
type lineRange struct{ start, end int }

// semanticRanges は、text の行を前から順に、それぞれ max バイトまでの範囲に分ける。1行だけで max を超える行は、その行だけの範囲にする。
func semanticRanges(text string, max int) []lineRange {
	var (
		out   []lineRange
		start int
		size  int
	)
	lines := strings.SplitAfter(text, "\n")
	for i, l := range lines {
		if size > 0 && size+len(l) > max {
			out = append(out, lineRange{start, i})
			start, size = i, 0
		}
		size += len(l)
	}
	return append(out, lineRange{start, len(lines)})
}

// Tokens は port.TokenClassifier を満たす。gopls の textDocument/semanticTokens で、ファイル全体の語を返す。gopls の上限を
// 超える大きいファイル（標準ライブラリの net/http/server.go など）は、行の範囲に分けて聞く。
// SetContent で渡したファイルは、渡した中身で数える。
func (n *Navigator) Tokens(ctx context.Context, path string) ([]domain.SourceToken, error) {
	abs, err := n.readable(path)
	if err != nil {
		return nil, err
	}
	s, err := n.ready(ctx)
	if err != nil {
		return nil, err
	}
	uri, text, err := s.open(abs)
	if err != nil {
		return nil, err
	}
	document := map[string]any{"uri": uri}
	if len(text) <= maxSemanticBytes {
		return s.semanticTokens(ctx, "textDocument/semanticTokens/full", map[string]any{"textDocument": document}, path, text)
	}
	var out []domain.SourceToken
	for _, r := range semanticRanges(text, maxSemanticBytes) {
		// 範囲の終わりの行がファイルの行の数を超えるときは、gopls がファイルの終わりとみなす。
		rng := map[string]any{"start": lspPosition{Line: r.start}, "end": lspPosition{Line: r.end}}
		tokens, err := s.semanticTokens(ctx, "textDocument/semanticTokens/range", map[string]any{"textDocument": document, "range": rng}, path, text)
		if err != nil {
			return nil, err
		}
		out = append(out, tokens...)
	}
	return out, nil
}

// semanticTokens は、method の要求を送り、ファイル path（中身は text）の語を返す。
func (s *session) semanticTokens(ctx context.Context, method string, params map[string]any, path, text string) ([]domain.SourceToken, error) {
	var res struct {
		Data []uint32 `json:"data"`
	}
	if err := s.conn.call(ctx, method, params, &res); err != nil {
		return nil, fmt.Errorf("gopls: semantic tokens of %s: %w", path, err)
	}
	return decodeSemanticTokens(res.Data, s.legend, text, s.encoding), nil
}
