//go:build !unix

package local

import (
	"errors"
	"io/fs"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func statSpace(string) (domain.DiskSpace, error) {
	return domain.DiskSpace{}, errors.ErrUnsupported
}

func usageOf(info fs.FileInfo) (bytes int64, id fileID, linked bool) {
	return info.Size(), fileID{}, false
}
