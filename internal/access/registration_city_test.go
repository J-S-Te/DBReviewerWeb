package access

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRegistrationAreasByCity 用途 验证各城市入口只提供本市选项，通用入口保留全部辖区。
// 参数 t 为测试上下文。
// 返回值 无，辖区数量、归属或入口参数校验不符时报告失败。
func TestRegistrationAreasByCity(t *testing.T) {
	handler := New(nil).Protect(http.NewServeMux())
	for _, tc := range []struct {
		query, prefix, firstCode string
		count                    int
	}{
		{"?city=ningbo", "3302", "330200", 11},
		{"?city=quzhou", "3308", "330800", 7},
		{"?city=taizhou", "3310", "331000", 10},
		{"", "", "330800", 28},
	} {
		rec := httptest.NewRecorder()
		path := authRoot + "/operator-registrations/areas" + tc.query
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var body struct {
			Items []struct{ Code, Label string }
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("%s 返回 %d，无法读取行政归属", path, rec.Code)
		}
		if len(body.Items) != tc.count || body.Items[0].Code != tc.firstCode {
			t.Errorf("%s 期望从%s开始的 %d 个选项，实际 %d 个", path, tc.firstCode, tc.count, len(body.Items))
			continue
		}
		for _, area := range body.Items {
			if !strings.HasPrefix(area.Code, tc.prefix) {
				t.Errorf("%s 包含外市选项 %s", path, area.Label)
			}
		}
	}
}

// TestRegistrationAreasInvalidCity 用途 确保异常入口参数不能退化为全部城市。
// 参数 t 为测试上下文。
// 返回值 无，非法请求未被拒绝时报告失败。
func TestRegistrationAreasInvalidCity(t *testing.T) {
	for _, query := range []string{"city=other", "city=", "city=ningbo&city=quzhou", "city=%zz"} {
		rec := httptest.NewRecorder()
		path := authRoot + "/operator-registrations/areas?" + query
		registrationAreas(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s 应拒绝，实际状态码 %d", query, rec.Code)
		}
	}
}

// TestRegistrationCityMatchesArea 用途 校验提交时市本级及区县的所属城市，保留通用注册兼容性。
// 参数 t 为测试上下文。
// 返回值 无，跨市或无效辖区通过校验、合法申请被拒时报告失败。
func TestRegistrationCityMatchesArea(t *testing.T) {
	for _, tc := range []struct {
		fields string
		valid  bool
	}{
		{`"cityCode":"330200","areaCode":"330200"`, true},
		{`"cityCode":"330200","areaCode":"330282"`, true},
		{`"cityCode":"330800","areaCode":"330802"`, true},
		{`"cityCode":"331000","areaCode":"331083"`, true},
		{`"cityCode":"330200","areaCode":"330802"`, false},
		{`"cityCode":"330200","areaCode":"331000"`, false},
		{`"cityCode":"330200","areaCode":"330299"`, false},
		{`"cityCode":"330200"`, false},
		{`"cityCode":"other","areaCode":"330203"`, false},
		{`"areaCode":"330802"`, true},
		{`"areaCode":null`, true},
	} {
		input := registrationInput{
			UnitName: "注册测试单位", CreditCode: "91000000FAKE00001F",
			ContactName: "测试联系人", Phone: "13" + strings.Repeat("0", 9), Username: "test-user",
			Password: privacyTestPassword,
		}
		if err := json.Unmarshal([]byte("{"+tc.fields+"}"), &input); err != nil {
			t.Fatal(err)
		}
		if normalizeRegistration(&input) != tc.valid {
			t.Errorf("%s 注册校验预期为 %v", tc.fields, tc.valid)
		}
	}
}
