package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/reportextract"
)

// filingVisionImage 用途为读取批准区域指定的本地 PDF 物理页或 DOCX 内嵌图。
// 参数 ctx、name、source、size、region 为调用期限、原件及其经过校验的读取范围。
// 返回值 有界原件图像和能否读取的状态。
func filingVisionImage(ctx context.Context, name string, source io.ReaderAt, size int64,
	region filingaudit.VisionRegion,
) (filingaudit.Image, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return reportextract.FilingPDFPageImage(ctx, io.NewSectionReader(source, 0, size), region.PDFPage)
	case ".docx":
		return filingaudit.FilingWordImage(source, size, region.WordImage)
	default:
		return filingaudit.Image{}, false
	}
}
