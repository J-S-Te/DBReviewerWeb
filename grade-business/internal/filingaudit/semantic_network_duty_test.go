package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNetworkDutyEvidenceAcrossSections 用途 验证部署与管理分工可以按同一对象跨章核实。
// 参数 t 为文字包送审范围、原件回查与回执验收的测试上下文。
// 返回值 无，遗漏责任主体、引入无关人员或跨对象证据时失败。
func TestNetworkDutyEvidenceAcrossSections(t *testing.T) {
	const operation = "平台部负责运行维护，保障部是该定级对象的安全主管部门"
	const owner = "服务中心为该定级对象的定级责任单位，承担本系统的网络安全和数据安全保护责任"
	const location = "本系统部署在创新园机房"
	const daily = "日常网络安全工作由保障部负责落实"
	doc := Document{Kind: report, AttachmentID: "a", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R01 责任主体", "项目办负责建设，定级责任单位负责人为合成人员，" + operation + "，" + owner + "。",
		"R02 定级对象构成", location + "。", "R05 安全责任", daily + "，人事安排另列。",
	})}
	model := &DeepSeek{productionSemantic: true}
	job := networkDutyJob(doc)
	other := doc
	other.AttachmentID = "b"
	sources := append(model.semanticSources(doc, job.owner), model.semanticSources(other, "other")...)
	job.sources = compactSemanticSources(sources, job)
	if len(job.sources) != 4 {
		t.Fatalf("只应包含同对象的两段职责、R02 标题与实填正文，实际 %d", len(job.sources))
	}
	raw, err := model.semanticJobWire(job, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	var request completionInput
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	body := request.Messages[1].Content.(string)
	if !strings.Contains(body, operation+"，"+owner) || !strings.Contains(body, daily) ||
		containsOne(body, []string{"项目办", "合成人员", "人事安排"}) {
		t.Fatal("送审原句须完整保留同对象的运维、主管、责任主体与日常分工，排除无关身份")
	}
	result := networkDutyReceipt(job, []semanticQuote{
		{BlockID: job.sources[0].Prompt.ID, ExactQuote: operation + "，" + owner},
		{BlockID: job.sources[2].Prompt.ID, ExactQuote: location},
		{BlockID: job.sources[3].Prompt.ID, ExactQuote: daily},
	})
	if result.Status != "pass" || len(result.Evidence) != 3 {
		t.Fatalf("完整的三处原文应支持显式通过回执，实际 %+v", result)
	}
}

// TestNetworkDutyCannotProveDeployment 用途 验证辅助分工、未实填或否定说明不能代替部署证据。
// 参数 t 为不完整及非实际部署说明的测试上下文。
// 返回值 无，模型声明通过但缺少实填原句时须保持待核。
func TestNetworkDutyCannotProveDeployment(t *testing.T) {
	for _, text := range []string{
		"技术部负责运行维护。", "中心承担网络安全保护责任。", "保障部不负责网络管理。",
		"系统未部署在园区机房。", "系统拟部署于园区机房。", "实际部署地点尚未明确。",
	} {
		t.Run(text, func(t *testing.T) {
			doc := Document{Kind: report, AttachmentID: "a", FileName: "合成报告.docx",
				Lines: wordLines([]string{"R02 定级对象构成", text})}
			job := networkDutyJob(doc)
			job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(doc, job.owner)
			// 检查模型仅引用地点、截去前置否定词后，仍回查原句语境。
			quote := strings.TrimPrefix(text, "系统未")
			ref := semanticQuote{BlockID: job.sources[1].Prompt.ID, ExactQuote: quote}
			if result := networkDutyReceipt(job, []semanticQuote{ref}); result.Status != "manual" {
				t.Fatalf("非实际部署说明不应通过，实际 %+v", result)
			}
		})
	}
}

// networkDutyJob 用途 构造独立的物理部署和网络管理职责文字核验计划。
// 参数 doc 为单一定级对象的合成报告。
// 返回值 仅含 R02-02 检查点的紧凑文字包。
func networkDutyJob(doc Document) semanticJob {
	return semanticJob{compact: true, owner: "owner", bundle: bundleB, docs: []Document{doc},
		checks: []checkpointRegistration{
			{"assets", "report_physical_environment", aiSemantic, bundleB, onReport, "R02-02"},
		}}
}

// networkDutyReceipt 用途 用显式原文验证模型对物理环境和管理分工的通过回执。
// 参数 job 为核验计划，quotes 为模型声明的连续原文。
// 返回值 经过原文核验的当前检查点结论。
func networkDutyReceipt(job semanticJob, quotes []semanticQuote) Result {
	reply := semanticReply{Checks: map[string]semanticModelItem{
		"report_physical_environment": {aiItem: aiItem{Status: "pass"}, Evidence: quotes},
	}}
	return semanticJobReceipts(job, reply)[0].result
}
