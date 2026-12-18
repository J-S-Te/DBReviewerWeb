package aireview

import (
	"encoding/json"
	"strconv"
)

// DatasetRecord 保留审核产物的正式身份及原文，供管理员标注流水线读取。
type DatasetRecord struct {
	Key, Kind, Rule, Title, Message, Outcome string
	References                               []v2EvidenceRef
}

// DatasetRecords 校验已封存报告和解析发布的绑定，提取正式问题、待复核、缺口和未报单元。
// 台账只有路径和页码时保留补证任务，不把定位信息伪装成引文。
func DatasetRecords(raw []byte, job Job, publication string) ([]DatasetRecord, error) {
	if _, err := validateV2Result(raw, job, publication); err != nil {
		return nil, err
	}
	var result struct {
		v2ReviewDoc
		Ledger []struct {
			Unit             string `json:"unit_id"`
			Status, Verifier string
			Pages            []int
		} `json:"ledger"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	var records []DatasetRecord
	add := func(kind, id, status string, f v2Finding) {
		records = append(records, DatasetRecord{Key: kind + ":" + id, Kind: kind, Rule: f.Code, Title: f.Title, Message: f.Summary, Outcome: status, References: f.Evidences})
	}
	for _, x := range result.Issues {
		add("issue", x.IssueID, "ISSUE", x.v2Finding)
	}
	for _, x := range result.ReviewQueue {
		add("review", x.ItemID, "REVIEW_QUEUE", x.v2Finding)
	}
	for _, g := range result.Gaps {
		add("gap", g.GapID, "GAP", v2Finding{Code: g.Code, Title: "报告审核缺口", Summary: g.Reason, Evidences: []v2EvidenceRef{{Path: g.Path, Pages: g.Pages}}})
	}
	for i, l := range result.Ledger {
		switch l.Status {
		case "PASS", "NO_FINDING", "NOT_RUN", "SKIPPED":
			add("ledger", strconv.Itoa(i), l.Status, v2Finding{Code: l.Verifier, Title: "台账核查", Evidences: []v2EvidenceRef{{Path: l.Unit, Pages: l.Pages}}})
		}
	}
	return records, nil
}
