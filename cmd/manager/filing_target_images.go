package main

import (
	"io"
	"slices"

	"grade-business/internal/filingaudit"
)

// readTargetVisionImages 用途 在预提取期间将特定的可见整图绑定到其真实 Word 段落。
// 参数 doc、source、size 为唯一材料范围及解析时打开的 DOCX。
// 返回值 最多两张结构清晰的候选图。此处只在本地读取，外发由批次授权控制。
func readTargetVisionImages(doc filingaudit.Document, source io.ReaderAt, size int64) []filingaudit.Image {
	var images []filingaudit.Image
	for _, line := range doc.Lines {
		for _, name := range line.WordImages {
			image, ok := readTargetVisionImage(doc, line, name, source, size)
			if ok {
				images = append(images, image)
			}
			if len(images) == 2 {
				return images
			}
		}
	}
	return images
}

// readTargetVisionImage 用途 只从报告拓扑段和备案表表四云证明栏读取可唯一确认的媒体。
// 参数 doc、line、name、source、size 为目标材料、真实行、图像关系及同版 Word 字节。
// 返回值 原图和归属。普通附件图像、未渲染图像和歧义位置均不作为候选。
func readTargetVisionImage(doc filingaudit.Document, line filingaudit.Line, name string,
	source io.ReaderAt, size int64,
) (filingaudit.Image, bool) {
	rule, tech := "", ""
	switch {
	case doc.Kind == "classification_report" && slices.Contains(line.TopologyImages, name) &&
		filingaudit.FilingTopologyImageLocation(doc.Lines, name) == line.Location:
		rule = "assets"
	case doc.Kind == "filing_form" && slices.Contains(line.CertificateImages, name):
		var location string
		tech, location = filingaudit.FilingCertificateImageLocation(doc.Lines, name)
		if tech == "cloud" && location == line.Location {
			rule = "filing_certificate"
		}
	}
	if rule == "" || line.Location == "" {
		return filingaudit.Image{}, false
	}
	image, ok := filingaudit.FilingWordImage(source, size, name)
	if ok {
		image.RuleID, image.CertificateTechnology, image.Topology = rule, tech, rule == "assets"
		image.Location = line.Location + " · " + image.Location
	}
	return image, ok
}
