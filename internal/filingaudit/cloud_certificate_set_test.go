package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestCloudCertificateMatchesNamedPlatformsInEitherImageOrder 用途 验证同栏各平台逐项匹配及完整取证。
// 参数 t 为平台实填和图片顺序不同的测试上下文。
// 返回值 无。
func TestCloudCertificateMatchesNamedPlatformsInEitherImageOrder(t *testing.T) {
	doc := cloudCertificateSetFixture(t, "合成供应甲、合成供应乙", "第三级", "ZJ31000001、ZJ31000002")
	receipts := cloudCertificateSetReceipts(t, doc, []string{
		`{"name":"合成供应乙","level":"第三级","number":"ZJ31000002"}`,
		`{"name":"合成供应甲","level":"第三级","number":"ZJ31000001"}`,
	})
	coverage := &Coverage{}
	checks := mergeTargetVisionReceipts(nil, coverage, receipts)
	if len(checks) != 1 || checks[0].Status != "pass" || len(checks[0].findings) != 0 {
		t.Fatalf("两家平台的三项信息应分别核对通过，得到 %v", checkStatuses(checks, coverage.Subchecks))
	}
	for index, item := range coverage.Subchecks {
		if item.Status != "checked" || len(item.Evidence) < 2 ||
			item.Evidence[0].Location != doc.TargetImages[index].Location ||
			item.Evidence[0].WordAnchor.Row != 4 {
			t.Fatalf("第 %d 页应保留独立图片位置和真实表四实填，得到 %+v", index+1, item.Evidence)
		}
		for _, ref := range item.Evidence {
			if strings.Contains(ref.Quote, "ZJ31000001") || strings.Contains(ref.Quote, "ZJ31000002") {
				t.Fatal("可发布证据包含未脱敏编号")
			}
		}
	}
	for _, number := range []string{"ZJ31000001", "ZJ31000002"} {
		if !slices.Contains(documentPlatformNumbers(doc), number) {
			t.Fatal("同一明示编号栏内的每个独立证号均应纳入本机脱敏范围")
		}
	}
}

// TestCloudCertificateUsesOwnTechnologySection 用途 验证后续大数据区的通用平台字段不能取代表四云计算实填。
// 参数 t 为同一物理表中包含两类技术字段的测试上下文。
// 返回值 无。
func TestCloudCertificateUsesOwnTechnologySection(t *testing.T) {
	doc := cloudCertificateSetFixture(t, "合成供应甲", "第三级", "ZJ31000001",
		[]string{"是否采用大数据技术", "☑是 □否"},
		[]string{"平台名称", "合成大数据平台"},
		[]string{"平台安全等级", "第四级"},
		[]string{"平台备案编号", "ZJ42000001"})
	receipts := cloudCertificateSetReceipts(t, doc, []string{
		`{"name":"合成供应甲","level":"第三级","number":"ZJ31000001"}`,
	})
	if receipts[0].Status != "checked" || slices.ContainsFunc(receipts[0].Evidence, func(ref Evidence) bool {
		return strings.Contains(ref.Quote, "合成大数据平台")
	}) {
		t.Fatalf("云计算证明应只使用自身技术区的实填，得到 %s", receipts[0].Status)
	}
}

// TestCloudCertificateKeepsMissingPlatformPending 用途 验证同一平台重复页不能代替另一平台的证明。
// 参数 t 为两个表四平台仅有其中一家的重复证明的测试上下文。
// 返回值 无。
func TestCloudCertificateKeepsMissingPlatformPending(t *testing.T) {
	doc := cloudCertificateSetFixture(t, "合成供应甲、合成供应乙", "第三级、第四级", "ZJ31000001、ZJ31000002")
	const first = `{"name":"合成供应甲","level":"第三级","number":"ZJ31000001"}`
	receipts := cloudCertificateSetReceipts(t, doc, []string{first, first})
	coverage := &Coverage{}
	checks := mergeTargetVisionReceipts(nil, coverage, receipts)
	if len(checks) != 1 || checks[0].Status != "manual" || len(checks[0].findings) != 1 ||
		!strings.Contains(checks[0].findings[0].Text, "缺少对应证明") {
		t.Fatalf("尚缺另一家平台证明，应只生成一项人工复核，得到 %v", checkStatuses(checks, coverage.Subchecks))
	}
}

// TestCloudCertificateDoesNotDuplicateConflictAttention 用途 验证可定位云证明冲突只发布一组提示。
// 参数 t 为同栏两张冲突证明及其他原件覆盖记录的测试上下文。
// 返回值 无。
func TestCloudCertificateDoesNotDuplicateConflictAttention(t *testing.T) {
	doc := cloudCertificateSetFixture(t, "合成供应甲", "第三级", "ZJ31000001")
	raw := []string{
		`{"name":"合成供应甲","level":"第三级","number":"ZJ31000005"}`,
		`{"name":"合成供应甲","level":"第三级","number":"ZJ31000006"}`,
	}
	receipts := cloudCertificateSetReceipts(t, doc, raw)
	coverage := &Coverage{}
	checks := mergeTargetVisionReceipts(nil, coverage, receipts)
	recordRequiredFieldGaps(coverage)
	if len(coverage.Gaps) != len(raw) {
		t.Fatalf("需要覆盖通用记录生成的真实待核路径，得到 %d 条", len(coverage.Gaps))
	}
	unrelated := coverage.Gaps[0]
	unrelated.ScopeID += "-other"
	coverage.recordGap(unrelated)
	settleTargetVisionCoverage(coverage, doc)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0] != unrelated {
		t.Fatalf("同图通用待核应去重，其他对象的独立事项应保留，得到 %d 条", len(coverage.Gaps))
	}
	issues := slices.DeleteFunc(AuditIssues(checks, coverage), func(issue Issue) bool {
		return issue.Kind == "coverage" && len(issue.Evidence) == 1 && issue.Evidence[0].ScopeID == unrelated.ScopeID
	})
	if len(issues) != 1 || issues[0].Kind != "pending" || len(issues[0].Evidence) < 2 {
		t.Fatalf("真实冲突应有一个待核项及两张图像依据，得到 %+v", issues)
	}
}

// cloudCertificateSetFixture 用途 创建带表四云服务商选择合并格和同一证明栏图片的真实 Word 结构。
// 参数 t、names、levels、numbers、trailing 为测试上下文、三种实填列和证明后面的相邻技术行。
// 返回值 保留表四字段与两张图证据所在段落的合成原件。
func cloudCertificateSetFixture(t *testing.T, names, levels, numbers string, trailing ...[]string) Document {
	t.Helper()
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>表四 新技术新应用场景</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{
		{"是否采用云计算技术", "☑是 □否"},
		{"责任主体类型", "□云服务商 ☑云服务客户"},
	})
	xml.WriteString(`<w:tr><w:tc><w:p><w:r><w:t>云服务商选择</w:t></w:r></w:p></w:tc><w:tc>
<w:p><w:r><w:t>云服务商为：合成服务商</w:t></w:r></w:p>
<w:p><w:r><w:t>平台安全等级：` + levels + `</w:t></w:r></w:p>
<w:p><w:r><w:t>平台名称：` + names + `</w:t></w:r></w:p>
<w:p><w:r><w:t>平台备案编号：` + numbers + `</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>云平台的备案证明</w:t></w:r></w:p></w:tc><w:tc><w:p/><w:p/>
</w:tc></w:tr>`)
	writeObjectFieldRows(&xml, trailing)
	xml.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, xml.String())
	slot := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Text == "云平台的备案证明" })
	for i, name := range []string{"alpha.png", "beta.png"} {
		photo := &doc.Lines[slot+1+i]
		photo.CertificateTechnology, photo.CertificateSlot = "cloud", doc.Lines[slot].Location
		photo.CertificateImages = []string{name}
		doc.TargetImages = append(doc.TargetImages, Image{
			RuleID: "filing_certificate", CertificateTechnology: "cloud",
			Location: photo.Location + " · 内嵌图像 " + name, MIME: "image/png", Data: []byte(name),
		})
	}
	return doc
}

// cloudCertificateSetReceipts 用途 使用真实核验入口处理合成证明逐张转录结果。
// 参数 t、doc、raws 为测试上下文、原件及按物理顺序生成的转录。
// 返回值 可供本机归并的独立图像回执。
func cloudCertificateSetReceipts(t *testing.T, doc Document, raws []string) []AuditSubcheck {
	t.Helper()
	var receipts []AuditSubcheck
	for i, raw := range raws {
		job, ok := prepareTargetVisionJob(doc, doc.TargetImages[i], nil)
		if !ok {
			t.Fatal("同一证明栏应具备核对输入")
		}
		receipts = append(receipts, verifyCertificateVision(job, []byte(raw)))
	}
	return receipts
}

// checkStatuses 用途 简洁显示测试失败时的规则和子项状态。
// 参数 checks、receipts 为本机归并结果和原始图像子项。
// 返回值 可打印且不包含证号的状态列表。
func checkStatuses(checks []Result, receipts []AuditSubcheck) []string {
	var result []string
	for _, check := range checks {
		result = append(result, check.Status, check.Message)
	}
	for _, check := range receipts {
		result = append(result, check.Status, check.Message)
	}
	return result
}
