package wordtext

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"grade-business/internal/localwork"
)

// TestProtocolCoreDocxDelRevisionFiltering 用途 回归 DOCX 当前修订的 <w:del>：正文和表格单元格中
// 被删除的文字和整行不进入取证正文/定位副本，未删除的当前值保留。
// 参数 t 记录本用例的断言和失败。
// 返回值无。
func TestProtocolCoreDocxDelRevisionFiltering(t *testing.T) {
	part := []byte(`<w:document xmlns:w="` + wordNamespace + `"><w:body>
<w:p><w:r><w:t>当前可见值</w:t></w:r><w:del w:id="1"><w:r><w:delText>修订已删段落文字</w:delText></w:r></w:del></w:p>
<w:tbl>
<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:r><w:t>保留行</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:trPr><w:del w:id="2"/></w:trPr><w:tc><w:p><w:r><w:t>废弃整行</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>保留格</w:t></w:r><w:del w:id="3"><w:r><w:delText>废弃格文字</w:delText></w:r></w:del></w:p></w:tc></w:tr>
</w:tbl></w:body></w:document>`)
	got, err := readParagraphs(part, nil, nil)
	want := []string{"当前可见值", "保留行", "保留格"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("当前修订的删除文字不应进入正文：%q，%v", got, err)
	}
	prefix, marked, err := anchorParagraphs(part)
	if err != nil || bytes.Contains(marked, []byte("修订已删")) || bytes.Contains(marked, []byte("废弃整行")) ||
		bytes.Contains(marked, []byte("废弃格文字")) || !bytes.Contains(marked, []byte(prefix+"1")) {
		t.Fatalf("定位副本泄露已删除修订或丢失当前书签：%v", err)
	}
}

// TestProtocolCoreDocxTextIndependentOfHeavySubprocessSlots 用途 占满全部重型子进程槽位时，
// 纯 DOCX 正文/定位读取仍立即完成，不等待 LibreOffice、Poppler 或 Tesseract 的槽位。
// 参数 t 记录本用例的断言和失败。
// 返回值无。
func TestProtocolCoreDocxTextIndependentOfHeavySubprocessSlots(t *testing.T) {
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for range localwork.DefaultHeavyConcurrency {
		release, err := localwork.AcquireHeavy(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	part := []byte(`<w:document xmlns:w="` + wordNamespace + `"><w:body><w:p><w:r><w:t>纯 DOCX 文本审核</w:t></w:r></w:p></w:body></w:document>`)
	done := make(chan error, 1)
	go func() {
		if _, err := readParagraphs(part, nil, nil); err != nil {
			done <- err
			return
		}
		_, _, err := anchorParagraphs(part)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("重型槽位占满时纯 DOCX 文本被阻塞")
	}
}
