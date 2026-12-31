package dataset

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type fact struct {
	Value  string `json:"value"`
	Status string `json:"status"`
	Pages  []int  `json:"pages"`
}

type record struct {
	Section     string `json:"section_code"`
	Category    string `json:"security_category"`
	Subcategory string `json:"sub_category"`
	Seam        string `json:"seam_origin"`
	Requirement fact   `json:"requirement_set"`
	Object      fact   `json:"target_object"`
	Control     fact   `json:"control_point"`
	Indicator   fact   `json:"indicator"`
	Result      fact   `json:"result_record"`
	Compliance  fact   `json:"compliance"`
}

type publication struct {
	Contract string `json:"contract"`
	Meta     struct {
		Version string `json:"contract_version"`
		Source  string `json:"source_sha256"`
		Total   int    `json:"total_physical_pages"`
	} `json:"meta"`
	Records []record `json:"item_records"`
}

var fieldNames = []string{"要求集", "测评对象", "控制点", "测评指标", "结果记录", "报载符合情况"}
var fieldKeys = []string{"requirement_set", "target_object", "control_point", "indicator", "result_record", "compliance"}

func validDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil && strings.ToLower(s) == s
}

// detailCandidate 将正式记录的六个字段逐项绑定原文和物理页。未决、冲突、跨页未闭合均保留为补证。
func detailCandidate(i int, section, cat, sub string, fields []fact, total int, blocked, fromPack bool) candidate {
	key := fmt.Sprintf("item_records[%d]", i)
	c := candidate{Key: "appendix:" + key, Kind: "appendix", Rule: "APPENDIX_D", Title: strings.TrimSpace(section + " · " + cat + " " + sub + " · 记录与符合情况"), Outcome: "record", Ref: key}
	if section == "" || cat == "" || len(fields) != 6 {
		blocked = true
	}
	for n, f := range fields {
		ev := evidence{Location: fieldNames[n], Quote: f.Value, Status: f.Status, Pages: f.Pages}
		if !(f.Status == "OK" || fromPack && f.Status == "") || !usable(ev) {
			blocked = true
		}
		for _, p := range ev.Pages {
			if p > total {
				blocked = true
			}
		}
		c.Evidence = append(c.Evidence, ev)
	}
	if blocked {
		c.Outcome = "incomplete"
	}
	return c
}

// isSupportedAppendixVersion 仅接受 2.x（>= 2.3）正式发布契约。
func isSupportedAppendixVersion(version string) bool {
	majorText, minorText, ok := strings.Cut(strings.TrimSpace(version), ".")
	if !ok || majorText == "" || minorText == "" || strings.Contains(minorText, ".") {
		return false
	}
	for _, s := range []string{majorText, minorText} {
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
	}
	major, err1 := strconv.Atoi(majorText)
	minor, err2 := strconv.Atoi(minorText)
	return err1 == nil && err2 == nil && major == 2 && minor >= 3
}

// appendixTasks 只消费 2.x（>= 2.3）正式发布，按阅读视图摘要绑定来源，不把报载结论变成标签。
func appendixTasks(raw []byte, source string) ([]candidate, error) {
	var p publication
	if json.Unmarshal(raw, &p) != nil || p.Contract != "dbdp-report-v2" || !isSupportedAppendixVersion(p.Meta.Version) || !validDigest(source) || p.Meta.Source != source || p.Meta.Total <= 0 {
		return nil, invalid
	}
	out := make([]candidate, 0, len(p.Records))
	for i, r := range p.Records {
		c := detailCandidate(i, r.Section, r.Category, r.Subcategory, []fact{r.Requirement, r.Object, r.Control, r.Indicator, r.Result, r.Compliance}, p.Meta.Total, r.Seam == "UNRESOLVED_SEAM", false)
		out = append(out, c)
	}
	return out, nil
}
