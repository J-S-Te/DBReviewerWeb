package filingaudit

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strings"
	"testing"
)

// TestSceneGraphTypes 用途 防止区域名称清单混入应用组，图示用户位置不作部署依据。
// 参数 t 为多个不同类型节点的回归测试。
// 返回值 无，类别错误、丢失用户名称或暴露模型标识时失败。
func TestSceneGraphTypes(t *testing.T) {
	job := topologyReceiptFixture("系统分为接入区和计算区。计算区部署应用服务器，包括受理系统等应用。外部访客通过接入区访问系统。接入区部署网闸。")
	raw := `{"zones":["接入区","计算区","应用服务器"],
    "devices":[{"name":"网闸","instance":"model_1","parent":"接入区"},{"name":"网闸","instance":"model_2","parent":"计算区","position":"boundary"}],
    "nodes":[{"name":"外部访客","kind":"user","parent":"接入区"},{"name":"受理系统","kind":"application","parent":"应用服务器"}]}`
	rows := comprehensiveTopology(verifyTargetVision(job, []byte(raw)).details)
	for _, r := range rows {
		if r.Key == "topology_visual_zones" && r.Subject == "应用服务器" ||
			r.Key == "topology_visual_containment" && (strings.Contains(r.Subject, "外部访客") || r.Subject == "计算区 包含 网闸") ||
			strings.Contains(r.Subject+r.Message, "model_") {
			t.Errorf("错误分类或泄露内部实例 %s %s", r.Key, r.Subject)
		}
	}
	for _, name := range []string{"外部访客", "应用服务器 包含 受理系统", "网闸"} {
		if !slices.ContainsFunc(rows, func(r ComprehensiveItem) bool { return strings.Contains(r.Subject, name) }) {
			t.Errorf("未保留 %s", name)
		}
	}
}

// TestSceneEdgeIdentity 用途 核实落框连线和同名图符引用，不把模型实例编号当作原件名称。
// 参数 t 为同名设备和组合框的识图结果。
// 返回值 无，错误发布成员连线、吞掉同名端点或暴露内部编号时失败。
func TestSceneEdgeIdentity(t *testing.T) {
	job := topologyReceiptFixture("访客终端访问代理软件。安全网关连接归档端。")
	raw := `{"devices":[{"name":"安全网关","instance":"id_one"},{"name":"安全网关","instance":"id_two"}],
    "nodes":[{"name":"接入组","kind":"group","box":[200,200,450,600]},
    {"kind":"service","name":"代理软件","parent":"接入组","box":[270,300,350,500]}],
    "connections":[{"from":"访客终端","to":"代理软件","kind":"access","basis":"arrow","end":[200,380]},
    {"from":"id_one","to":"id_two","kind":"undirected","basis":"line"},
    {"from":"安全网关","to":"归档端","kind":"directed","basis":"arrow"}]}`
	rows := comprehensiveTopology(verifyTargetVision(job, []byte(raw)).details)
	var group, instances bool
	for _, r := range rows {
		if r.Key != "topology_visual_links" {
			continue
		}
		if r.Status == "checked" || strings.Contains(r.Subject, "id_") || strings.Contains(r.Subject, "访客终端→代理软件") {
			t.Errorf("不可靠连接 %s %s", r.Subject, r.Status)
		}
		group = group || strings.Contains(r.Subject, "接入组")
		instances = instances || strings.Count(r.Subject, "安全网关") == 2
	}
	if !group || !instances {
		t.Errorf("缺少外框或同名设备的独立关系 %v %v", group, instances)
	}
}

// TestSceneAuditDisposition 用途 确保每条连线的去向可追踪，审计记录不包含业务名称。
// 参数 t 为含畸形对象和重复项的同一回包。
// 返回值 无，丢失行号、误计入已核或泄露原文时失败。
func TestSceneAuditDisposition(t *testing.T) {
	job := topologyReceiptFixture("终端连接日志主机。")
	raw := `{"connections":[{"from":"终端","to":"日志主机","kind":"directed","basis":"arrow"},
    {"from":"终端","to":"日志主机","kind":"directed","basis":"arrow"},
    {"from":"终端","to":"内部敏感名称","kind":"directed","basis":"shared"},42]}`
	out := verifyTargetVision(job, []byte(raw))
	trace := &ModelCallTrace{RuleIDs: []string{"assets"}}
	trace.captureVisionValidation(&out)
	b, _ := json.Marshal(trace.PublicReviewMetadata())
	var rows []map[string]any
	if json.Unmarshal(b, &rows) != nil || strings.Contains(string(b), "敏感") {
		t.Fatal("审计边界不正确")
	}
	got := map[int]string{}
	for _, r := range rows {
		if r["receiptType"] == "vision_element" {
			pos, _ := r["observationIndex"].(float64)
			got[int(pos)], _ = r["status"].(string)
		}
	}
	if got[1] != "checked" || got[2] != "duplicate" || got[3] != "unconfirmed" || got[4] != "invalid" {
		t.Fatalf("逐条核验状态 %v", got)
	}
}

// TestMergeTopologyReasons 用途 归并同图说明时消除带主体前缀的重复项，保留独立证据。
// 参数 t 为同图复核卡。
// 返回值 无，重复文案或漏掉另一核验项时失败。
func TestMergeTopologyReasons(t *testing.T) {
	card := AuditConclusion{Reason: "核对入口。\n请核实「归档库」是否属于「存储区」。"}
	row := ComprehensiveItem{Domain: "topology", Key: "topology_visual_containment", Subject: "存储区 包含 归档库", Status: "pending", Message: "请核实「归档库」是否属于「存储区」。"}
	mergeTopologyCardNotice(&card, AuditConclusion{CheckKey: row.Key, Reason: row.Subject + " · " + row.Message, Evidence: []Evidence{{AttachmentID: "a", Location: "第 6 段", Quote: "归档库"}}})
	mergeTopologyCardNotice(&card, AuditConclusion{CheckKey: row.Key, Reason: "请核实「审计库」是否属于「存储区」。"})
	if strings.Count(card.Reason, "归档库") != 1 || !strings.Contains(card.Reason, "审计库") || len(card.Evidence) != 1 {
		t.Errorf("归并异常 %s", card.Reason)
	}
}

// TestStableFindingWithOptionalSources 用途 确认同一检查点增加或减少佐证时仍按原件主证据接续。
// 参数 t 为来源缩减、换材料和换检查对象样例。
// 返回值 无，重复创建相同问题或将跨材料问题合并时失败。
func TestStableFindingWithOptionalSources(t *testing.T) {
	before := AuditConclusion{ID: "subcheck:sample:issue:S1", Domain: "business", CheckKey: "issue", ScopeKey: "S1", Conclusion: "defect", Reason: "原文矛盾", RuleIDs: []string{"sample"},
		Evidence: []Evidence{{AttachmentID: "a", FileName: "样表", Location: "第 10 段", Quote: "旧字段"}, {AttachmentID: "b", FileName: "说明", Location: "第 5 段", Quote: "说明字段"}}}
	next := before
	next.Evidence = slices.Clone(before.Evidence[:1])
	items, missing, diff := CompareAuditConclusions([]AuditConclusion{next}, []AuditConclusion{before})
	if len(missing) != 0 || diff.Matched != 1 || items[0].Change != "changed" {
		t.Errorf("丢失同一事实 %d %d %s", len(missing), diff.Matched, items[0].Change)
	}
	for _, alt := range []Evidence{{AttachmentID: "z", Location: "第 10 段"}, {AttachmentID: "a", ScopeID: "other", Location: "第 10 段"}, {AttachmentID: "a", Location: "第 12 段"}, {AttachmentID: "b", FileName: "说明", Location: "第 5 段", Quote: "说明字段"}} {
		next.Evidence = []Evidence{alt}
		if auditConclusionMatchScore(next, before) != 0 {
			t.Error("附加来源或相邻表格不能作为当前主证据")
		}
	}
	if sameDiffMaterial(before.Evidence, before.Evidence[:1], true) {
		t.Fatal("辅助材料缺失不能用于自动结清")
	}
}

// TestSceneRejectsBlankStraightLine 用途 验证同一组端点、同一句正文仅在原图没有空白反证时接纳直线。
// 参数 t 为合成的白底拓扑原图。
// 返回值 无，纯空白连线被发布或真实线条被丢弃时失败。
func TestSceneRejectsBlankStraightLine(t *testing.T) {
	job := topologyReceiptFixture("接入网关连接服务节点。")
	raw := []byte(`{"connections":[{"from":"接入网关","to":"服务节点","basis":"line","kind":"undirected","straight":true,"start":[100,500],"end":[900,500]}]}`)
	canvas := image.NewRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(canvas, canvas.Bounds(), image.White, image.Point{}, draw.Src)
	for _, ink := range []bool{false, true} {
		if ink {
			for x := 30; x <= 270; x++ {
				canvas.Set(x, 100, color.Black)
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, canvas); err != nil {
			t.Fatal(err)
		}
		job.image.Data = b.Bytes()
		out := verifyTargetVision(job, raw)
		if got := slices.ContainsFunc(out.details, func(c AuditSubcheck) bool { return c.Status == "checked" }); got != ink {
			t.Errorf("图像有线=%v，连线通过=%v", ink, got)
		}
	}
}

// TestSceneMultiplePlacements 用途 逐条重查组合部署声明，单条部分引文不能代替整份部署事实。
// 参数 t 为两条独立报告来源和跨材料反例。
// 返回值 无，遗漏部署引文、跨对象匹配或缺一侧仍通过时失败。
func TestSceneMultiplePlacements(t *testing.T) {
	job := topologyReceiptFixture("在接入区，部署了代理节点和隔离网关。")
	extra := job.sources[0]
	extra.Prompt.ID = "second"
	extra.Prompt.Text = "在业务区，部署了应用服务器。"
	extra.Ref.Location = "第 13 段"
	job.sources = append(job.sources, extra)
	raw := []byte(`{"items":[{"dimension":"deployment","status":"match","observed":"接入区部署代理节点和隔离网关，业务区部署应用服务器","citation":{"sourceId":"r02-10","quote":"在接入区，部署了代理节点和隔离网关"}}]}`)
	for _, same := range []bool{true, false} {
		if !same {
			job.sources[1].Ref.AttachmentID = "other"
		}
		out := verifyTargetVision(job, raw)
		if len(out.details) != 1 || (out.details[0].Status == "checked") != same || same && len(out.details[0].Evidence) != 3 {
			t.Errorf("同原件=%v，核对明细未按所有位置独立取证", same)
		}
	}
}

// TestSceneReferences 用途 逐图解析父级、端点和摘要的图内编号，禁止旧格式恢复不成立的边。
// 参数 t 为混合编号、旧式标签及同框关系样例。
// 返回值 无，实例未映射、摘要漏配或伪边出现时失败。
func TestSceneReferences(t *testing.T) {
	job := topologyReceiptFixture("归档组包含日志服务和查询服务。采集终端未连接日志服务。")
	raw := []byte(`{"nodes":[{"name":"归档组","kind":"group","instance":"g1"},
 {"name":"日志服务","parent":"g1","instance":"s1"},{"name":"查询服务","parent":"g1","instance":"s2"},
 {"name":"采集终端","instance":"u1"}],
 "connections":[{"from":"s1","to":"s2","kind":"directed","basis":"arrow"},
 "日志服务→查询服务",{"from":"u1","to":"s1","kind":"directed","basis":"arrow"}],
 "items":[{"dimension":"links","observed":"u1->s1","status":"conflict","citation":{"sourceId":"r02-10","quote":"采集终端未连接日志服务"}}]}`)
	out := verifyTargetVision(job, raw)
	var parent, edge bool
	for _, c := range out.details {
		label := c.Evidence[0].Quote
		if strings.Contains(label, "g1") || strings.Contains(label, "日志服务→查询服务") {
			t.Errorf("编号或同框关系被发布 %s", label)
		}
		parent = parent || label == "归档组 包含 日志服务" && c.Status == "checked"
		edge = edge || label == "采集终端→日志服务" && c.Status == "issue_found"
	}
	if !parent || !edge {
		t.Errorf("引用未解出 %v %v", parent, edge)
	}
}

// TestSceneSeparateZones 用途 区分每个区域的覆盖范围，排除规划、本报告其他章节和错引。
// 参数 t 为同一原图的多个区域。
// 返回值 无，实际区域被合并或无效引文确认时失败。
func TestSceneSeparateZones(t *testing.T) {
	job := topologyReceiptFixture("系统分为接入区和计算区。")
	for i, txt := range []string{"拟在保密区部署服务。", "系统分为访问服务区和物流服务区。"} {
		src := job.sources[0]
		meta := *src.Prompt.Metadata
		if i == 1 {
			meta.SectionCode = "R04"
		}
		src.Prompt.Metadata = &meta
		src.Prompt.ID = txt
		src.Prompt.Text = txt
		job.sources = append(job.sources, src)
	}
	out := verifyTargetVision(job, []byte(`{"zones":["接入区","计算区","保密区","物流服务区"],
 "items":[{"dimension":"zones","observed":"访问服务区","status":"match","citation":{"sourceId":"系统分为访问服务区和物流服务区。","quote":"系统分为访问服务区和物流服务区"}}]}`))
	keys := map[string]bool{}
	for _, c := range out.details {
		if c.Status == "checked" {
			label := c.Evidence[0].Quote
			if label != "接入区" && label != "计算区" {
				t.Error("无效区域", label)
			}
			keys[c.ScopeKey] = true
		}
	}
	if len(keys) != 2 {
		t.Errorf("独立区域数量 %d", len(keys))
	}
}

// TestSceneExclusions 用途 确认旧版摘要、同框推断和无关冲突不会覆盖原图中的证据缺口。
// 参数 t 为新旧协议混合使用及负面声明的测试上下文。
// 返回值 无，摘要复活被排除的边、无关正文判缺陷或同图区域重复时失败。
func TestSceneExclusions(t *testing.T) {
	job := topologyReceiptFixture("核心主机连接前置主机。内网区部署核心主机。系统分为办公区和服务区。")
	for _, raw := range []string{
		`{"nodes":[{"name":"软件组合","kind":"group"},{"name":"核心主机","parent":"软件组合"},{"name":"前置主机","parent":"软件组合"}],"connections":["核心主机→前置主机"],"items":[{"dimension":"links","status":"match","observed":"核心主机→前置主机","citation":{"sourceId":"r02-10","quote":"核心主机连接前置主机"}}]}`,
		`{"items":[{"dimension":"deployment","status":"conflict","observed":"内网区部署核心主机","citation":{"sourceId":"r02-10","quote":"内网区部署核心主机"}}]}`,
		`{"items":[{"dimension":"deployment","status":"conflict","observed":"外网区部署出口网关","citation":{"sourceId":"r02-10","quote":"内网区部署核心主机"}}]}`,
		`{"zones":[{"name":"服务区","report":{"sourceId":"r02-10","quote":"系统分为办公区和服务区"}}]}`,
	} {
		out := verifyTargetVision(job, []byte(raw))
		seenZone := false
		for _, c := range out.details {
			if c.Key == topologyDimensionKey("links") || c.Status == "issue_found" {
				t.Error("摘要越权", c.Key, c.Status)
			}
			if c.Key == topologyDimensionKey("zones") {
				if seenZone {
					t.Error("同一区域重复")
				}
				seenZone = true
			}
		}
	}
}

// TestSceneCitedDeviceContext 用途 设备自带引文仍需核实同章节和完整语境。
// 参数 t 为同名、同段错引和规划声明的核对样例。
// 返回值 无，跨章或规划设备被标为实际设备时失败。
func TestSceneCitedDeviceContext(t *testing.T) {
	for _, tc := range []struct {
		section, prose string
		valid          bool
	}{
		{"R03", "园区部署前置主机。", false},
		{"R02", "拟在园区部署前置主机。", false},
		{"R02", "园区部署前置主机。", true},
	} {
		job := topologyReceiptFixture(tc.prose)
		job.sources[0].Prompt.Metadata.SectionCode = tc.section
		out := verifyTargetVision(job, []byte(`{"devices":[{"name":"前置主机","report":{"sourceId":"r02-10","quote":"园区部署前置主机"}}]}`))
		checked := slices.ContainsFunc(out.details, func(r AuditSubcheck) bool { return r.Key == topologyAssetIdentityField && r.Status == "checked" })
		if checked != tc.valid {
			t.Errorf("引用范围 %s %s 已核=%v", tc.section, tc.prose, checked)
		}
	}
}
