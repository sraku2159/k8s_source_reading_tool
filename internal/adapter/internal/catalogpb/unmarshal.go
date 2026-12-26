package catalogpb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"sigs.k8s.io/yaml"
)

// FieldError は、定義のファイルのエラーと、エラーのある項目のパス（例: components[2]）。
type FieldError struct {
	Field string
	Err   error
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

// Unmarshal は、定義のファイルの中身 b（YAML か、protobuf の JSON の形）を m に読む。知らない項目、同じ項目の
// 重なり、2つ目以降の YAML の文書はエラーにする（黙って捨てない）。エラーのある項目が分かれば *FieldError を返す。
// 中身のないファイル（コメントだけなど）は、空の m にする。
func Unmarshal(b []byte, m proto.Message) error {
	proto.Reset(m)
	if HasSecondDocument(b) {
		return errors.New("parse yaml: a definition file holds one document, but this one has more")
	}
	j, err := yaml.YAMLToJSONStrict(b)
	if err != nil {
		return fmt.Errorf("parse yaml: %w", err)
	}
	if string(bytes.TrimSpace(j)) == "null" {
		return nil
	}
	if err := protojson.Unmarshal(j, m); err != nil {
		proto.Reset(m)
		return locate(j, m, err)
	}
	return nil
}

// documentStart と documentEnd は、YAML の文書の始まりと終わりの行。行の先頭に書いたものだけが当たるので、字下げされる
// ブロックの文字列の中には出てこない。
var (
	documentStart = regexp.MustCompile(`^---(\s|$)`)
	documentEnd   = regexp.MustCompile(`^\.\.\.(\s|$)`)
)

// HasSecondDocument は、最初の文書（空でもよい）のあとに、別の文書があるかを返す。YAML を読む関数は最初の文書だけを
// 読み、残りを黙って捨てるため。純粋な関数。
func HasSecondDocument(b []byte) bool {
	started, ended := false, false
	for line := range bytes.Lines(bytes.TrimPrefix(b, []byte("\ufeff"))) {
		switch t := bytes.TrimSpace(line); {
		case documentStart.Match(line):
			if started {
				return true
			}
			started = true
		case documentEnd.Match(line):
			started, ended = true, true
		case len(t) == 0 || t[0] == '#' || (!started && line[0] == '%'):
		case ended:
			return true
		default:
			started = true
		}
	}
	return false
}

// protojsonPosition は、protojson のエラーの前置き。JSON に直したあとの位置なので、YAML を書いた人には役に立たない。
// 空白は、protojson がエラーの文に頼らせないためにふつうの空白と NBSP を使い分ける。
var protojsonPosition = regexp.MustCompile(`^proto:[\s\x{a0}]*(syntax error[\s\x{a0}]*)?(\(line \d+:\d+\):[\s\x{a0}]*)?`)

// locate は、protojson が j を m に読めなかったエラー err に、直下の項目か、その並びの何番目かを添える。項目を1つずつ
// 読み直して、読めない最初のもの（項目の名前の順）を探す。見つからなければ、前置きを除いた err を返す。
func locate(j []byte, m proto.Message, err error) error {
	plain := func(err error) error {
		return errors.New(protojsonPosition.ReplaceAllString(err.Error(), ""))
	}
	read := func(key string, v json.RawMessage) error {
		one, err := json.Marshal(map[string]json.RawMessage{key: v})
		if err != nil {
			return err
		}
		return protojson.Unmarshal(one, m.ProtoReflect().New().Interface())
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(j, &top) != nil {
		return plain(err)
	}
	for _, key := range slices.Sorted(maps.Keys(top)) {
		keyErr := read(key, top[key])
		if keyErr == nil {
			continue
		}
		var items []json.RawMessage
		if json.Unmarshal(top[key], &items) == nil && read(key, json.RawMessage("[]")) == nil {
			for i, item := range items {
				list, err := json.Marshal([]json.RawMessage{item})
				if err != nil {
					return plain(keyErr)
				}
				if itemErr := read(key, list); itemErr != nil {
					return &FieldError{Field: fmt.Sprintf("%s[%d]", key, i), Err: plain(itemErr)}
				}
			}
		}
		return &FieldError{Field: key, Err: plain(keyErr)}
	}
	return plain(err)
}
