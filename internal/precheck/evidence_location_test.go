package precheck

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
	"grade-business/internal/filingcontract"
)

// TestTerminalEvidenceLocationOptIn 用途 验证正常发布链路保留原判定，按开关附带且仅附带一条待核。
// 参数 t 为单元测试上下文；材料与模型结果为合成测试替身。
// 返回值 无；关闭时新增字段或待核、开启时降级或缺少待核则失败。
func TestTerminalEvidenceLocationOptIn(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "withoutLocation"
		if enabled {
			name = "location"
		}
		result := legacyReply(t, name, "")
		index := slices.IndexFunc(result.Checks, func(check filingcontract.Result) bool { return check.RuleID == "business_description" })
		if index < 0 || result.Checks[index].Status != "pass" {
			t.Fatalf("开关为 %t 时应保留通过结论：%+v", enabled, result.Checks)
		}
		check := result.Checks[index]
		pending := 0
		for _, issue := range check.Issues {
			if issue.Field == "evidence_location" && issue.Status == "pending" && len(issue.ID) == 64 {
				pending++
			}
		}
		if len(check.Evidence) != 1 {
			t.Fatalf("应保留原引文：%+v", check.Evidence)
		}
		state := check.Evidence[0].VerificationStatus
		if enabled && (pending != 1 || state != "unverifiable") || !enabled && (pending != 0 || state != "") {
			t.Fatalf("开关为 %t 时状态或待核数错误：%q / %d", enabled, state, pending)
		}
	}
}

// TestTerminalEvidenceLocationReadback 用途 验证终态和归档都保留引文标注及结果摘要。
// 参数 t 为隔离 PostgreSQL 测试上下文，模型和材料均为合成数据。
// 返回值 无；规则结论、待核问题或结果摘要不一致时失败。
func TestTerminalEvidenceLocationReadback(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','EVIDENCE-LOCATE','测试系统','测试单位','测试机构' ,'2',1) RETURNING id::text`).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	service := New(pool, testSnapshot)
	replayReview(t, service, "location", filing)
	started, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	job, err := service.Get(t.Context(), filing, started.ID)
	if err != nil || job.Status != "succeeded" {
		t.Fatalf("应读回已完成的批次：%+v，%v", job, err)
	}
	index := slices.IndexFunc(job.Checks, func(check filingcontract.Result) bool { return check.RuleID == "business_description" })
	if index < 0 || job.Checks[index].Status != "pass" ||
		len(job.Checks[index].Evidence) != 1 || job.Checks[index].Evidence[0].VerificationStatus != "unverifiable" {
		t.Fatalf("应保存原通过结论和引文标注：%+v", job.Checks)
	}
	pending := slices.IndexFunc(job.Issues, func(issue filingcontract.Issue) bool {
		return issue.RuleID == "business_description" && issue.Field == "evidence_location" && issue.Status == "pending"
	})
	if pending < 0 || !slices.ContainsFunc(job.Checks[index].Issues, func(issue filingcontract.Issue) bool {
		return issue.ID == job.Issues[pending].ID
	}) {
		t.Fatalf("终态问题和规则快照应持有同一条待核：%+v", job.Issues)
	}
	if job.ResultSHA256 == "" || job.ResultSHA256 != resultDigest(job.Checks, job.Coverage) {
		t.Fatal("终态摘要必须覆盖已持久化的引文标注")
	}
	if _, err := startAuthorized(t, service, filing); err != nil {
		t.Fatal(err)
	}
	archived, err := service.Get(t.Context(), filing, started.ID)
	if err != nil || archived.ResultSHA256 != job.ResultSHA256 ||
		archived.ResultSHA256 != resultDigest(archived.Checks, archived.Coverage) {
		t.Fatalf("归档批次的引文标注和摘要应能一起核对：%v", err)
	}
}

type evidenceContractSchema struct {
	Reference  string                            `yaml:"$ref"`
	Properties map[string]evidenceContractSchema `yaml:"properties"`
	Required   []string                          `yaml:"required"`
	Enum       []string                          `yaml:"enum"`
	Items      *evidenceContractSchema           `yaml:"items"`
}

// TestEvidenceLocationSchemaMatchesOpenAPI 用途 验证预审各引文投影沿用同一可选定位状态契约。
// 参数 t 为单元测试上下文。
// 返回值 无；字段变成必填、漏写投影或缺少枚举值时失败。
func TestEvidenceLocationSchemaMatchesOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Components struct {
			Schemas map[string]evidenceContractSchema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	schemas := document.Components.Schemas
	issues := schemas["FilingAuditIssue"].Properties["evidence"].Items
	if issues == nil {
		t.Fatal("问题引文必须有条目契约")
	}
	industry := schemas["FilingMaterialCheck"].Properties["industry"].Properties["evidence"]
	for name, schema := range map[string]evidenceContractSchema{
		"规则": schemas["FilingMaterialEvidence"], "问题": *issues, "行业": industry,
	} {
		if slices.Contains(schema.Required, "verificationStatus") ||
			schema.Properties["verificationStatus"].Reference != "#/components/schemas/EvidenceVerificationStatus" {
			t.Fatalf("%s引文未声明可选的定位状态：%+v", name, schema)
		}
	}
	if !slices.Equal(schemas["EvidenceVerificationStatus"].Enum, []string{"verified", "unverifiable", "not_checked"}) {
		t.Fatalf("引文定位枚举与 Go 状态不一致：%+v", schemas["EvidenceVerificationStatus"].Enum)
	}
}
