package cases

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestManualReviewEffectiveConclusion 用途 用合成标识验证人工判定覆盖及分类计数。
// 参数 t 为测试上下文，读取合成结论与人工判定样本。
// 返回值 无，任一判定或汇总数量不符时报告测试失败。
func TestManualReviewEffectiveConclusion(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "synthetic_manual_review_effective.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Conclusions []struct {
			ID         string `json:"id"`
			Conclusion string `json:"conclusion"`
			ReviewKind string `json:"reviewKind"`
		} `json:"conclusions"`
		ManualReviews []struct {
			ID                  string `json:"id"`
			Decision            string `json:"decision"`
			EffectiveConclusion string `json:"effectiveConclusion"`
		} `json:"manualReviews"`
		EffectiveExpected map[string]int `json:"effectiveExpected"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	decisions := map[string]string{}
	for _, review := range golden.ManualReviews {
		decisions[review.ID] = review.Decision
	}
	counts := map[string]int{}
	for _, conclusion := range golden.Conclusions {
		var review *conclusionReview
		if decision, ok := decisions[conclusion.ID]; ok {
			review = &conclusionReview{Decision: decision}
		}
		effective := effectiveConclusion(conclusion.Conclusion, review)
		counts[effective]++
		if effective == "pending" {
			suffix := map[string]string{"material": "Material", "external": "External", "technical": "Technical"}[conclusion.ReviewKind]
			counts["pending"+suffix]++
		}
		for _, mr := range golden.ManualReviews {
			if mr.ID == conclusion.ID && mr.EffectiveConclusion != effective {
				t.Errorf("人工确认 %s：预期 effective=%s，实际 %s", mr.ID, mr.EffectiveConclusion, effective)
			}
		}
	}
	for key, want := range golden.EffectiveExpected {
		if counts[key] != want {
			t.Errorf("有效计数 %s 预期 %d，实际 %d", key, want, counts[key])
		}
	}
	if counts["defect"] != 4 || counts["attention"] != 1 || counts["pending"] != 13 {
		t.Fatalf("有效结论计数不符：%v", counts)
	}
}
