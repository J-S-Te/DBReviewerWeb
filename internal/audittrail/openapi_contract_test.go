package audittrail

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestActivityContractMatchesOpenAPI 验证统一审计的响应字段与接口参数已经同步到契约。
func TestActivityContractMatchesOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]struct {
			Get struct {
				Parameters []struct {
					Name string `yaml:"name"`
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
		}
		sort.Strings(params[path])
	}
	if got := strings.Join(params["/audit"], ","); got != "category,cursor,limit,outcome,q" {
		t.Fatalf("/audit 参数仍是旧契约或缺少新参数: %s", got)
	}
	if got := strings.Join(params["/audit/export"], ","); got != "category,outcome,q" {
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
