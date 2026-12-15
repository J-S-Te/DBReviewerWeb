package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// relationResumeReport 用途 构造有独立身份且至少能核对一组关系的虚拟报告。
// 参数 id 为附件与对象名称的区分标识。
// 返回值 只包含测试正文的单对象定级报告。
func relationResumeReport(id string) Document {
	return Document{Kind: report, AttachmentID: id, FileName: "报告.docx", Lines: wordLines([]string{
		"定级对象名称：" + id + "业务系统",
		"R03 承载业务情况", "提供借阅登记服务。未引用的附加信息" + id + "。",
		"R04 承载数据情况", "保存图书借阅记录。",
	})}
}

// relationResumeClient 用途 在内存中模拟逐窗受理与部分漏项，不连接真实模型。
// 参数 t 为测试环境，accept 根据请求序号与关系键决定是否返回有效回执。
// 返回值 测试客户端和逐次请求的关系键清单。
func relationResumeClient(t *testing.T, accept func(int, string) bool) (*ModelClient, *[][]string) {
	t.Helper()
	client := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	client.endpoint = "https://fixture.invalid/v1/chat/completions"
	var calls [][]string
	client.client.Transport = catalogTransport(func(req *http.Request) (*http.Response, error) {
		var body struct{ Messages []struct{ Content string } }
		var window relationWindow
		if json.NewDecoder(req.Body).Decode(&body) != nil || len(body.Messages) != 2 ||
			json.Unmarshal([]byte(body.Messages[1].Content), &window) != nil {
			t.Fatal("跨章请求无效")
		}
		sources := make(map[string]aiCitation)
		for _, src := range window.Sources {
			quote, _, _ := strings.Cut(src.Text, "。")
			sources[src.Section] = aiCitation{src.SourceID, quote}
		}
		var keys []string
		var reviews []relationReceipt
		for _, pair := range window.Pairs {
			keys = append(keys, pair.Key)
			if accept(len(calls), pair.Key) {
				review := relationReceipt{Key: pair.Key, Result: "uncertain",
					Left: sources[pair.Left], Right: sources[pair.Right]}
				switch pair.Key {
				case "business_consequence":
					review.Result, review.Basis = "consistent", "impact"
				case "business_interest":
					review.Result, review.Basis = "consistent", "interest"
					review.Scope, review.Effect = review.Right, review.Right
					review.Right.Quote = "对公共利益造成一般损害"
				}
				reviews = append(reviews, review)
			}
		}
		calls = append(calls, keys)
		data, err := json.Marshal(map[string]any{"reviews": reviews})
		if err != nil {
			t.Fatal(err)
		}
		return catalogResponse(http.StatusOK, visualCompletionFixture(string(data))), nil
	})
	return client, &calls
}

// TestRelationResumeAcceptedImpact 用途 确保同窗已验收的前因后果继续支持补审中的实引校验。
// 参数 t 为两轮内存模型与检查点序列化测试上下文。
// 返回值 无，丢失前因、错误重审或重复生成核验限制时测试失败。
func TestRelationResumeAcceptedImpact(t *testing.T) {
	docs := []Document{{Kind: report, AttachmentID: "a", FileName: "报告.docx", Lines: wordLines([]string{
		"定级对象名称：借阅业务系统",
		"R06 业务信息", "本系统的业务信息包括借阅记录。",
		"R07 受侵害客体", "受侵害客体为公共利益。",
		"R08 损害程度", "借阅记录被篡改导致还书办理受阻。对公共利益造成一般损害。",
	})}}
	client, calls := relationResumeClient(t, func(i int, key string) bool {
		return i > 0 || key == "business_consequence"
	})
	first := client.ReviewRelations(t.Context(), docs, nil)
	if len(first.Items) != 1 || first.Items[0].Status != "checked" || !first.RelationRetryable {
		t.Fatalf("未生成已核前因和待补关系，调用 %v，结果 %+v", *calls, first)
	}
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var prior ComprehensiveReview
	if err := json.Unmarshal(data, &prior); err != nil {
		t.Fatal(err)
	}
	result := client.ReviewRelationsResuming(t.Context(), docs, nil, &prior)
	if len(*calls) != 2 || !slices.Equal((*calls)[1], []string{"business_interest"}) ||
		len(result.Items) != 2 || result.Items[1].Status != "checked" || result.RelationRetryable ||
		len(result.Items[1].Evidence) != 4 || result.Items[1].Evidence[0].Quote != first.Items[0].Evidence[0].Quote {
		t.Fatalf("补审应继续复用同窗的有效前因，调用 %v，结果 %+v", *calls, result)
	}
}

// TestRelationResumeWindowIsolation 用途 验证只续补未验收窗口、业务待核可续用以及窗口原文不落检查点。
// 参数 t 为内存传输与序列化测试上下文。
// 返回值 无，补查次数、身份或原文边界错误时测试失败。
func TestRelationResumeWindowIsolation(t *testing.T) {
	docs := []Document{relationResumeReport("甲"), relationResumeReport("乙")}
	client, calls := relationResumeClient(t, func(i int, _ string) bool { return i != 1 })
	first := client.ReviewRelations(t.Context(), docs, nil)
	if len(*calls) != 2 || len(first.Items) != 1 || first.Items[0].Status != "pending" || len(first.RelationWindows) != 2 || !first.RelationRetryable {
		t.Fatalf("第一窗应为可续用的待核，第二窗漏项，调用 %v，结果 %+v", *calls, first)
	}
	raw, err := json.Marshal(first)
	if err != nil || strings.Contains(string(raw), "未引用的附加信息") {
		t.Fatalf("序列化错误或保存了窗口原文：%v", err)
	}
	var prior ComprehensiveReview
	if err := json.Unmarshal(raw, &prior); err != nil {
		t.Fatal(err)
	}
	result := client.ReviewRelationsResuming(t.Context(), docs, nil, &prior)
	if len(*calls) != 3 || len(result.Items) != 2 || result.Items[0].ObjectID == result.Items[1].ObjectID ||
		result.RelationTotal != 2*len(reviewRelations) || result.RelationWindows != nil ||
		strings.Contains(strings.Join(result.Limitations, ""), "缺少唯一复核回执") {
		t.Fatalf("续审应保序合并并重算范围，调用 %v，结果 %+v", *calls, result)
	}
	for index, item := range result.Items {
		if item.Evidence[0].AttachmentID != docs[index].AttachmentID {
			t.Fatal("跨对象复用了原件")
		}
	}
	if result.Status != "partial" || len(result.Limitations) == 0 || result.RelationRetryable {
		t.Fatal("未能组窗的章节限制必须保留，但不能触发反复续审")
	}
	published, _ := PlanComprehensive(docs, BatchResult{Relations: first})
	if published.RelationWindows != nil || published.RelationPending != 1 || !published.RelationRetryable {
		t.Fatal("终审不得发布临时索引，业务待核仍须计入统计")
	}
	docs[0].Lines[2].Text += "材料内容已经更新。"
	client.ReviewRelationsResuming(t.Context(), docs, nil, &prior)
	if len(*calls) != 5 {
		t.Fatal("材料变更后复用了原回执")
	}
}

// TestRelationResumePartialPair 用途 验证同窗补查漏项，失败或取消均不丢失同窗已验收的结果。
// 参数 t 为内存传输测试上下文。
// 返回值 无，漏项、重复送审或错误复用时测试失败。
func TestRelationResumePartialPair(t *testing.T) {
	doc := relationResumeReport("甲")
	doc.Lines = append(doc.Lines, Line{Location: "第 6 段", Text: "R01 责任主体"},
		Line{Location: "第 7 段", Text: "责任主体为甲单位。"},
		Line{Location: "第 8 段", Text: "R05 安全分工"},
		Line{Location: "第 9 段", Text: "安全管理由甲单位负责。"})
	docs := []Document{doc}
	client, calls := relationResumeClient(t, func(i int, key string) bool { return key == "business_data" || i > 1 })
	first := client.ReviewRelations(t.Context(), docs, nil)
	if len(*calls) != 1 || len((*calls)[0]) != 2 || len(first.Items) != 1 {
		t.Fatalf("首窗缺少部分回执的前置条件不成立，%v，%+v", *calls, first)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	prior := client.ReviewRelationsResuming(ctx, docs, nil, first)
	prior = client.ReviewRelationsResuming(t.Context(), docs, nil, prior)
	if len(*calls) != 2 || len(prior.Items) != 1 || len(prior.RelationWindows) != 1 {
		t.Fatalf("部分窗口在取消或再次失败后丢失，%v，%+v", *calls, prior)
	}
	done := client.ReviewRelationsResuming(t.Context(), docs, nil, prior)
	if len(*calls) != 3 || !slices.Equal((*calls)[2], []string{"responsibility"}) || len(done.Items) != 2 ||
		done.Items[0].Key != "business_data" || done.Items[1].Key != "responsibility" || done.RelationWindows != nil {
		t.Fatalf("同窗只应补齐漏项，%v，%+v", *calls, done)
	}
}

// TestRelationResumeRequestBudget 用途 验证四窗上限后，后续轮次只处理尚未发送的窗口。
// 参数 t 为内存传输测试上下文。
// 返回值 无，预算失效或已核回执丢失时测试失败。
func TestRelationResumeRequestBudget(t *testing.T) {
	docs := []Document{relationResumeReport("甲"), relationResumeReport("乙"), relationResumeReport("丙"),
		relationResumeReport("丁"), relationResumeReport("戊")}
	client, calls := relationResumeClient(t, func(int, string) bool { return true })
	first := client.ReviewRelations(t.Context(), docs, nil)
	if len(*calls) != 4 || len(first.Items) != 4 || len(first.RelationWindows) != 5 {
		t.Fatalf("未遵守本轮窗口上限，%v，%+v", *calls, first)
	}
	result := client.ReviewRelationsResuming(t.Context(), docs, nil, first)
	if len(*calls) != 5 || len(result.Items) != 5 || result.RelationWindows != nil {
		t.Fatalf("剩余一窗未单独续审，%v，%+v", *calls, result)
	}
}

// TestRelationResumeDeferredBeforeRepeat 用途 防止首批失败耗尽续审批次预算，导致未执行窗口始终得不到机会。
// 参数 t 为内存传输测试上下文。
// 返回值 无，未执行的第五个窗口未优先补查或发布顺序变化时测试失败。
func TestRelationResumeDeferredBeforeRepeat(t *testing.T) {
	docs := []Document{relationResumeReport("甲"), relationResumeReport("乙"), relationResumeReport("丙"),
		relationResumeReport("丁"), relationResumeReport("戊")}
	client, calls := relationResumeClient(t, func(index int, _ string) bool { return index >= 4 })
	first := client.ReviewRelations(t.Context(), docs, nil)
	if !first.RelationRetryable || len(first.Items) != 0 {
		t.Fatal("全部窗口失败时仍须留下可续审标记")
	}
	next := client.ReviewRelationsResuming(t.Context(), docs, nil, first)
	if len(*calls) != 8 || len(next.Items) != 4 ||
		next.Items[0].Evidence[0].AttachmentID != "甲" || next.Items[3].Evidence[0].AttachmentID != "戊" {
		t.Fatal("首轮未发送的窗口未优先补查，或明细未按原对象顺序发布")
	}
	done := client.ReviewRelationsResuming(t.Context(), docs, nil, next)
	if len(*calls) != 9 || len(done.Items) != len(docs) || done.RelationRetryable {
		t.Fatal("补审最后一窗时丢失历史回执或重复调用")
	}
}

// TestRelationResumeGateFailure 用途 验证模型预算不足时不发请求，恢复预算后可单独完成跨章核查。
// 参数 t 为内存传输及预算门禁测试上下文。
// 返回值 无，绕过预算或未重算已恢复的技术限制时测试失败。
func TestRelationResumeGateFailure(t *testing.T) {
	docs := []Document{relationResumeReport("甲")}
	client, calls := relationResumeClient(t, func(int, string) bool { return true })
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error { return ErrModelCallBudget })
	first := client.ReviewRelations(ctx, docs, nil)
	if len(*calls) != 0 || !first.RelationRetryable || len(first.RelationWindows) != 1 {
		t.Fatal("预算不足时应保留未完成窗口，不实际发送请求")
	}
	done := client.ReviewRelationsResuming(t.Context(), docs, nil, first)
	if len(*calls) != 1 || len(done.Items) != 1 || done.RelationRetryable ||
		strings.Contains(strings.Join(done.Limitations, ""), "调用或用量上限") {
		t.Fatal("恢复预算后未单独补齐原窗口")
	}
}

// TestRelationResumeRejectChangedInput 用途 拒绝错误材料范围、变更的模型配置、错位或损坏的已验收回执。
// 参数 t 为独立模型输入和检查点完整性测试上下文。
// 返回值 无，不相容的检查点导致跳过模型复核时测试失败。
func TestRelationResumeRejectChangedInput(t *testing.T) {
	for _, scenario := range []string{"scope", "model", "content", "index", "published"} {
		t.Run(scenario, func(t *testing.T) {
			docs := []Document{relationResumeReport("甲"), relationResumeReport("乙")}
			client, calls := relationResumeClient(t, func(i int, _ string) bool { return i != 1 })
			prior := client.ReviewRelations(t.Context(), docs, nil)
			switch scenario {
			case "scope":
				docs[0].ScopeID = "other"
			case "model":
				client.config.Model = "new-model"
			case "content":
				prior.Items[0].Evidence[0].Quote = "内容已改变"
			case "index":
				for key, receipt := range prior.RelationWindows {
					receipt.Start = -1
					prior.RelationWindows[key] = receipt
				}
			case "published":
				prior.Published = true
			}
			done := client.ReviewRelationsResuming(t.Context(), docs, nil, prior)
			if len(*calls) != 4 || len(done.Items) != 2 || done.RelationRetryable {
				t.Fatalf("失效检查点不能跳过复核，调用 %d 次，明细 %d 条", len(*calls), len(done.Items))
			}
		})
	}
}
