package filingaudit

import (
	"slices"
	"strings"
)

type summaryInput struct {
	Group             string            `json:"ruleGroup,omitempty"`
	Rules             []Rule            `json:"rules"`
	Unit              Unit              `json:"unit"`
	Files             []summaryFile     `json:"fileReviews"`
	Sources           []promptSource    `json:"sources"`
	ConfirmedFindings map[string]string `json:"confirmedFindings,omitempty"`
}

// newSummaryInput 用途为构建终审输入并告知模型后端已经保留的问题。
// 参数 group、rules、unit、reviews、sources、confirmed 为组别、目标规则、名录、前序结论、依据和已确认问题。
// 返回值 只含当前规则已知问题与脱敏依据的终审输入。
func newSummaryInput(group string, rules []Rule, unit Unit, reviews []summaryFile,
	sources []preparedSource, confirmed map[string]Result,
) summaryInput {
	findings := make(map[string]string)
	for _, rule := range rules {
		if item, ok := confirmed[rule.ID]; ok {
			findings[rule.ID] = maskPersonalData(item.Message)
		}
	}
	files := slices.Clone(reviews)
	for i := range files {
		files[i].Checks = slices.Clone(files[i].Checks)
		for j, item := range files[i].Checks {
			if item.Status == "fail" && item.Message != "" && strings.Contains(findings[item.RuleID], item.Message) {
				files[i].Checks[j].Message = ""
			}
		}
	}
	return summaryInput{group, rules, maskedUnit(unit), files, sourcePrompts(sources), findings}
}

// confirmedSummaryFindings 用途为提前收集可复用的矛盾和原件复算结果。
// 参数 files 为各份实际原件及已核验的单件和跨材料结果。
// 返回值 按规则编号索引的已确认问题及真实出处。
func confirmedSummaryFindings(files []reviewedDocument) map[string]Result {
	results := make([]Result, len(catalog))
	for i, rule := range catalog {
		results[i].RuleID = rule.ID
	}
	docs := make([]Document, 0, len(files))
	for _, file := range files {
		docs = append(docs, file.doc)
	}
	preserveVerifiedComparisons(results, files)
	preserveReportGradeConflicts(results, files)
	preserveFilingDateConflicts(results, files)
	preserveFilingFormFindings(results, docs)
	confirmed := make(map[string]Result)
	for _, item := range results {
		if item.Status == "fail" && len(item.Evidence) != 0 {
			confirmed[item.RuleID] = item
		}
	}
	return confirmed
}

// canReusePersonConflict 用途为判断主管人员规则是否已由一对明确的主材料完成判断。
// 参数 files 为实际归批的材料，finding 为已核验的双边冲突。
// 返回值 仅在主材料各一份且指向同一单对象、备案表人员项已审核且无专家意见时为真。
func canReusePersonConflict(files []reviewedDocument, finding Result) bool {
	if !finding.CrossMaterial || finding.Status != "fail" {
		return false
	}
	var formDoc, reportDoc *reviewedDocument
	for _, file := range files {
		switch file.doc.Kind {
		case form:
			if formDoc != nil {
				return false
			}
			formDoc = &file
		case report:
			if reportDoc != nil {
				return false
			}
			reportDoc = &file
		case ExpertOpinion:
			return false
		}
	}
	if formDoc == nil || reportDoc == nil || !slices.ContainsFunc(formDoc.checks, func(check Result) bool {
		return check.RuleID == "responsible_person" && check.Status == "pass" && len(check.Evidence) != 0
	}) {
		return false
	}
	fields := collect([]Document{formDoc.doc, reportDoc.doc})
	counts, _ := valuesFor(fields[form]["current_count"], objectCountValue)
	formNames, _ := valuesFor(fields[form]["system"], comparable)
	reportNames, _ := valuesFor(fields[report]["system"], comparable)
	return len(counts) == 1 && counts[0] == "1" && len(formNames) == 1 && slices.Equal(formNames, reportNames)
}
