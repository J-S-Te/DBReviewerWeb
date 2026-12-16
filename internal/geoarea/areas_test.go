package geoarea

import "testing"

func TestActiveAreaCityMapping(t *testing.T) {
	cases := map[string]string{
		"330800": QuzhouCityCode, "330802": QuzhouCityCode, "330881": QuzhouCityCode,
		"330200": NingboCityCode, "330203": NingboCityCode, "330282": NingboCityCode,
		"宁波": NingboCityCode, "宁波市": NingboCityCode, "海曙区": NingboCityCode,
	}
	for input, want := range cases {
		if got := CityCodeForArea(input); got != want {
			t.Errorf("CityCodeForArea(%q)=%q, want %q", input, got, want)
		}
	}
	if CityCodeForArea("331000") != "331000" {
		t.Fatal("台州目录城市应保留历史兼容")
	}
	if CityCodeForArea("330499") != "" {
		t.Fatal("未知区划不应推断城市")
	}
}

func TestActiveAreasContainOnlyQuzhouAndNingbo(t *testing.T) {
	areas := ActiveAreas()
	if areas[QuzhouCityCode] == "" || areas[NingboCityCode] == "" {
		t.Fatal("活动区划缺少衢州或宁波市本级")
	}
	if areas["331000"] != "" {
		t.Fatal("台州不应加入本次活动登录区划")
	}
	if len(NingboAreas()) != 11 || len(QuzhouAreas()) != 7 {
		t.Fatal("区县数量不符合预期")
	}
	if len(ActiveAreaOptions()) != 18 {
		t.Fatal("活动入口含 7 个衢州选项和 11 个宁波选项")
	}
}
