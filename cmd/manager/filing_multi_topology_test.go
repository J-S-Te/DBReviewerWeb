package main

import (
	"bytes"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestMultiTopologyPDFPages 用途 验证 PDF 两个不同图题页各自绑定物理页和对应 Word 段落。
// 参数 t 为本地 PDF 命令替身测试上下文。
// 返回值 无，漏页或错误归属时失败。
func TestMultiTopologyPDFPages(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	visionTestExecutable(t, root, "pdfinfo", `printf 'Pages: 3\nEncrypted: no\n'`)
	visionTestExecutable(t, root, "pdftotext", `printf '图一 网络拓扑图\f正文\f图二 业务架构图\f'`)
	visionTestExecutable(t, root, "pdftoppm", `printf '\377\330\377'`)
	doc := filingaudit.Document{Lines: []filingaudit.Line{
		{Location: "第 2 段", Text: "图一 网络拓扑图"},
		{Location: "第 22 段", Text: "图二 业务架构图"},
	}}
	payload := bytes.NewReader([]byte("%PDF"))
	pages := filingTopologyPDFImage(t.Context(), payload, true, doc)
	if len(pages) != 2 || pages[0].PDFAnchor.Page != 1 || pages[1].PDFAnchor.Page != 3 {
		t.Errorf("PDF 图题应分别定位到 1、3 页，实际 %+v", pages)
	}
	pages = filingTopologyPDFImage(t.Context(), payload, false, doc)
	if len(pages) != 2 || pages[0].Location != "第 2 段 · 拓扑图版式页" || pages[1].Location != "第 22 段 · 拓扑图版式页" {
		t.Errorf("版式图应回到两个 Word 图题，实际 %+v", pages)
	}
	doc.Lines[1].Text = doc.Lines[0].Text
	if ambiguous := filingTopologyPDFImage(t.Context(), payload, false, doc); len(ambiguous) != 0 {
		t.Fatal("重复的图题不得擅自关联至首个 Word 段落")
	}
}

// TestPartialTopologyOCRFailure 用途 验证首图可送审、次图未通过本机脱敏时缺口保留在次图。
// 参数 t 为合成图像及 OCR 命令替身的测试环境。
// 返回值 无，遗漏失败坐标或误送原图即失败。
func TestPartialTopologyOCRFailure(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	visionTestExecutable(t, root, "tesseract", `if [ "$1" = "--list-langs" ]; then
  printf 'chi_sim\neng\n'
  exit 0
fi
printf '5\t1\t1\t1\t1\t1\t2\t2\t12\t8\t90\t测试\n'
`)
	payload := filingWordFixture(t, filingPictureParagraph("rId1"))
	source := bytes.NewReader(payload)
	first, ok := filingaudit.FilingWordImage(source, int64(len(payload)), "image1.png")
	if !ok {
		t.Fatal("合成图片未生成")
	}
	first.RuleID, first.Topology = "assets", true
	second := filingaudit.Image{RuleID: "assets", Topology: true, Location: "第 3 页", Data: []byte("invalid")}
	doc := filingaudit.Document{Kind: "classification_report", TargetImages: []filingaudit.Image{first, second}}
	prepareFilingImageEvidence(t.Context(), &doc, ".pdf", source, int64(len(payload)), true, false)
	if len(doc.TargetImages) != 1 || !doc.TargetImages[0].PixelRedacted ||
		len(doc.VisualGaps) != 1 || doc.VisualGaps[0].Location != second.Location ||
		doc.VisualGaps[0].SubcheckKey != "image_extraction" {
		t.Fatalf("可送审图 %d 张，失败缺口 %+v", len(doc.TargetImages), doc.VisualGaps)
	}
}
