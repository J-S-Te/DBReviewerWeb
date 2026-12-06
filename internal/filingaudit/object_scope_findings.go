package filingaudit

import "strings"

// materialObjectKeys 用途 建立附件到定级对象编号（缺失时对象名称）的映射。
// 参数 docs 为同批材料。
// 返回值 可识别对象的附件键表；公共或无法识别的材料不进入映射。
func materialObjectKeys(docs []Document) map[string]string {
	keys := make(map[string]string, len(docs))
	for _, doc := range docs {
		fields := reportedLevelFields(doc)
		key := ""
		if values := fields["object"]; len(values) != 0 {
			key = comparable(values[0].text)
		}
		if key == "" {
			if values := fields["system"]; len(values) != 0 {
				key = comparable(values[0].text)
			}
		}
		if key != "" && doc.AttachmentID != "" {
			keys[doc.AttachmentID] = key
		}
	}
	return keys
}

// objectKeyForSubject 用途 把发现的对象标识匹配到本批唯一的定级对象键。
// 参数 subject 为发现文本，keys 为本批对象键表。
// 返回值 唯一匹配的对象键；空、未知或歧义时返回空字符串。
func objectKeyForSubject(subject string, keys map[string]string) string {
	normalized := comparable(strings.TrimSpace(subject))
	if normalized == "" {
		return ""
	}
	matched := ""
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		if normalized == key || strings.Contains(normalized, key) || strings.Contains(key, normalized) {
			if matched != "" && matched != key {
				return ""
			}
			matched = key
		}
	}
	return matched
}

// enforceObjectScopedFindings 用途 丢弃发现中来自其他定级对象的证据，缺证时降为待核。
// 参数 checks 为终审规则结论，docs 为同批材料。
// 返回值 无；只修改对象可识别且证据跨对象的发现。
func enforceObjectScopedFindings(checks []Result, docs []Document) {
	keys := materialObjectKeys(docs)
	if len(keys) == 0 {
		return
	}
	for index := range checks {
		for findingIndex := range checks[index].findings {
			finding := &checks[index].findings[findingIndex]
			subject := objectKeyForSubject(finding.Subject, keys)
			if subject == "" {
				if strings.TrimSpace(finding.Subject) != "" {
					continue
				}
				// 主体缺失时仍禁止跨对象证据；仅保留公共单位信息。
				distinct := make(map[string]bool, len(finding.Evidence))
				for _, ref := range finding.Evidence {
					if globalPublicEvidence(ref) {
						continue
					}
					if key := keys[ref.AttachmentID]; key != "" {
						distinct[key] = true
					}
				}
				if len(distinct) <= 1 {
					continue
				}
				kept := make([]Evidence, 0, len(finding.Evidence))
				for _, ref := range finding.Evidence {
					if globalPublicEvidence(ref) {
						kept = append(kept, ref)
					}
				}
				finding.Evidence = kept
				finding.Kind = "pending"
				finding.Text = strings.TrimRight(strings.TrimSpace(finding.Text), "。") +
					"；引用包含多个定级对象材料，已丢弃并转人工复核。"
				continue
			}
			kept := make([]Evidence, 0, len(finding.Evidence))
			crossObject := false
			for _, ref := range finding.Evidence {
				material := keys[ref.AttachmentID]
				if material == "" || material == subject || globalPublicEvidence(ref) {
					kept = append(kept, ref)
					continue
				}
				crossObject = true
			}
			if !crossObject {
				continue
			}
			finding.Evidence = kept
			// 任意越对象引用即视为违约：丢弃该证据并整体降为业务待核，不能凭剩余单边证据继续确证。
			finding.Kind = "pending"
			finding.Text = strings.TrimRight(strings.TrimSpace(finding.Text), "。") +
				"；引用包含其他定级对象材料，已丢弃并转人工复核。"
		}
	}
}

// documentObjectID 用途 读取材料的定级对象编号（缺失时对象名称），作为协议级对象标识。
// 参数 doc 为已解析材料。
// 返回值 规范化对象键；无法识别时为空。
func documentObjectID(doc Document) string {
	fields := doc.proof.loadFields()
	if fields == nil {
		fields = reportedLevelFields(doc)
	}
	if values := fields["object"]; len(values) != 0 {
		if key := comparable(values[0].text); key != "" {
			return key
		}
	}
	if values := fields["system"]; len(values) != 0 {
		return comparable(values[0].text)
	}
	return ""
}

// scopeEvidenceByObject 用途 按发现对象丢弃来自其他对象来源的引文。
// 参数 subject 为发现对象标识，evidence 为已校验证据，index 为请求来源表。
// 返回值 过滤后的证据及是否发生丢弃；对象无法唯一识别时原样返回。
func scopeEvidenceByObject(subject string, evidence []Evidence, index map[string]preparedSource) ([]Evidence, bool) {
	keys := make(map[string]string, len(index))
	for _, source := range index {
		if source.Prompt.ObjectID != "" && source.Ref.AttachmentID != "" {
			keys[source.Ref.AttachmentID] = source.Prompt.ObjectID
		}
	}
	if len(keys) == 0 {
		return evidence, false
	}
	subjectKey := objectKeyForSubject(subject, keys)
	if subjectKey == "" {
		return evidence, false
	}
	kept := make([]Evidence, 0, len(evidence))
	dropped := false
	for _, ref := range evidence {
		key := keys[ref.AttachmentID]
		if key == "" || key == subjectKey {
			kept = append(kept, ref)
			continue
		}
		dropped = true
	}
	return kept, dropped
}

// enforceObjectScopedIssues 用途 在问题卡发布前丢弃来自其他定级对象的证据，越引用即整体降待核。
// 参数 issues 为已归并问题，docs 为同批材料。
// 返回值 对象可识别且存在跨对象引用的已被降级；其他问题原样保留。
func enforceObjectScopedIssues(issues []Issue, docs []Document) []Issue {
	keys := materialObjectKeys(docs)
	if len(keys) == 0 {
		return issues
	}
	for index := range issues {
		issue := &issues[index]
		subject := objectKeyForSubject(issue.Subject, keys)
		if subject == "" {
			if strings.TrimSpace(issue.Subject) != "" {
				continue
			}
			// 主体缺失时仍禁止跨对象证据；仅保留公共单位信息。
			distinct := make(map[string]bool, len(issue.Evidence))
			for _, ref := range issue.Evidence {
				if globalPublicEvidence(ref) {
					continue
				}
				if key := keys[ref.AttachmentID]; key != "" {
					distinct[key] = true
				}
			}
			if len(distinct) <= 1 {
				continue
			}
			kept := make([]Evidence, 0, len(issue.Evidence))
			for _, ref := range issue.Evidence {
				if globalPublicEvidence(ref) {
					kept = append(kept, ref)
				}
			}
			issue.Evidence = kept
			issue.Kind, issue.Status = "pending", "pending"
			issue.Message = strings.TrimRight(strings.TrimSpace(issue.Message), "。") +
				"；引用包含多个定级对象材料，已丢弃并转人工复核。"
			continue
		}
		kept := make([]Evidence, 0, len(issue.Evidence))
		crossObject := false
		for _, ref := range issue.Evidence {
			material := keys[ref.AttachmentID]
			if material == "" || material == subject || globalPublicEvidence(ref) {
				kept = append(kept, ref)
				continue
			}
			crossObject = true
		}
		if !crossObject {
			continue
		}
		issue.Evidence = kept
		issue.Kind, issue.Status = "pending", "pending"
		issue.Message = strings.TrimRight(strings.TrimSpace(issue.Message), "。") +
			"；引用包含其他定级对象材料，已丢弃并转人工复核。"
	}
	return issues
}
