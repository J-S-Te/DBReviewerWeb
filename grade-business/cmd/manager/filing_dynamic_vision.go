package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"grade-business/internal/filingaudit"
	"grade-business/internal/reportextract"
	"grade-business/internal/wordtext"
)

// prepareFilingImageEvidence 用途 预提取指定原件的本机章印与获准时可发送的动态目标图。
// 参数 ctx、doc、format、source、size 为材料及字节输入，dynamic 为视觉开关，whole 表示整份原件归属明确。
// 返回值 无，未能可靠定位或未完成脱敏的候选保留待核。
func prepareFilingImageEvidence(ctx context.Context, doc *filingaudit.Document, format string,
	source io.ReaderAt, size int64, dynamic, whole bool,
) {
	if doc.Kind != "filing_form" && doc.Kind != "classification_report" {
		return
	}
	var pdf io.ReadSeeker
	if whole && filingaudit.IsPDFSealMaterial(doc.FileName) && format == ".pdf" {
		pdf = io.NewSectionReader(source, 0, size)
		doc.SealObservations = readFilingSealPages(ctx, pdf, filingaudit.SealTargetPage(*doc))
	}
	if !dynamic {
		slog.Info("备案动态视觉跳过", "attachmentId", doc.AttachmentID, "reason", "视觉开关或视觉模型未启用")
		return
	}
	// 先在本机完成图片提取与脱敏，解决预提取阶段尚无用户授权时图片丢失；
	// 是否外发仍由 runTargetVision 的 TargetImagesAuthorized 严格决定。
	authorized := filingaudit.TargetImagesAuthorized(ctx)
	if !authorized {
		slog.Info("备案动态视觉仅本地提取", "attachmentId", doc.AttachmentID,
			"reason", "缺少用户整图外发授权，保留本机脱敏结果不发送")
	}
	if format == ".docx" {
		doc.TargetImages = readTargetVisionImages(*doc, source, size)
	}
	if len(doc.TargetImages) == 0 && whole && format == ".docx" && doc.Kind == "classification_report" {
		_, _, legacy := wordtext.OriginalWordSource(source, size)
		if legacy || slices.ContainsFunc(doc.Lines, func(line filingaudit.Line) bool { return filingTopologyCaption(line.Text) }) {
			if file, cleanup, err := wordtext.RenderWordPDF(ctx, source, size); err == nil {
				defer cleanup()
				pdf = file
			}
		}
	}
	if len(doc.TargetImages) == 0 && pdf != nil && doc.Kind == "classification_report" {
		doc.TargetImages = filingTopologyPDFImage(ctx, pdf, format == ".pdf", *doc)
	}
	slog.Info("备案动态视觉任务", "attachmentId", doc.AttachmentID, "format", format,
		"extracted", len(doc.TargetImages), "includeImages", dynamic)
	var safe []filingaudit.Image
	for _, candidate := range doc.TargetImages {
		if doc.HasApprovedImageRegion(candidate) {
			continue
		}
		original := sha256.Sum256(candidate.Data)
		raster, masked, err := reportextract.RedactFilingImage(ctx, candidate.Data)
		slog.Info("备案动态视觉取证", "attachmentId", doc.AttachmentID,
			"rule", candidate.RuleID, "location", candidate.Location, "maskedRegions", masked, "ready", err == nil)
		if err != nil {
			doc.VisualGaps = append(doc.VisualGaps, filingaudit.CoverageGap{
				Location: candidate.Location, SubcheckRuleID: candidate.RuleID, SubcheckKey: "image_extraction",
				Reason: "本机未能完成图像脱敏，未发送视觉模型，请核对原图。",
			})
			continue
		}
		candidate.OCRImageDigest = fmt.Sprintf("%x", original)
		candidate.MIME, candidate.Data, candidate.PixelRedacted = "image/png", raster, true
		candidate.Dynamic, candidate.MaskedRegions = true, masked
		safe = append(safe, candidate)
	}
	doc.TargetImages = safe
	slog.Info("备案动态视觉完成", "attachmentId", doc.AttachmentID, "ready", len(safe))
}

// readFilingSealPages 用途 在封面、报告落款页或末尾的有限物理页做本机红章核验。
// 参数 ctx、pdf、target 为读取任务、受控版式与已定位的签章页。
// 返回值 真实页码、坐标及印文识别信息。
func readFilingSealPages(ctx context.Context, pdf io.ReadSeeker, target int) []filingaudit.SealObservation {
	var observations []filingaudit.SealObservation
	for _, picture := range reportextract.FilingPDFImages(ctx, pdf, target) {
		page := filingImagePage(picture.Location)
		started := time.Now()
		text, box, ok := reportextract.FilingRedSeal(ctx, picture.Data)
		if ok {
			observations = append(observations, filingaudit.SealObservation{Page: page, Text: text,
				BBox: box, DurationMS: time.Since(started).Milliseconds()})
		}
	}
	return observations
}

// filingImagePage 用途 读取内部物理页定位的页码。
// 参数 location 为转换器生成的原始页标签。
// 返回值 1 起页码，无法确认为 0。
func filingImagePage(location string) int {
	fields := strings.Fields(location)
	if len(fields) != 3 || fields[0] != "第" || fields[2] != "页" {
		return 0
	}
	page, _ := strconv.Atoi(fields[1])
	return page
}

// filingTopologyPDFImage 用途 在取证额度内逐页提取有明确图题的 PDF 拓扑图。
// 参数 ctx、pdf、nativePDF、doc 为任务、PDF 内容、是否为真正的 PDF 附件及已解析报告。
// 返回值 含物理页或唯一 Word 图题段落的动态目标图。
func filingTopologyPDFImage(ctx context.Context, pdf io.ReadSeeker, nativePDF bool, doc filingaudit.Document) []filingaudit.Image {
	pages, err := reportextract.FilingPDFText(ctx, pdf)
	if err != nil {
		return nil
	}
	// 同名图题在 Word 中多次出现时不能猜测物理段落。
	anchors := make(map[string]string)
	if !nativePDF {
		for _, line := range doc.Lines {
			if !filingTopologyCaption(line.Text) {
				continue
			}
			title := strings.Join(strings.Fields(line.Text), "")
			if _, repeated := anchors[title]; repeated {
				anchors[title] = ""
			} else {
				anchors[title] = line.Location
			}
		}
	}
	var images []filingaudit.Image
	remaining := filingaudit.TopologyEvidenceLimit
	for i, text := range pages {
		if remaining == 0 || ctx.Err() != nil {
			break
		}
		if !filingTopologyCaption(text) {
			continue
		}
		location := ""
		if !nativePDF {
			for _, line := range strings.Split(text, "\n") {
				if anchor := anchors[strings.Join(strings.Fields(line), "")]; anchor != "" {
					if location != "" {
						location = ""
						break
					}
					location = anchor
				}
			}
			if location == "" {
				continue
			}
		}
		remaining--
		picture, ok := reportextract.FilingPDFPageImage(ctx, pdf, i+1)
		if !ok {
			continue
		}
		picture.Topology, picture.RuleID = true, "assets"
		if nativePDF {
			picture.PDFAnchor.Page = i + 1
		} else {
			picture.Location = location + " · 拓扑图版式页"
		}
		images = append(images, picture)
	}
	return images
}

// filingTopologyCaption 用途 在 PDF 文字中识别实际图题，排除正文中描述图纸的长句。
// 参数 text 为一页文本或单个 Word 段落。
// 返回值 有短图题且指向拓扑或架构图时为真。
func filingTopologyCaption(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if filingaudit.FilingTopologyCaption(line) {
			return true
		}
	}
	return false
}
