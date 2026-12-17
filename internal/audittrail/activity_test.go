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
