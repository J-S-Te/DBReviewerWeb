package filingaudit

import (
	"slices"
	"testing"
)

// TestComprehensiveTopologyInstances 用途 验证一处类别说明不能重复证明多台设备，同段不同标识可以逐台核验。
// 参数 t 为拓扑实例测试上下文。
// 返回值 无。
func TestComprehensiveTopologyInstances(t *testing.T) {
	for _, test := range []struct{ prose, want string }{
		{"业务区部署服务器。", "pending"},
		{"业务区部署服务器1和服务器2。", "checked"},
	} {
		job := topologyReceiptFixture(test.prose)
		var checks []AuditSubcheck
		for _, name := range []string{"服务器1", "服务器2"} {
			checks = append(checks, targetImageReceipt(job, topologyAssetIdentityField, "设备名称 · "+name,
				name, "名称一致", "", nil, []Evidence{job.sources[0].Ref}))
		}
		rows := comprehensiveTopology(append(checks, checks[0]))
		var names []string
		for _, row := range rows {
			if row.Key != topologyAssetIdentityField {
				continue
			}
			if row.Status != test.want || row.Domain != "topology" || len(row.Evidence) != 2 ||
				row.Evidence[0].VisualRegionID != visualRegionID(job.image) {
				t.Fatalf("实例取证或状态错误 %+v", row)
			}
			names = append(names, row.Subject)
		}
		if !slices.Equal(names, []string{"服务器1", "服务器2"}) {
			t.Fatalf("同图重复或遗漏实例 %v", names)
		}
	}
}

// TestComprehensiveTopologyRelations 用途 验证同一关系跨图不合并，连线两端均须有正文依据。
// 参数 t 为安全域和连接关系测试上下文。
// 返回值 无。
func TestComprehensiveTopologyRelations(t *testing.T) {
	var checks []AuditSubcheck
	for _, prose := range []string{"接入区与业务区互联。", "接入区与业务区未连接。"} {
		job := topologyReceiptFixture(prose)
		job.image.Data = []byte(prose)
		checks = append(checks, targetImageReceipt(job, topologyDimensionKey("links"), "连接关系",
			"接入区 -> 业务区", "连线一致", "", nil, []Evidence{job.sources[0].Ref}))
	}
	other := checks[0]
	other.Evidence = slices.Clone(other.Evidence)
	other.Evidence[0].ScopeID = "other"
	rows := comprehensiveTopology(append(checks, other))
	var statuses []string
	for _, row := range rows {
		if row.Key == topologyDimensionKey("links") {
			statuses = append(statuses, row.Status)
			if row.Evidence[0].ScopeID == "other" && len(row.Evidence) != 1 {
				t.Fatal("混入其他对象的正文")
			}
		}
	}
	if !slices.Equal(statuses, []string{"checked", "pending", "pending"}) {
		t.Fatal(statuses)
	}
}

// TestComprehensiveTopologyReceipt 用途 验证真实结构化回执保留位置、数量冲突和每个未匹配设备。
// 参数 t 为视觉明细测试上下文。
// 返回值 无。
func TestComprehensiveTopologyReceipt(t *testing.T) {
	job := topologyReceiptFixture("业务区部署交换机两台。")
	out := verifyTargetVision(job, []byte(`{"devices":[
  {"name":"交换机","diagram_quote":"业务区部署交换机三台","diagram_zone":"业务区",
   "report_zone":"业务区","count":3,"explicit_count":true,
   "report":{"sourceId":"r02-10","quote":"业务区部署交换机两台"}},
  {"name":"防火墙"},{"name":"堡垒机"}]}`))
	rows := comprehensiveTopology(out.details)
	got := map[string]string{}
	for _, row := range rows {
		got[row.Key+row.Subject] = row.Status
	}
	for key, want := range map[string]string{
		topologyAssetIdentityField + "交换机": "checked", topologyAssetCountField + "交换机": "defect",
		topologyAssetLocationField + "交换机": "checked", topologyAssetIdentityField + "防火墙": "pending",
		topologyAssetIdentityField + "堡垒机": "pending",
	} {
		if got[key] != want {
			t.Errorf("%s 未按独立证据发布 %+v", key, got)
		}
	}
}

// TestComprehensiveTopologySameName 用途 确认同名设备的稳定编号独立核对，不能借用别的设备的正文依据。
// 参数 t 为同名设备、异名同义词和图纸编号的测试上下文。
// 返回值 无。
func TestComprehensiveTopologySameName(t *testing.T) {
	job := topologyReceiptFixture("业务区部署防火墙 FW-01。")
	var checks []AuditSubcheck
	for _, id := range []string{"FW-01", "FW-02"} {
		ref := job.doc.evidenceAt(job.image.Location, "防火墙 "+id)
		ref.Kind, ref.VisualRegionID = "image", visualRegionID(job.image)
		checks = append(checks, targetAssetSubcheck(job.doc, "设备名称 · "+id, reviewFinding{
			Field: topologyAssetIdentityField, Subject: id, Kind: "checked", DiagramAssetName: "防火墙",
			DescriptionAssetName: "防火墙", Evidence: []Evidence{ref, job.sources[0].Ref},
		}))
	}
	rows := comprehensiveTopology(checks)
	if len(rows) != 2 || rows[0].Subject != "FW-01" || rows[0].Status != "checked" ||
		rows[1].Subject != "FW-02" || rows[1].Status != "pending" {
		t.Fatalf("同名设备实例归属错误 %+v", rows)
	}
}

// TestComprehensiveEquipmentSuffix 用途 识别设备与平台通用后缀，禁止用通用后缀掩盖不同职责或实例。
// 参数 t 为合成的设备部署短句测试上下文。
// 返回值 无。
func TestComprehensiveEquipmentSuffix(t *testing.T) {
	for _, tc := range []struct {
		label, body string
		want        bool
	}{
		{"VPN", "部署VPN设备供远程用户使用。", true},
		{"WAF", "业务区部署Web应用防火墙对请求进行检测。", true},
		{"流量审计", "部署流量审计设备。", true},
		{"态势感知", "配置态势感知平台。", true},
		{"安全网关", "未部署安全网关设备。", false},
		{"审计", "部署数据库审计设备。", false},
		{"服务器", "部署服务器设备1。", false},
		{"数据库", "部署数据库服务器。", false},
	} {
		job := topologyReceiptFixture(tc.body)
		_, ok := targetAliasReport(job, tc.label)
		rows := comprehensiveTopology(targetTopologyAssets(job, []topologyVisionAsset{{DiagramName: tc.label}}))
		if len(rows) != 1 || (rows[0].Status == "checked") != tc.want {
			t.Errorf("设备名称核对必须保留完整回执，设备 %s，正文 %s", tc.label, tc.body)
		}
		if ok != tc.want {
			t.Errorf("设备 %s 在 %s 核验错误", tc.label, tc.body)
		}
	}
}
