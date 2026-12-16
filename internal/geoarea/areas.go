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

// NingboAreas 返回宁波市及十个区县的标准代码和名称。
func NingboAreas() map[string]string {
	return maps.Clone(ningbo)
}

// ActiveAreas 返回当前开放登录和驾驶舱的两个城市区划。
func ActiveAreas() map[string]string {
	areas := maps.Clone(quzhou)
	maps.Copy(areas, ningbo)
	return areas
}

// ActiveAreaOptions 按区划编码返回当前开放登录入口的选项。
func ActiveAreaOptions() []QuzhouAreaOption {
	return append(QuzhouAreaOptions(), areaOptions(ningbo)...)
}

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

// ActiveAreaCode 将衢州或宁波的区县名称和代码归一为区划代码。
func ActiveAreaCode(value string) string {
	return areaCode(value, ActiveAreas())
}

// CityCodeForArea 将由名称或代码表示的区划归一为其所属城市代码。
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

// IsCityCode 判断区划代码是否是市级平台入口代码。
func IsCityCode(code string) bool {
	switch code {
	case QuzhouCityCode, NingboCityCode, "331000":
		return true
	default:
		return false
	}
}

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

func areaCode(value string, areas map[string]string) string {
	value = strings.TrimSpace(value)
	for code, name := range areas {
		if value == code || value == name {
			return code
		}
	}
	return ""
}
