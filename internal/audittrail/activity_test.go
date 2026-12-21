package audittrail

import "testing"

// TestParseActivityFilter 验证登录/操作审计只接受约定类别、结果与游标。
func TestParseActivityFilter(t *testing.T) {
	filter, err := parseActivityFilter("category=auth&outcome=failure&q=admin&limit=50", true)
	if err != nil || filter.category != "auth" || filter.outcome != "failure" || filter.limit != 50 {
		t.Fatalf("合法筛选被拒绝: %+v %v", filter, err)
	}
	for _, raw := range []string{
		"category=all", "outcome=ok", "limit=101", "unknown=1",
		"category=auth&category=operation", "q=a%0Ab",
	} {
		if _, err := parseActivityFilter(raw, true); err == nil {
			t.Errorf("非法筛选 %q 未被拒绝", raw)
		}
	}
	if _, err := parseActivityFilter("cursor=abc", false); err == nil {
		t.Error("导出筛选不应接受 cursor")
	}
}

// TestBusinessFilters 用途 验证列表与导出使用相同的业务参数校验。
// 参数 t 为测试上下文。
// 返回值 无，合法筛选失效或非法筛选被接受时失败。
func TestBusinessFilters(t *testing.T) {
	for _, paged := range []bool{true, false} {
		if _, err := parseActivityFilter("businessType=reports&caseNumber=R-01&q=x", paged); err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{"caseNumber=x&caseNumber=y", "businessType=invalid", "businessType=reports&businessType=reports", "caseNumber=a%0Ab", "caseNumber=%ff"} {
			if _, err := parseActivityFilter(raw, paged); err == nil {
				t.Errorf("非法查询 %s", raw)
			}
		}
	}
}
