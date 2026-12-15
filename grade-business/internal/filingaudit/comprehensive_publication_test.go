package filingaudit

import (
	"strings"
	"testing"
)

// TestComprehensivePublication 用途 验证跨章、逐类检查能单独复核且未验证的结论不冒充问题。
// 参数 t 为测试上下文。
// 返回值 无。
func TestComprehensivePublication(t *testing.T) {
	refs := []Evidence{{AttachmentID: "report", FileName: "报告.docx", Location: "第 8 段", Quote: "业务影响为一般损害"}, {AttachmentID: "report", FileName: "报告.docx", Location: "第 20 段", Quote: "业务影响为严重损害"}}
	pair := ComprehensiveItem{ObjectID: "a", Domain: "reasoning", Key: "business_grade", Subject: "业务等级前后一致性", Status: "pending", Message: "请核对业务等级", Evidence: refs}
	data := ComprehensiveItem{ObjectID: "a", Domain: "data", Key: filingReportDataPair, Subject: "业务记录", Status: "pending", Message: "缺少存储位置", Evidence: refs[:1]}
	second, checked, missing := data, pair, pair
	second.Subject = "档案记录"
	checked.Status = "checked"
	checked.Key = "service_grade"
	missing.Evidence = refs[:1]
	missing.Key = "service_consequence"
	review := &ComprehensiveReview{Status: "complete", Items: []ComprehensiveItem{pair, pair, checked, data, second, missing}}
	coverage := &Coverage{Status: "complete", Comprehensive: review}
	cards := BuildAuditConclusions(coverage, nil)
	if len(cards) != 3 || review.Status != "partial" || len(review.Limitations) != 1 {
		t.Fatalf("cards=%+v scope=%+v", cards, review.Limitations)
	}
	ids := map[string]bool{}
	for i, c := range BuildAuditConclusions(coverage, nil) {
		if c.ID == "" || c.ID != cards[i].ID || ids[c.ID] || c.Conclusion != "pending" || len(c.Evidence) == 0 || c.Title == "" || c.Reason == "" {
			t.Fatalf("unreviewable %+v", c)
		}
		ids[c.ID] = true
		if c.CheckKey == pair.Key && (len(c.Evidence) != 2 || !strings.Contains(c.Title, pair.Subject)) {
			t.Fatalf("lost comparison %+v", c)
		}
	}
}

// TestComprehensiveTopologyPublication 用途 验证同图多个实例共用一张复核卡，同段不同图不串卡。
// 参数 t 为测试上下文。
// 返回值 无。
func TestComprehensiveTopologyPublication(t *testing.T) {
	job := topologyReceiptFixture("部署了业务服务器。")
	var checks []AuditSubcheck
	for _, name := range []string{"服务器1", "服务器2"} {
		checks = append(checks, targetImageReceipt(job, topologyAssetIdentityField, "设备名称 · "+name,
			name, "名称一致", "", nil, []Evidence{job.sources[0].Ref}))
	}
	rows := comprehensiveTopology(checks)
	if len(rows) != 2 {
		t.Fatalf("缺少逐实例核验结果 %v", rows)
	}
	other := rows[0]
	other.Evidence = append([]Evidence(nil), other.Evidence...)
	other.Evidence[0].VisualRegionID = "another"
	cards := BuildAuditConclusions(&Coverage{Status: "complete", Comprehensive: &ComprehensiveReview{Items: append(rows, other)}}, nil)
	if len(cards) != 2 || !strings.Contains(cards[0].Reason, "服务器2") || !strings.Contains(cards[0].Reason, "服务器1") || cards[0].ID == cards[1].ID {
		t.Fatalf("逐图核验未完整发布 %+v", cards)
	}
}

// TestComprehensiveNoPhantomVisionGap 用途 验证没有目标图的材料不产生未授权识图缺口。
// 参数 t 为测试上下文。
// 返回值 无。
func TestComprehensiveNoPhantomVisionGap(t *testing.T) {
	client := &ModelClient{}
	detail := client.ReviewRelations(t.Context(), nil, nil)
	if strings.Contains(strings.Join(detail.Limitations, ""), "未授权目标图像") {
		t.Fatalf("没有图像却报告漏审：%v", detail.Limitations)
	}
}

// TestComprehensiveCardIsolation 用途 防止资料同名不同对象、同段不同类别的待办相互吞并。
// 参数 t 为测试上下文。
// 返回值 无。
func TestComprehensiveCardIsolation(t *testing.T) {
	ref := Evidence{AttachmentID: "form", FileName: "备案表.docx", Location: "第 10 段", Quote: "业务数据及数据"}
	item := ComprehensiveItem{ObjectID: "a", Domain: "data", Key: filingReportDataPair, Subject: "业务数据", Message: "存储位置不同", Status: "pending", Evidence: []Evidence{ref}}
	other, category := item, item
	other.ObjectID = "b"
	category.Subject = "数据"
	coverage := &Coverage{Status: "complete", Comprehensive: &ComprehensiveReview{Items: []ComprehensiveItem{item, other, category}}}
	if cards := BuildAuditConclusions(coverage, nil); len(cards) != 3 {
		t.Fatalf("不同业务事实被合并：%d", len(cards))
	}
}

// TestPublishDetailedDataScope 用途 验证表六的逐类待核可定位，已核对项与不适用项不发卡。
// 参数 t 为合成材料测试上下文。
// 返回值 无。
func TestPublishDetailedDataScope(t *testing.T) {
	filing := comprehensiveDataForm(t,
		[3]string{"订单数据", "一般数据", "甲区机房"},
		[3]string{"接入日志", "一般数据", "乙区机房"})
	doc := carriedGradeReportFixture("本系统承载的数据包括订单数据、访问记录。订单数据属于一般数据。订单数据存储于甲区机房。", "第三级")
	for _, level := range []int{1, 3} {
		detail := &ComprehensiveReview{Status: "complete", Items: comprehensiveData(filing, doc)}
		coverage := &Coverage{Status: "complete"}
		detail.Publish([]Document{filing, doc}, coverage, nil, nil, level)
		want := map[string]bool{}
		if level == 3 {
			want["表六与报告 R04 · 接入日志"] = true
			want["表六与报告 R04 · 访问记录"] = true
		}
		for _, card := range coverage.Conclusions {
			// 不超过四个出处直接使用完整引文，只有超过上限才提供精选预览。
			if !want[card.Title] || len(card.Evidence) != 1 || !hasPhysicalReviewLocation(card.Evidence[0]) ||
				!card.Evidence[0].HasDirectQuote() || card.CitationPreview != nil {
				t.Fatalf("适用性或定位不符 %d %+v", level, card)
			}
			ref := card.Evidence[0]
			if strings.HasSuffix(card.Title, "接入日志") && (ref.WordAnchor.RawCol != 2 || ref.WordAnchor.TableIndex != 3 || ref.Quote != "接入日志") {
				t.Fatalf("未命中第二张表六实填值格 %v", ref)
			}
			if strings.HasSuffix(card.Title, "访问记录") && (ref.AttachmentID != doc.AttachmentID || !strings.Contains(ref.Quote, "访问记录")) {
				t.Fatalf("未命中报告原句 %v", ref)
			}
			delete(want, card.Title)
		}
		if len(want) != 0 {
			t.Fatalf("缺少待核卡 %+v，范围 %v", want, detail.Limitations)
		}
	}
}

// TestReasoningEvidenceChain 用途 核对跨章完整因果证据的可追溯性和同源约束。
// 参数 t 为合成三段论证与异材料证据的测试上下文。
// 返回值 无。
func TestReasoningEvidenceChain(t *testing.T) {
	refs := []Evidence{
		{AttachmentID: "r", Location: "第 1 段", Quote: "服务对象为职工"},
		{AttachmentID: "r", Location: "第 2 段", Quote: "中断导致无法办理业务"},
		{AttachmentID: "r", Location: "第 3 段", Quote: "造成严重损害"},
	}
	row := ComprehensiveItem{Domain: "reasoning", Key: "service_consequence", Status: "pending",
		Subject: "服务中断", Message: "请核实业务停止的影响范围", Evidence: refs}
	cards := BuildAuditConclusions(&Coverage{Comprehensive: &ComprehensiveReview{Items: []ComprehensiveItem{row}}}, nil)
	if len(cards) != 1 || len(cards[0].Evidence) != 3 {
		t.Fatalf("完整的因果链未发布 %v", cards)
	}
	if row.reviewable(append(refs, refs[1])) {
		t.Fatal("重复引文不可补足链条")
	}
	withForm := append([]Evidence(nil), refs...)
	withForm[2] = Evidence{AttachmentID: "form", Location: "第 4 段", Quote: "☑1单位内部人员"}
	if !row.reviewable(withForm) {
		t.Fatal("服务对象矛盾缺少表二实勾证据")
	}
	withForm[2].Quote = "☑2社会公众人员"
	if row.reviewable(withForm) {
		t.Fatal("不得接受与内部服务范围无关的跨材料证据")
	}
	refs[1].AttachmentID = "another"
	if row.reviewable(refs) {
		t.Fatal("不能跨报告拼接论证")
	}
}
