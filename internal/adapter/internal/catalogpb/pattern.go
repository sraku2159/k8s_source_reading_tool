package catalogpb

import (
	"fmt"
	"regexp"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// maxPatternLength は、定義に書く正規表現の長さの上限（domain.Condition の matches と同じ）。
const maxPatternLength = 512

// Pattern は、定義に書いた正規表現（RE2）を読む。空のもの、長すぎるもの、値を取り出すかっこがちょうど1つでないものはエラーにする。
func Pattern(s string) (*regexp.Regexp, error) {
	if s == "" || len(s) > maxPatternLength {
		return nil, fmt.Errorf("pattern must be 1 to %d bytes long, got %d: %w", maxPatternLength, len(s), domain.ErrInvalidArgument)
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, fmt.Errorf("pattern: %w: %w", err, domain.ErrInvalidArgument)
	}
	if re.NumSubexp() != 1 {
		return nil, fmt.Errorf("pattern %q needs exactly one group around the version, got %d: %w", s, re.NumSubexp(), domain.ErrInvalidArgument)
	}
	return re, nil
}
