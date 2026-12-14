package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingBranchCountsOnlyTheExplicitCloudRole 用途 验证云服务商和客户的必填位置独立。
// 参数 t 为使用正式 Word 解析器的合成场景上下文。
// 返回值 无。
func TestFilingBranchCountsOnlyTheExplicitCloudRole(t *testing.T) {
	doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
		{"是否采用云计算技术", "☑是 □否"},
		{"责任主体类型", "☑云服务商 □云服务客户"},
		{"服务模式", "☑IaaS □PaaS □SaaS □其他"},
		{"部署模式", "☑公有云 □私有云 □混合云"},
		{"客户数量", "0"}, {"基础设施地点", ""}, {"平台运维地点", "合成平台机房"},
		{"云服务客户运维地点", ""},
	})
	coverage := Coverage{Subchecks: planFilingBranchSubchecks([]Document{doc})}
	AttachWordEvidenceAnchors([]Document{doc}, nil, &coverage, nil)
	gap := branchTestCheck(t, coverage.Subchecks, "cloud_provider_infrastructure")
	if gap.Status != "issue_found" || gap.finding.Kind != "defect" || gap.ScopeKey == "" ||
		gap.target.Location == "" || !slices.ContainsFunc(gap.Evidence, func(ref Evidence) bool {
		return ref.Quote == "基础设施地点" && ref.WordAnchor.Row == 6 && ref.WordAnchor.Column == 1
	}) {
		t.Fatalf("云服务商实际空白需要独立结构化证据：%+v", gap)
	}
	if check := branchTestCheck(t, coverage.Subchecks, "cloud_provider_customer_count"); check.Status != "checked" {
		t.Errorf("已填写 0 是有效数量：%+v", check)
	}
	if slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return strings.HasPrefix(check.Key, "filing_form_branch_cloud_customer_")
	}) {
		t.Errorf("未选云服务客户不能启用客户分支：%+v", coverage.Subchecks)
	}
}

// TestFilingBranchSuppressesUncertainCloudRoles 用途 验证不可辨认的角色不触发该角色的缺项。
// 参数 t 为选项未勾、预印标签及冲突标记的合成测试上下文。
// 返回值 无。
func TestFilingBranchSuppressesUncertainCloudRoles(t *testing.T) {
	for _, role := range []string{"□云服务商 □云服务客户", "云服务商 云服务客户", "☑云服务商 □云服务商"} {
		t.Run(role, func(t *testing.T) {
			doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
				{"是否采用云计算", "☑是 □否"}, {"责任主体类型", role},
				{"客户数量", ""}, {"云服务商名称", ""},
			})
			checks := planFilingBranchSubchecks([]Document{doc})
			if check := branchTestCheck(t, checks, "cloud_role"); check.Status != "insufficient_evidence" {
				t.Errorf("角色选项尚未确认：%+v", check)
			}
			for _, check := range checks {
				if check.Status == "issue_found" {
					t.Errorf("无角色证据不应生成分支缺陷：%+v", check)
				}
			}
		})
	}
}

// TestFilingBranchChecksMaterialStatusAndNameSeparately 用途 验证表五六行状态和自身附件名。
// 参数 t 为实际表头、各类状态和缺失列的合成测试上下文。
// 返回值 无。
func TestFilingBranchChecksMaterialStatusAndNameSeparately(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"序号", "材料名称", "有／无", "附件名称"},
		{"01", "拓扑及说明", "☑有 □无", ""},
		{"02", "安全组织架构及制度清单", "☑有 □无", "合成安全制度清单"},
		{"03", "建设或整改方案", "□有 ☑无", ""},
		{"04", "专用产品清单及适用证书或许可", "☑有 ☑无", ""},
		{"05", "安全服务清单", "□有 ☑无", "合成安全服务清单"},
		{"06", "行业主管部门指导定级文件", "☑有 □无"},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, tc := range []struct{ field, want string }{
		{"materials_01_status", "checked"}, {"materials_01_attachment", "issue_found"},
		{"materials_02_status", "checked"}, {"materials_02_attachment", "checked"},
		{"materials_03_status", "checked"}, {"materials_03_attachment", "not_applicable"},
		{"materials_04_status", "insufficient_evidence"}, {"materials_04_attachment", "insufficient_evidence"},
		{"materials_05_status", "checked"}, {"materials_05_attachment", "issue_found"},
		{"materials_06_status", "checked"}, {"materials_06_attachment", "insufficient_evidence"},
	} {
		check := branchTestCheck(t, checks, tc.field)
		if check.Status != tc.want || check.target.Location == "" || check.ScopeKey == "" ||
			(check.Status == "issue_found" && (check.finding.Kind != "defect" || len(check.Evidence) < 2)) {
			t.Errorf("材料栏 %s 期望 %s，实际 %+v", tc.field, tc.want, check)
		}
	}
}

// TestTableFiveChecksEachRowUnlessExplicitlyDeclined 用途 验证表五的否选项和附件实填分别就地核验。
// 参数 t 为六行不同勾选及附件填报状态的合成测试环境。
// 返回值 无。否选项仅检查同一行有无相反的实际填报。
func TestTableFiveChecksEachRowUnlessExplicitlyDeclined(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"序号", "材料名称", "有／无", "附件名称"},
		{"01", "拓扑及说明", "□是 ☑否", "附件名称：合成拓扑文件"},
		{"02", "安全组织架构及制度清单", "☑有 □无", ""},
		{"03", "建设或整改方案", "□有 □无", "合成整改方案"},
		{"04", "专用产品清单", "□是 □否", ""},
		{"05", "安全服务清单", "□有 ☑无"},
		{"06", "行业主管部门指导定级文件", "☑是 ☑否", "合成指导意见"},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, item := range []struct{ key, status string }{
		{"01_status", "checked"}, {"01_attachment", "issue_found"},
		{"02_attachment", "issue_found"}, {"03_status", "insufficient_evidence"}, {"03_attachment", "checked"},
		{"04_attachment", "insufficient_evidence"}, {"05_attachment", "not_applicable"},
		{"06_status", "insufficient_evidence"}, {"06_attachment", "checked"},
	} {
		got := branchTestCheck(t, checks, "materials_"+item.key)
		if got.Status != item.status {
			t.Errorf("表五 %s 应为 %s，实际 %s (%s)", item.key, item.status, got.Status, got.Message)
		}
		if item.status == "not_applicable" && slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
			return strings.Contains(ref.Quote, "合成拓扑文件")
		}) {
			t.Errorf("标为不适用的附件不应作为已核正文：%+v", got)
		}
	}
}

// TestTableFiveDeclinedRowsReconcileModelPending 用途 验证模型回执沿用同一物理行的本地核验结果。
// 参数 t 为带两种勾否情况的同对象三级备案表测试环境。
// 返回值 无。空行的待核被结清，另一行的实际矛盾仍精确定位。
func TestTableFiveDeclinedRowsReconcileModelPending(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"01", "拓扑及说明", "□有 ☑无", "附件名称", ""},
		{"05", "安全服务清单", "□是 ☑否", "附件名称：合成服务记录"},
	})
	for _, sample := range []struct{ code, quote, want string }{
		{"01", "□有 ☑无", "checked"}, {"05", "附件名称：合成服务记录", "defect"},
	} {
		for _, line := range doc.Lines {
			if line.Text != sample.quote {
				continue
			}
			source := aiSource(1, doc, line.Location)
			source.Prompt.Text = line.Text
			got, ok := scopedFilingFinding("assets", reviewFinding{Kind: "pending",
				Field: filingBranchPrefix + "materials_" + sample.code + "_attachment",
				Text:  "表五 " + sample.code + "附件名称待核", Evidence: []Evidence{source.Ref}},
				map[string]preparedSource{source.Prompt.ID: source})
			if !ok || got.Kind != sample.want || len(got.Evidence) == 0 {
				t.Errorf("表五 %s 应发布 %s，实际 %+v", sample.code, sample.want, got)
			}
			break
		}
	}
}

// TestTableFourDefersOnlyExplicitlyDeclinedSection 用途 验证明示否只关闭当前技术补充信息。
// 参数 t 为五个连续技术分段及不同采用标记的测试环境。
// 返回值 无。否与实填同时出现时需要引用双方依据，条件不清不能直接确认空白缺项。
func TestTableFourDefersOnlyExplicitlyDeclinedSection(t *testing.T) {
	doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
		{"01是否采用云计算技术", "□是 ☑否"}, {"云平台名称", "合成平台"},
		{"01是否采用移动互联技术", "☑是 □否"}, {"02移动应用软件或小程序名称", ""},
		{"01是否采用物联网技术", "□是 ☑否"}, {"系统感知层", ""},
		{"01是否采用工业控制技术", "□是 □否"}, {"实际系统组成", "☑集中监控"},
		{"01是否采用大数据技术", "□是 ☑否"}, {"系统组成", "☑大数据应用"}, {"大数据平台名称", ""},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, item := range []struct{ key, status string }{
		{"cloud_adoption", "issue_found"}, {"mobile_application", "issue_found"},
		{"iot_adoption", "checked"}, {"industrial_adoption", "insufficient_evidence"},
		{"industrial_components", "checked"}, {"bigdata_adoption", "issue_found"},
	} {
		got := branchTestCheck(t, checks, item.key)
		if got.Status != item.status {
			t.Errorf("表四 %s 应为 %s，实际 %+v", item.key, item.status, got)
		}
		if got.Status == "issue_found" && item.key != "mobile_application" &&
			(!strings.Contains(got.Message, "勾选") || len(got.Evidence) < 2) {
			t.Errorf("状态冲突需保留否和实填两侧原文：%+v", got)
		}
	}
	for _, check := range checks {
		key := strings.TrimPrefix(check.Key, filingBranchPrefix)
		for _, tech := range []string{"cloud", "iot", "bigdata"} {
			if strings.HasPrefix(key, tech+"_") && key != tech+"_adoption" {
				t.Errorf("明确否的 %s 不应生成补充信息审核：%+v", tech, check)
			}
		}
	}
}

// TestFilingBranchSkipsUnknownLayoutAndUnrelatedValues 用途 验证物理列缺失或无标签时保留待核。
// 参数 t 为缺少表头、缺少值格及同名重复字段的合成测试上下文。
// 返回值 无。
func TestFilingBranchSkipsUnknownLayoutAndUnrelatedValues(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"01", "拓扑及说明", "☑有 □无", ""},
		{"02", "安全组织架构及制度清单", "☑有 □无", "附件名称", ""},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	if check := branchTestCheck(t, checks, "materials_01_attachment"); check.Status != "insufficient_evidence" {
		t.Errorf("没有表头或同行标签时，右邻空格不可判附件名称缺失：%+v", check)
	}
	if check := branchTestCheck(t, checks, "materials_02_attachment"); check.Status != "issue_found" {
		t.Errorf("同行明确的附件名称格为空，可独立判定：%+v", check)
	}
}

// TestFilingBranchLocatesReportNameWithoutCrossMaterialClaim 用途 验证表三报告附件各自取证。
// 参数 t 为表三同行状态、空格和已填写附件名的合成测试上下文。
// 返回值 无。
func TestFilingBranchLocatesReportNameWithoutCrossMaterialClaim(t *testing.T) {
	doc := branchWordFixture(t, "表三 定级对象定级情况", [][]string{
		{"05", "定级报告", "☑有 □无", "附件名称："},
		{"06", "评审状态", "☑已评审 □未评审", "附件名称：合成评审意见"},
		{"07", "上级行业主管部门", "□有 ☑无"},
		{"08", "上级行业主管部门名称", ""},
		{"09", "审核状态", "☑已审核 □未审核", "附件名称："},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, tc := range []struct{ field, want string }{
		{"grading_05_status", "checked"}, {"grading_05_attachment", "issue_found"},
		{"grading_06_attachment", "checked"}, {"grading_07_status", "checked"},
	} {
		if check := branchTestCheck(t, checks, tc.field); check.Status != tc.want {
			t.Errorf("表三 %s 期望 %s，实际 %+v", tc.field, tc.want, check)
		}
	}
	for _, check := range checks {
		if (strings.Contains(check.Key, "grading_08") || strings.Contains(check.Key, "grading_09")) &&
			check.Status == "issue_found" {
			t.Errorf("明确无上级主管部门，不可触发 08 或 09 缺项：%+v", check)
		}
	}
}

// branchWordFixture 用途 通过正式 Word 入口构造一张包含模板栏位的本地合成原件。
// 参数 t、caption、rows 为测试上下文、表题和同行物理单元格。
// 返回值 含段落与物理行列来源的表单。
func branchWordFixture(t *testing.T, caption string, rows [][]string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>` + caption + `</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, rows)
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	return parseSyntheticFilingDocx(t, markup.String())
}

// branchTestCheck 用途 按字段查找一条前置回执。
// 参数 t、plan、key 为测试上下文、回执清单和字段短名。
// 返回值 对应回执，缺失时终止当前测试。
func branchTestCheck(t *testing.T, plan []AuditSubcheck, key string) AuditSubcheck {
	t.Helper()
	for _, check := range plan {
		if check.Key == "filing_form_branch_"+key {
			return check
		}
	}
	t.Fatalf("未登记 %s：%+v", key, plan)
	return AuditSubcheck{}
}

// TestFilingBranchKeepsTechnologySectionsAndAdjacentFieldsSeparate 用途 验证同一行两栏和不同技术段各自取值。
// 参数 t 为多角色、多技术及同名字段的合成测试上下文。
// 返回值 无。
func TestFilingBranchKeepsTechnologySectionsAndAdjacentFieldsSeparate(t *testing.T) {
	doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
		{"是否采用云计算技术", "☑是 □否"}, {"责任主体类型", "☑云服务商 ☑云服务客户"},
		{"云服务商名称", "合成云服务商", "平台名称", "测试云平台"},
		{"基础设施地点", "云服务机房"}, {"客户运维地点", ""},
		{"是否采用移动互联技术", "☑是 □否"}, {"移动应用软件或小程序名称", ""},
		{"是否采用物联网技术", "□是 ☑否"}, {"系统感知层", ""},
		{"是否采用工业控制技术", "☑是 □否"}, {"系统组成", "☑现场控制 □在线监控"},
		{"是否采用大数据技术", "☑是 □否"}, {"系统组成", "☑大数据平台 ☑大数据资源"},
		{"基础设施地点", ""}, {"大数据平台名称", "合成数据平台"},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	for _, tc := range []struct{ field, want string }{
		{"cloud_customer_provider", "checked"}, {"cloud_customer_platform", "checked"},
		{"cloud_customer_location", "issue_found"}, {"cloud_provider_infrastructure", "checked"},
		{"mobile_application", "issue_found"}, {"industrial_components", "checked"},
		{"bigdata_platform_infrastructure", "issue_found"}, {"bigdata_application_platform", "checked"},
	} {
		if check := branchTestCheck(t, checks, tc.field); check.Status != tc.want {
			t.Errorf("表四 %s 期望 %s，实际 %+v", tc.field, tc.want, check)
		}
	}
	if slices.ContainsFunc(checks, func(check AuditSubcheck) bool {
		return check.Key == "filing_form_branch_iot_perception"
	}) {
		t.Error("明确未采用物联网时，感知层不应被登记为必填")
	}
}

// TestFilingBranchDoesNotTreatEarlierChecklistRowAsHeader 用途 验证表五上一行的附件标签不能证明下一行列关系。
// 参数 t 为没有独立列头但一行内具有附件标签的合成测试上下文。
// 返回值 无。
func TestFilingBranchDoesNotTreatEarlierChecklistRowAsHeader(t *testing.T) {
	doc := gradedBranchMaterialsFixture(t, [][]string{
		{"01", "拓扑及说明", "☑有 □无", "附件名称", "合成材料"},
		{"02", "安全组织架构及制度清单", "☑有 □无", ""},
	})
	checks := planFilingBranchSubchecks([]Document{doc})
	check := branchTestCheck(t, checks, "materials_02_attachment")
	if check.Status != "insufficient_evidence" {
		t.Fatalf("同列的上一行字段标签不是表头：%+v", check)
	}
}

// gradedBranchMaterialsFixture 用途 为表五字段测试提供已确认的同对象三级表三。
// 参数 t 和 rows 为合成测试环境及表五实际清单行。
// 返回值 经过生产 Word 入口读取的同对象表三和表五。
func gradedBranchMaterialsFixture(t *testing.T, rows [][]string) Document {
	t.Helper()
	return originalBranchFixture(t,
		originalBranchTable{"表三 定级对象定级情况", [][]string{
			{"定级对象名称", "合成系统"}, {"03定级对象安全保护等级", "☑第三级 □第四级"},
		}},
		originalBranchTable{"表五 定级对象提交材料情况", append([][]string{{"定级对象名称", "合成系统"}}, rows...)},
	)
}

// TestSupervisorReviewAttachmentGate 用途 验证表三 09 仅在明确已审核时要求附件名称。
// 参数 t 为合成 Word 原件与终审回执的测试上下文。
// 返回值 无。
func TestSupervisorReviewAttachmentGate(t *testing.T) {
	for _, tc := range []struct {
		name               string
		cells              []string
		status, attachment string
	}{
		{"未审核同格空白", []string{"□已审核 √未审核 附件名称"}, "checked", "not_applicable"},
		{"未审核同格留空", []string{"□已审核 √未审核 附件名称____"}, "checked", "not_applicable"},
		{"未审核分格留空", []string{"□已审核 ☑未审核", "附件名称："}, "checked", "not_applicable"},
		{"未审核无附件栏", []string{"已审核 √未审核"}, "checked", "not_applicable"},
		{"未审核已有名称", []string{"□已审核 ☑未审核", "附件名称：说明"}, "checked", "not_applicable"},
		{"已审核同格空白", []string{"√已审核 □未审核 附件名称＿＿＿"}, "checked", "issue_found"},
		{"已审核缺名称", []string{"☑已审核 □未审核", "附件名称："}, "checked", "issue_found"},
		{"已审核有名称", []string{"☑已审核 □未审核", "附件名称：审核意见"}, "checked", "checked"},
		{"选项不明", []string{"□已审核 □未审核", "附件名称："}, "insufficient_evidence", "insufficient_evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := branchWordFixture(t, "表三 定级对象定级情况", [][]string{
				{"07", "是否有上级行业主管部门", "√有 □无"},
				{"08", "上级行业主管部门名称", "行业管理委员会"},
				append([]string{"09", "上级行业主管部门审核定级情况"}, tc.cells...),
			})
			coverage := Coverage{Subchecks: planFilingBranchSubchecks([]Document{doc})}
			status := branchTestCheck(t, coverage.Subchecks, "grading_09_status")
			if status.Status != tc.status {
				t.Fatalf("审核状态应为 %s，实际 %s %s", tc.status, status.Status, status.Message)
			}
			attachment := branchTestCheck(t, coverage.Subchecks, "grading_09_attachment")
			if attachment.Status != tc.attachment {
				t.Fatalf("附件应为 %s，实际 %s %s", tc.attachment, attachment.Status, attachment.Message)
			}
			if tc.attachment != "not_applicable" {
				return
			}
			recordRequiredFieldGaps(&coverage)
			for _, row := range BuildAuditConclusions(&coverage, nil, doc) {
				if row.CheckKey == status.Key || row.CheckKey == attachment.Key {
					t.Errorf("未审核不应产生问题卡 %s", row.Reason)
				}
			}
		})
	}
}
