package filingaudit

import (
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"grade-business/internal/wordtext"
)

var certificateSlot = regexp.MustCompile(
	`^(?:0?[0-9]\s*)?(云(?:计算)?|大数据)平台(?:的)?备案证明(?:[：:\s　]+|$)`)

type wordCertificateSlot struct{ technology, location string }

// WordAuditContent 用途 读取旧版或新版 Word 的正文及有定位的内嵌图片。
// 参数 name、source、size 为受控文件，includeData 控制是否读取可送审的图片字节。
// 返回值 原件段落、图片证据及无法解析正文时的错误。
func WordAuditContent(name string, source io.ReaderAt, size int64, includeData bool) ([]Line, []Image, error) {
	var lines []Line
	var pictures []wordtext.EmbeddedPicture
	switch strings.ToLower(path.Ext(name)) {
	case ".doc":
		text, embedded, err := wordtext.DOCWithPictures(source, size, includeData)
		if err != nil {
			return nil, nil, err
		}
		lines, pictures = wordLines(text), embedded
	case ".docx":
		paragraphs, embedded, err := wordtext.DOCXWithPictures(source, size, includeData)
		if err != nil {
			return nil, nil, err
		}
		lines, pictures = structuredWordLines(paragraphs), embedded
	default:
		return nil, nil, wordtext.ErrInvalid
	}
	return lines, locatedWordImages(lines, pictures), nil
}

// locatedWordImages 用途 把 Word 图片的段号映射为原件位置并优先保留证明栏证据。
// 参数 lines 为完整原文，pictures 为已验证的内嵌图片。
// 返回值 带正文位置的图像，支持证明栏仅有内嵌事实的情形。
func locatedWordImages(lines []Line, pictures []wordtext.EmbeddedPicture) []Image {
	if len(pictures) == 0 {
		return nil
	}
	slots := certificateImageSlots(lines)
	var certificates, other []Image
	for _, picture := range pictures {
		index := picture.Paragraph - 1
		if index < 0 || index >= len(lines) {
			continue
		}
		slot := slots[index]
		image := Image{Location: lines[index].Location, MIME: picture.MIME, Data: picture.Data,
			CertificateTechnology: slot.technology, CertificateSlot: slot.location}
		if image.CertificateTechnology != "" {
			certificates = append(certificates, image)
		} else if len(picture.Data) != 0 {
			other = append(other, image)
		}
	}
	return slices.Concat(certificates, other)
}

// certificateImageSlots 用途 将表四证明标题映射到同一栏可容纳图片的段落。
// 参数 lines 为含原件段号及可选表格坐标的 Word 正文。
// 返回值 正文下标与相应证明类别的映射。
func certificateImageSlots(lines []Line) map[int]wordCertificateSlot {
	slots := make(map[int]wordCertificateSlot)
	for i, line := range lines {
		match := certificateSlot.FindStringSubmatch(fieldText(line.Text))
		if match == nil {
			continue
		}
		technology := "cloud"
		if match[1] == "大数据" {
			technology = "bigdata"
		}
		end := certificateSlotEnd(lines, i)
		for index := i; index < end; index++ {
			slots[index] = wordCertificateSlot{technology, line.Location}
		}
	}
	return slots
}

// certificateSlotEnd 用途 划定证明栏，避免后续材料或其他栏的图片混入。
// 参数 lines、start 为完整原文及证明标签位置。
// 返回值 该栏末尾之后的下标。
func certificateSlotEnd(lines []Line, start int) int {
	row, _, structured := strings.Cut(lines[start].Location, " · 列 ")
	end := start + 1
	for end < len(lines) {
		if structured {
			if !strings.HasPrefix(lines[end].Location, row+" · 列 ") {
				break
			}
		} else {
			text := fieldText(lines[end].Text)
			if end-start > 6 || (text != "" && !strings.HasPrefix(text, "附件")) {
				break
			}
		}
		end++
	}
	return end
}
