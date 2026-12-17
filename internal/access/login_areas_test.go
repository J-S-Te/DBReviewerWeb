package access

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoginAreasCityScope(t *testing.T) {
	cases := []struct {
		city   string
		status int
		first  string
		count  int
		forbid string
	}{
		{"ningbo", 200, "330200", 11, "330800"},
		{"quzhou", 200, "330800", 7, "330200"},
		{"taizhou", 200, "331000", 10, "330800"},
		{"", 200, "", 0, "330802"},
		{"other", 400, "", 0, ""},
	}
	for _, tc := range cases {
		url := "/api/v1/auth/login-areas"
		if tc.city != "" {
			url += "?city=" + tc.city
		}
		rec := httptest.NewRecorder()
		loginAreas(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != tc.status {
			t.Errorf("city=%q status=%d want %d", tc.city, rec.Code, tc.status)
			continue
		}
		if tc.status != 200 {
			continue
		}
		var body struct {
			Items []struct{ Code, Label string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Items) != tc.count {
			t.Errorf("city=%q count=%d want %d", tc.city, len(body.Items), tc.count)
		}
		if tc.first != "" && (len(body.Items) == 0 || body.Items[0].Code != tc.first) {
			t.Errorf("city=%q first=%+v", tc.city, body.Items)
		}
		for _, item := range body.Items {
			if item.Code == tc.forbid {
				t.Errorf("city=%q 出现不应可见的 %s", tc.city, item.Code)
			}
		}
	}
}
