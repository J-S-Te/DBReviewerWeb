package audittrail

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestActivityContractMatchesOpenAPI 用途 验证审计列表和导出与开放接口契约一致。
// 参数 t 为测试上下文。
// 返回值 无，业务类型、筛选参数或响应字段不匹配时失败。
func TestActivityContractMatchesOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]struct {
			Get struct {
				Parameters []struct {
					Name   string `yaml:"name"`
					Schema struct {
						Enum []string `yaml:"enum"`
					} `yaml:"schema"`
				} `yaml:"parameters"`
			} `yaml:"get"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	params := map[string][]string{}
	for _, path := range []string{"/audit", "/audit/export"} {
		entry, ok := doc.Paths[path]
		if !ok {
			t.Fatalf("OpenAPI 缺少 %s", path)
		}
		for _, parameter := range entry.Get.Parameters {
			params[path] = append(params[path], parameter.Name)
			if parameter.Name == "businessType" {
				got := map[string]bool{}
				for _, name := range parameter.Schema.Enum {
					if businessLabels[name] == "" {
						t.Errorf("文档包含无效类型 %s", name)
					}
					got[name] = true
				}
				if len(got) != len(businessLabels) {
					t.Errorf("%s 缺少业务类型", path)
				}
			}
		}
		sort.Strings(params[path])
	}
	if got := strings.Join(params["/audit"], ","); got != "businessType,caseNumber,category,cursor,limit,outcome,q" {
		t.Fatalf("/audit 参数仍是旧契约或缺少新参数: %s", got)
	}
	if got := strings.Join(params["/audit/export"], ","); got != "businessType,caseNumber,category,outcome,q" {
		t.Fatalf("/audit/export 参数仍是旧契约或缺少新参数: %s", got)
	}
	schema, ok := doc.Components.Schemas["AuditActivityItem"]
	if !ok {
		t.Fatal("OpenAPI 缺少 AuditActivityItem")
	}
	if _, stale := doc.Components.Schemas["BusinessAuditRow"]; stale {
		t.Fatal("旧业务审计 schema 仍留在 OpenAPI")
	}
	emitted := map[string]bool{}
	typeOfItem := reflect.TypeOf(activityItem{})
	for index := 0; index < typeOfItem.NumField(); index++ {
		name := strings.Split(typeOfItem.Field(index).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		emitted[name] = true
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("OpenAPI AuditActivityItem 缺少字段 %s", name)
		}
	}
	for name := range schema.Properties {
		if !emitted[name] {
			t.Errorf("OpenAPI AuditActivityItem 有未输出字段 %s", name)
		}
	}
}
