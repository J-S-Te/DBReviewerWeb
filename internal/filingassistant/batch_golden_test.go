package filingassistant

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type goldenPage struct {
	Slot        int               `json:"slot"`
	WordDetails map[string]string `json:"wordDetails,omitempty"`
	Values      map[string]string `json:"values"`
}

type goldenCase struct {
	Name      string          `json:"name"`
	Skip      []skipItem      `json:"skip"`
	Pages     []goldenPage    `json:"pages"`
	Preflight json.RawMessage `json:"preflight"`
	Export    json.RawMessage `json:"export"`
}

// TestBatchGoldenAgainstOldFrontend 读取由真实 batch.ts numberedPages/packet 经平台快照往返生成的输出。
// 参数 t 为测试上下文；用于固定 Go 移植算法与旧客户端在多对象、多表、风险页、证明图及 Word 附加项上的同输入输出。
// 返回值 无，槽位、取值、编号、跳过项或附加项任一不一致即失败。
func TestBatchGoldenAgainstOldFrontend(t *testing.T) {
	data, err := os.ReadFile("testdata/batch_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtureFile struct {
		Source   string `json:"source"`
		Fixtures []struct {
			Name    string           `json:"name"`
			Guides  []assistantGuide `json:"guides"`
			Content Content          `json:"content"`
			Cases   []goldenCase     `json:"cases"`
		} `json:"fixtures"`
	}
	if err := json.Unmarshal(data, &fixtureFile); err != nil {
		t.Fatal(err)
	}
	if len(fixtureFile.Fixtures) < 8 {
		t.Fatalf("金标准场景不足: %d", len(fixtureFile.Fixtures))
	}
	for _, fixture := range fixtureFile.Fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			batch, err := buildDraftBatch(fixture.Content, fixture.Guides)
			if err != nil {
				t.Fatalf("还原平台快照失败: %v", err)
			}
			pages, err := numberedPages(batch, fixture.Guides)
			if err != nil {
				t.Fatalf("编号失败: %v", err)
			}
			gotPages := make([]goldenPage, 0, len(pages))
			for _, page := range pages {
				gotPages = append(gotPages, goldenPage{Slot: page.Slot, WordDetails: page.WordDetails, Values: page.Values})
			}
			for _, tc := range fixture.Cases {
				t.Run(tc.Name, func(t *testing.T) {
					if !reflect.DeepEqual(gotPages, tc.Pages) {
						gotJSON, _ := json.Marshal(gotPages)
						t.Fatalf("numberedPages 与旧前端不一致\n Go: %s", gotJSON)
					}
					preflight, err := packet(pages, tc.Skip, false)
					if err != nil {
						t.Fatal(err)
					}
					preflightWire, err := preflight.preflightBody()
					if err != nil {
						t.Fatal(err)
					}
					assertGoldenJSON(t, "preflight packet", preflightWire, tc.Preflight)
					exported, err := packet(pages, tc.Skip, true)
					if err != nil {
						t.Fatal(err)
					}
					exportWire, err := exported.exportBody()
					if err != nil {
						t.Fatal(err)
					}
					assertGoldenJSON(t, "export packet", exportWire, tc.Export)
				})
			}
		})
	}
}

func assertGoldenJSON(t *testing.T, label string, actual, expected []byte) {
	t.Helper()
	var left, right any
	if err := json.Unmarshal(actual, &left); err != nil {
		t.Fatalf("Go %s 非 JSON: %v", label, err)
	}
	if err := json.Unmarshal(expected, &right); err != nil {
		t.Fatalf("旧前端 %s 非 JSON: %v", label, err)
	}
	if !reflect.DeepEqual(left, right) {
		t.Fatalf("%s 与旧前端不一致\n Go: %s\n旧端: %s", label, actual, expected)
	}
}
