package main

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
	"grade-business/migrations"
)

// TestCityAndCountyFilingScope 用途 验证各市直属与下辖数据同时可见，区县不越界，地市相互隔离。
// 参数 t 为测试上下文，使用独立数据库中的临时模式和合成账号。
// 返回值 无，列表或详情范围不符时测试失败。
func TestCityAndCountyFilingScope(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要独立测试库 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	_, _, org, _ := accessSubjects(t, db)
	cities := map[string][]string{
		"330800": {"330800", "330802", "330803", "330822", "330824", "330825", "330881"},
		"330200": {"330200", "330203", "330205", "330206", "330211", "330212", "330213", "330225", "330226", "330281", "330282"},
		"331000": {"331000", "331002", "331003", "331004", "331022", "331023", "331024", "331081", "331082", "331083"},
	}
	filings := map[string]string{}
	for _, areas := range cities {
		for _, code := range areas {
			unit := "辖区合成单位" + code
			var id string
			if err := db.QueryRow(t.Context(), `INSERT INTO directory_parties(kind,scope_name,name,code,district)
              VALUES('unit',$1,$1,$2,$3) RETURNING id::text`, unit, "91"+code+"7654321000", code).Scan(&id); err != nil {
				t.Fatal(err)
			}
			filings[code] = accessFiling(t, db, "SCOPE-"+code, unit, "权限机构甲", id, org)
		}
	}
	for city, areas := range cities {
		for _, area := range areas {
			want := areas
			if area != city {
				want = []string{area}
			}
			// 每个账号使用独立的测试路由与登录限流器，共享同一批城市数据。
			t.Run(area, func(t *testing.T) {
				verifyFilingScope(t, db, quzhouRegulatorRoutes(t, db), filings, area, want)
			})
		}
	}
}

// verifyFilingScope 用途 对同一真实会话同时核对列表和逐项详情的可见范围。
// 参数 t 为用例，db 为隔离库，hit 为会话请求函数，filings 为区划对应的备案。
// 参数 area 为登录区划，want 为该账号应能读取的全部区划。
// 返回值 无，发现超范围或遗漏记录时报告区划和状态差异。
func verifyFilingScope(t *testing.T, db *pgxpool.Pool, hit requestAccess,
	filings map[string]string, area string, want []string,
) {
	t.Helper()
	name := "scope-" + area
	if _, err := access.Provision(t.Context(), db, access.AccountInput{Username: name, Name: name, Role: access.Regulator,
		AreaCode: area, PersonKey: name, Password: testInitialPassword}); err != nil {
		t.Fatal(err)
	}
	cookie := accessLogin(t, hit, name, area)
	response := hit(cookie, "GET", "/api/v1/filings", nil, 200)
	var list struct{ Items []struct{ ID string } }
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Items) != len(want) {
		t.Fatalf("区划 %s 返回 %d 条，预期 %d 条，解析错误 %v", area, len(list.Items), len(want), err)
	}
	visible := map[string]bool{}
	for _, item := range list.Items {
		visible[item.ID] = true
	}
	for code, id := range filings {
		permitted := slices.Contains(want, code)
		if visible[id] != permitted {
			t.Errorf("登录区划 %s，目标区划 %s 预期可见=%v", area, code, permitted)
		}
		status := 404
		if permitted {
			status = 200
		}
		hit(cookie, "GET", "/api/v1/filings/"+id, nil, status)
	}
}
