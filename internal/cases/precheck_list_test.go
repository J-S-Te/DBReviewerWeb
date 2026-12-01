package cases

import (
	"net/url"
	"testing"
)

// TestFilingListPrecheckStatus 核对监管备案列表分别读取当前预审状态与已保存行业。
// 参数 t 为隔离数据库和真实 HTTP 路由的测试上下文。
// 返回值 无。
func TestFilingListPrecheckStatus(t *testing.T) {
	service, handler := fixtureService(t)
	item := createFiling(t, handler, "QA-PRECHECK-LIST")
	path := filingsURL + "?q=QA-PRECHECK-LIST"
	postMaterial(t, handler, filingsURL+"/"+item.ID, "filing_form")
	_, err := service.db.Exec(t.Context(), `INSERT INTO filing_prechecks
		(filing_id, revision, materials, status, industry_type)
		VALUES ($1, 0, '[]', 'succeeded', '铁路')`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertListPrecheck := func(listPath, wantStatus, wantIndustry string) {
		t.Helper()
		type listItem struct {
			PrecheckStatus string `json:"precheckStatus"`
			IndustryType   string `json:"industryType"`
		}
		items := readResponse[itemResponse[listItem]](t, requestJSON(handler, "GET", listPath, nil), 200).Items
		if len(items) != 1 || items[0].PrecheckStatus != wantStatus || items[0].IndustryType != wantIndustry {
			t.Fatalf("预审状态和行业应为 %q/%q，实际列表为 %+v", wantStatus, wantIndustry, items)
		}
	}
	assertListPrecheck(path, "", "")
	_, err = service.db.Exec(t.Context(), `INSERT INTO filing_prechecks
		(filing_id, revision, materials) VALUES ($1, 1, '[]')`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertListPrecheck(path, "queued", "")
	if _, err := service.db.Exec(t.Context(), `UPDATE business_cases
		SET industry_type='银行' WHERE id=$1`, item.ID); err != nil {
		t.Fatal(err)
	}
	assertListPrecheck(path, "queued", "银行")
	for _, status := range []string{"running", "succeeded", "failed"} {
		_, err := service.db.Exec(t.Context(), `UPDATE filing_prechecks
			SET status=$2, industry_type='卫生' WHERE filing_id=$1 AND revision=1`, item.ID, status)
		if err != nil {
			t.Fatal(err)
		}
		assertListPrecheck(path, status, "银行")
		if status == "succeeded" {
			institutionPath := "/api/v1/institution/filings?q=QA-PRECHECK-LIST&institution=" + url.QueryEscape("测评中心")
			assertListPrecheck(institutionPath, "", "")
		}
	}
	if _, err := service.db.Exec(t.Context(), `UPDATE filing_prechecks
		SET status='succeeded' WHERE filing_id=$1 AND revision=1`, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.db.Exec(t.Context(), `UPDATE filing_material_policy SET version=version+1`); err != nil {
		t.Fatal(err)
	}
	assertListPrecheck(path, "", "银行")
}
