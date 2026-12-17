package access

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"

	"grade-business/internal/geoarea"
	"grade-business/internal/httpx"
)

const quzhouCityCode = geoarea.QuzhouCityCode

var quzhouNames = geoarea.QuzhouAreas()
var ningboNames = geoarea.NingboAreas()
var activeNames = geoarea.ActiveAreas()
var districtNames = geoarea.RegulatorAreas()

var cityDistricts = map[string][]string{
	quzhouCityCode:         slices.Sorted(maps.Keys(quzhouNames)),
	"331000":               {"331000", "331002", "331003", "331004", "331022", "331023", "331024", "331081", "331082", "331083"},
	geoarea.NingboCityCode: slices.Sorted(maps.Keys(ningboNames)),
}

// activeAreaCode 将城市入口参数归一为当前开放的城市代码。
func activeAreaCode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ningbo", geoarea.NingboCityCode:
		return geoarea.NingboCityCode
	case "quzhou", geoarea.QuzhouCityCode:
		return geoarea.QuzhouCityCode
	case "taizhou", "331000":
		return "331000"
	default:
		return ""
	}
}

// requiresCityLogin 判断账号是否必须通过城市专属入口登录（宁波、衢州）。
func requiresCityLogin(areaCode string) bool {
	city := geoarea.CityCodeForArea(areaCode)
	return city == geoarea.QuzhouCityCode || city == geoarea.NingboCityCode
}

// loginAreas 用途为按驾驶舱地图范围向所有登录入口提供相同辖区。
// 参数 w 为匿名查询响应，请求参数不改变发布的地图范围。
// 返回值 无。
func loginAreas(w http.ResponseWriter, r *http.Request) {
	type option struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	values := r.URL.Query()["city"]
	city := ""
	if len(values) > 1 {
		httpx.Error(w, 400, "invalid_city", "登录入口城市无效。")
		return
	}
	if len(values) == 1 && strings.TrimSpace(values[0]) != "" {
		city = activeAreaCode(values[0])
		if city == "" {
			httpx.Error(w, 400, "invalid_city", "登录入口城市无效。")
			return
		}
	}
	items := make([]option, 0)
	if city != "" {
		for _, area := range geoarea.RegulatorAreaOptions() {
			if geoarea.CityCodeForArea(area.Code) == city {
				items = append(items, option{Code: area.Code, Label: area.Label})
			}
		}
	}
	httpx.JSON(w, 200, struct {
		Items []option `json:"items"`
	}{Items: items})
}

type dashboardArea struct {
	Name      string   `json:"name"`
	Districts []string `json:"districts"`
}

// quzhouDashboard 返回监管驾驶舱可展示的区划。
// 参数 areaCode 为账号绑定的行政区代码。
// 返回值 当前监管区划及下属区县的地图范围，其他账号返回 nil。
func quzhouDashboard(areaCode string) *dashboardArea {
	if districtNames[areaCode] == "" {
		return nil
	}
	area := &dashboardArea{Name: districtNames[areaCode]}
	for _, district := range districtCodes(areaCode) {
		area.Districts = append(area.Districts, districtNames[district])
	}
	return area
}

// districtCodes 返回市级账号所辖区划或区县账号的单一区划。
// 参数 areaCode 为账号绑定的行政区代码。
// 返回值 可见的区划代码，无法识别时返回空范围。
func districtCodes(areaCode string) []string {
	if codes := cityDistricts[areaCode]; len(codes) != 0 {
		return codes
	}
	if districtNames[areaCode] != "" {
		return []string{areaCode}
	}
	return nil
}

// RegulatorAreaNames 返回监管员可见区划的编码及标准名称。
// 参数 ctx 为带已验证会话的查询上下文。
// 返回值 非监管员返回 nil，监管员只返回授权区划，未知区划返回空映射。
func RegulatorAreaNames(ctx context.Context) map[string]string {
	actor, ok := Current(ctx)
	if !ok || actor.Role != Regulator {
		return nil
	}
	areas := make(map[string]string)
	for _, code := range districtCodes(actor.AreaCode) {
		areas[code] = districtNames[code]
	}
	return areas
}

// subjectDistricts 返回机构/运营者主体本身所属区县的编码与名称。
// 参数 actor 为已验证的机构或运营者身份。
// 返回值 主体所在区县范围；无区县信息时回退到主体所属城市。
func subjectDistricts(actor Principal) []string {
	raw := strings.TrimSpace(actor.SubjectDistrict)
	if raw != "" {
		code := geoarea.RegulatorAreaCode(raw)
		if code != "" {
			if geoarea.IsCityCode(code) {
				return districtScopeForCity(code)
			}
			return []string{code, districtNames[code]}
		}
	}
	if actor.CityCode != "" {
		return districtScopeForCity(actor.CityCode)
	}
	return []string{}
}

// districtScopeForCity 将市级区划展开为其下辖区县及市本级。
func districtScopeForCity(city string) []string {
	codes := districtCodes(city)
	if len(codes) == 0 {
		return []string{}
	}
	result := make([]string, 0, 2*len(codes))
	for _, code := range codes {
		result = append(result, code, districtNames[code])
	}
	return result
}

// Districts 用途 为辖区查询提供当前账号或内部任务可访问的标准区县名称与编码。
// 参数 ctx 为请求上下文。
// 返回值 管理员或明确授权的后台任务返回 nil，匿名请求返回非 nil 的空范围。
func Districts(ctx context.Context) []string {
	actor, ok := Current(ctx)
	if !ok {
		if ctx.Value(taskDistrictKey{}) == true {
			return nil
		}
		return []string{}
	}
	if actor.Role == SystemAdmin {
		return nil
	}
	if actor.Role == OrgAdmin || actor.Role == Operator {
		return subjectDistricts(actor)
	}
	areas := RegulatorAreaNames(ctx)
	if areas == nil {
		return []string{}
	}
	result := make([]string, 0, 2*len(areas))
	for code, name := range areas {
		result = append(result, code, name)
	}
	if areas["331000"] != "" {
		result = append(result, "台州")
	}
	if areas[geoarea.NingboCityCode] != "" {
		result = append(result, "宁波")
	}
	return result
}
