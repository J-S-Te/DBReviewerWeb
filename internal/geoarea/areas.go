package geoarea

import (
	"maps"
	"slices"
	"strings"
)

const NingboCityCode = "330200"

var ningbo = map[string]string{
	NingboCityCode: "宁波市",
	"330203":       "海曙区",
	"330205":       "江北区",
	"330206":       "北仑区",
	"330211":       "镇海区",
	"330212":       "鄞州区",
	"330213":       "奉化区",
	"330225":       "象山县",
	"330226":       "宁海县",
	"330281":       "余姚市",
	"330282":       "慈溪市",
}

// NingboAreas 用途为读取指定城市及下辖区县。
// 参数无。
// 返回值为含市本级和十个区县的独立映射。
func NingboAreas() map[string]string {
	return maps.Clone(ningbo)
}

// ActiveAreas 用途为汇总登录和驾驶舱使用的区划。
// 参数无。
// 返回值为已开放区划的代码与名称副本。
func ActiveAreas() map[string]string {
	areas := maps.Clone(quzhou)
	maps.Copy(areas, ningbo)
	maps.Copy(areas, taizhou)
	return areas
}

// ActiveAreaOptions 用途为生成已开放区划的入口选项。
// 参数无。
// 返回值为按既有城市顺序排列的选项。
func ActiveAreaOptions() []QuzhouAreaOption {
	items := append(QuzhouAreaOptions(), areaOptions(ningbo)...)
	return append(items, areaOptions(taizhou)...)
}

// RegulatorAreaOptions 用途为生成监管员的辖区选项。
// 参数无。
// 返回值为按区划代码排序的选项。
func RegulatorAreaOptions() []QuzhouAreaOption {
	return areaOptions(RegulatorAreas())
}

// areaOptions 用途为为区划添加登录页标签。
// 参数 areas 为区划代码和标准名称的映射。
// 返回值为按代码排序并标明本级的选项。
func areaOptions(areas map[string]string) []QuzhouAreaOption {
	items := make([]QuzhouAreaOption, 0, len(areas))
	for _, code := range slices.Sorted(maps.Keys(areas)) {
		name := areas[code]
		label := name
		if IsCityCode(code) {
			label += "本级"
		}
		items = append(items, QuzhouAreaOption{Code: code, Name: name, Label: label})
	}
	return items
}

// ActiveAreaCode 用途为查找已开放的区划代码。
// 参数 value 为标准名称或代码。
// 返回值为匹配的代码，未匹配时为空。
func ActiveAreaCode(value string) string {
	return areaCode(value, ActiveAreas())
}

// CityCodeForArea 用途为查询监管区划归属。
// 参数 value 为区划名称、简称或代码。
// 返回值为所属城市的代码，未知区划返回空串。
func CityCodeForArea(value string) string {
	code := RegulatorAreaCode(value)
	if code == "" {
		return ""
	}
	if IsCityCode(code) {
		return code
	}
	return cityCode(code)
}

// IsCityCode 用途为识别已开放的市级入口。
// 参数 code 为待检查的区划代码。
// 返回值为该代码是否对应市级入口。
func IsCityCode(code string) bool {
	switch code {
	case QuzhouCityCode, NingboCityCode, "331000":
		return true
	default:
		return false
	}
}

// cityCode 用途为从已识别的区划代码提取城市代码。
// 参数 districtCode 为已核实的区划代码。
// 返回值为城市代码，长度不符时为空。
func cityCode(districtCode string) string {
	for _, city := range []string{QuzhouCityCode, NingboCityCode, "331000"} {
		if districtCode == city {
			return city
		}
	}
	if len(districtCode) == 6 {
		return districtCode[:4] + "00"
	}
	return ""
}

// areaCode 用途为按名称或代码查找指定范围内的区划。
// 参数 value 为查询值，areas 为允许匹配的区划集合。
// 返回值为匹配的区划代码，未匹配时为空。
func areaCode(value string, areas map[string]string) string {
	value = strings.TrimSpace(value)
	for code, name := range areas {
		if value == code || value == name {
			return code
		}
	}
	return ""
}
