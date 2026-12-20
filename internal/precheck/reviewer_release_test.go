package precheck

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestReviewerRelease 用途 验证启用前后切换只允许受信回环端口，已生效路由损坏时不能静默回退。
// 参数 t 为独立路由目录的测试上下文。
// 返回值 无，路由或版本校验失效时测试失败。
func TestReviewerRelease(t *testing.T) {
	s := New(nil, nil)
	path := filepath.Join(t.TempDir(), "current")
	if err := s.WithReviewer(path, strings.Repeat("k", 32), reviewFilesTest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reviewer.route(); err == nil {
		t.Fatal("首次发布前应拒绝新审")
	}
	rev := strings.Repeat("a", 40)
	if err := os.WriteFile(path, []byte(rev+" 18446\n"), 0600); err != nil {
		t.Fatal(err)
	}
	route, err := s.reviewer.route()
	if err != nil || route.base != "http://127.0.0.1:18446" || route.revision != rev {
		t.Fatal(route, err)
	}
	first := route.revision
	for _, port := range []string{"19446", "19447"} {
		if err := os.WriteFile(path, []byte(rev+" "+port+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := s.reviewer.route()
		if err != nil || got.base != "http://127.0.0.1:"+port || got.revision != rev {
			t.Fatal("备用端口路由不匹配", got, err)
		}
	}
	for _, body := range []string{
		rev + " 18448\n", rev + " 19448\n", rev + " 19445\n",
		rev + " 18447\nextra", "abcd 18446\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.reviewer.route(); err == nil {
			t.Fatal("放行了无效路由")
		}
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("b", 40)+" 18447\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if next, err := s.reviewer.route(); err != nil || next.revision == first {
		t.Fatal("跨版本命中同一缓存")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reviewer.route(); err == nil {
		t.Fatal("已启用后路由丢失不应回退内置")
	}
}

type syntheticWordFiles struct{ reviewFilesTest }

// OpenReviewAttachment 用途 生成含日期倒挂的合成 Word 及对照报告，不读取本机真实材料。
// 参数 ctx 为测试上下文，id 为合成备案号，item 选择文档类型。
// 返回值 仅在内存构建的 DOCX 流或打包错误。
func (syntheticWordFiles) OpenReviewAttachment(ctx context.Context, id string, item Material) (io.ReadCloser, error) {
	xml := "<w:p><w:r><w:t>示例系统网络安全等级保护定级报告</w:t></w:r></w:p>"
	if item.ID == "form" || item.ID == "corrected" {
		xml = `<w:p><w:r><w:t>表三（1/1）定级对象定级情况</w:t></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>定级时间</w:t></w:r></w:p></w:tc>
  <w:tc><w:p><w:r><w:t>2025年11月4日</w:t></w:r></w:p></w:tc></w:tr>
  <w:tr><w:tc><w:p><w:r><w:t>填表日期</w:t></w:r></w:p></w:tc>
  <w:tc><w:p><w:r><w:t>2025年11月3日</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	}
	if item.ID == "corrected" {
		xml = strings.Replace(xml, "2025年11月3日", "2025年11月5日", 1)
	}
	var data bytes.Buffer
	zipWriter := zip.NewWriter(&data)
	part, err := zipWriter.Create("word/document.xml")
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+xml+`</w:body></w:document>`); err != nil {
		return nil, err
	}
	if err := zipWriter.Close(); err != nil {
		return nil, err
	}
	return io.NopCloser(&data), nil
}

// TestReviewerOfflinePair 用途 验证独立服务返回合成缺陷及补正前后的原文，不授权外部调用。
// 参数 t 为显式指定的本地临时审核进程测试上下文。
// 返回值 无，未指定测试端口时跳过，版本或业务断言不符时失败。
func TestReviewerOfflinePair(t *testing.T) {
	port := os.Getenv("REVIEWER_TEST_PORT")
	if port == "" {
		t.Skip("未指定独立审核回环进程")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	rev := os.Getenv("REVIEWER_TEST_REVISION")
	if err != nil || n < 1024 || !routeLine.MatchString(rev+" 18446") {
		t.Fatal("无效的测试端口或审核版本")
	}
	s := New(nil, nil)
	if err := s.WithReviewer("http://127.0.0.1:"+port, os.Getenv("REVIEWER_TEST_TOKEN"), syntheticWordFiles{}); err != nil {
		t.Fatal(err)
	}
	in := reviewerManifest{ReviewProfile: "comprehensive", Attachments: reviewerFiles([]Material{
		{ID: "form", Kind: "filing_form", FileName: "备案表.docx"},
		{ID: "report", Kind: "classification_report", FileName: "定级报告.docx"},
	})}
	out, err := s.reviewer.audit(t.Context(), "case", rev, in, nil, func(reviewerEvent) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	files := []Material{in.Attachments[0].Material, in.Attachments[1].Material, {ID: "corrected", Kind: "filing_form", FileName: "修订表.docx"}}
	req := filingcontract.CorrectionRequest{BeforeIDs: []string{"form", "report"}, AfterIDs: []string{"corrected", "report"},
		Requirements: []filingcontract.CorrectionRequirement{{Target: "填表日期", Requirement: "改为2025年11月5日"}}}
	report, err := s.ReviewCorrections(t.Context(), "case", req, files, func(m Material) (io.ReadCloser, error) {
		return syntheticWordFiles{}.OpenReviewAttachment(t.Context(), "case", m)
	}, false)
	if err != nil || report.Mode != "local" || len(report.Changes) == 0 || len(report.Items) == 0 ||
		report.Items[0].Status != "resolved" || len(report.Items[0].Before) != 1 || len(report.Items[0].After) != 1 ||
		report.Items[0].Before[0].AttachmentID != "form" || report.Items[0].After[0].AttachmentID != "corrected" {
		t.Fatalf("跨服务复审未取得前后证据 %+v %v", report, err)
	}
	for _, item := range out.Coverage.Conclusions {
		for _, ref := range item.Evidence {
			if item.Conclusion == "defect" && ref.AttachmentID == "form" && ref.WordAnchor.Paragraph > 0 {
				return
			}
		}
	}
	t.Fatal("未收到合成备案表日期缺陷和原件锚点")
}

// TestReviewerFileSelection 用途 确认一份 ZIP 只传一次，辅助材料的适用性由独立服务决定，其他无关附件不发送。
// 参数 t 为合成清单测试上下文。
// 返回值 无，漏传、重复或越界时失败。
func TestReviewerFileSelection(t *testing.T) {
	files := reviewerFiles([]Material{{ID: "pkg", Kind: "filing_package"}, {ID: "letter", Kind: "authorization_letter"},
		{ID: "opinion", Kind: "supporting", FileName: "评审意见.docx"}, {ID: "list", Kind: "supporting", FileName: "清单.XLSX"}, {ID: "note", Kind: "supporting", FileName: "工作笔记.txt"}})
	if len(files) != 4 || files[3].ID != "list" || files[0].Kind != "filing_package" || files[1].Kind != "authorization_letter" || files[2].Kind != "supporting" {
		t.Fatal(files)
	}
}
