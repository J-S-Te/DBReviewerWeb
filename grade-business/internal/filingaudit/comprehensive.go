package filingaudit

import (
	"context"
	"slices"
	"strings"
)

// ComprehensiveItem 保存单个事实或关系的核对结果及原件坐标。
type ComprehensiveItem struct {
	storageGapOnly bool       // 逐类事实仅存储位置证据不足，供同批终审归并。
	ObjectID       string     `json:"objectId,omitempty"`
	Domain         string     `json:"domain"`
	Key            string     `json:"key"`
	Subject        string     `json:"subject"`
	Status         string     `json:"status"`
	Message        string     `json:"message"`
	Evidence       []Evidence `json:"evidence,omitempty"`
}

// ComprehensiveReview 保存全面审核明细。查验范围与最终问题数量分别统计。
type ComprehensiveReview struct {
	// RelationWindows 仅供同版断点续审，保存窗口摘要及已验收明细的索引，不进入终审发布结果。
	RelationWindows   map[string]RelationWindowReceipt `json:"relationWindows,omitempty"`
	RelationRetryable bool                             `json:"relationRetryable,omitempty"`

	RelationTotal   int                 `json:"relationTotal,omitempty"`
	RelationChecked int                 `json:"relationChecked,omitempty"`
	RelationPending int                 `json:"relationPending,omitempty"`
	Published       bool                `json:"published,omitempty"`
	Status          string              `json:"status"`
	Items           []ComprehensiveItem `json:"items"`
	Reviewed        int                 `json:"reviewed"`
	Unresolved      int                 `json:"unresolved"`
	SecondaryCalls  int64               `json:"secondaryCalls"`
	Limitations     []string            `json:"limitations,omitempty"`
}

// limit 用途 区分查验未执行与已核对后仍存疑。
// 参数 reason 为可公开的范围限制。
// 返回值 无。
func (r *ComprehensiveReview) limit(reason string) {
	r.Status = "partial"
	if !slices.Contains(r.Limitations, reason) {
		r.Limitations = append(r.Limitations, reason)
	}
}

// PlanComprehensive 用途 在终审前核对同图事实、逐类数据与个人权益损害论证。
// 参数 docs 为主材，batch 为已完成的首轮和跨章回执。
// 返回值 本次逐项记录和需要进入原终审管线的确定性冲突。
func PlanComprehensive(docs []Document, batch BatchResult) (*ComprehensiveReview, []AuditSubcheck) {
	out := &ComprehensiveReview{Status: "complete", Items: []ComprehensiveItem{}}
	objects := semanticObjects(docs)
	var extra []AuditSubcheck
	var known []reviewFinding
	loaded := false
	for _, object := range objects {
		// 同一报告内的论证核验不依赖备案表配对成功。
		if !object.unresolved {
			for _, doc := range object.documents {
				if doc.Kind == report {
					out.Items = append(out.Items, personalImpactReview(doc, object.id)...)
				}
			}
		}
		if object.unresolved || len(object.documents) != 2 {
			out.limit("有材料未唯一配对，未据此执行跨材料一致性核验。")
			continue
		}
		filing, doc := object.documents[0], object.documents[1]
		for _, item := range comprehensiveData(filing, doc) {
			item.ObjectID = object.id
			item.Subject = maskPersonalData(item.Subject)
			item.Message = maskPersonalData(item.Message)
			out.Items = append(out.Items, item)
			if item.Status == "defect" && len(item.Evidence) >= 2 {
				if !loaded {
					known = localCarriedGradeConflicts(docs)
					loaded = true
				}
				if slices.ContainsFunc(known, func(f reviewFinding) bool {
					return f.Subject == item.Subject && len(f.Evidence) == 2 &&
						f.Evidence[0].materialKey() == item.Evidence[0].materialKey() &&
						f.Evidence[0].Location == item.Evidence[0].Location &&
						f.Evidence[1].materialKey() == item.Evidence[1].materialKey() &&
						f.Evidence[1].Location == item.Evidence[1].Location
				}) {
					continue
				}
				check := AuditSubcheck{RuleID: carriedDataRuleID, Key: item.Key, Title: "表六与报告数据分级 · " + item.Subject,
					Message: item.Subject + "：" + item.Message, Status: "issue_found", Evidence: slices.Clone(item.Evidence[:2])}
				setFieldOccurrence(&check, filing, item.Evidence[0].Location)
				extra = append(extra, check)
			}
		}
	}
	if batch.Coverage != nil {
		out.Items = append(out.Items, comprehensiveTopology(batch.Coverage.Subchecks)...)
	}
	if batch.Quality == nil || batch.Quality.Status != "complete" {
		out.limit("文字质量复核未完整执行。")
	}
	if batch.Relations != nil {
		if batch.Relations.Status == "partial" && len(batch.Relations.Limitations) == 0 {
			out.limit("跨章复核未完整执行，未返回具体原因。")
		}
		out.RelationTotal = batch.Relations.RelationTotal
		out.RelationRetryable = batch.Relations.RelationRetryable
		for _, item := range batch.Relations.Items {
			switch item.Status {
			case "checked":
				out.RelationChecked++
			case "pending":
				out.RelationPending++
			}
		}
		out.Items = append(out.Items, batch.Relations.Items...)
		for _, reason := range batch.Relations.Limitations {
			out.limit(reason)
		}
		out.SecondaryCalls = batch.Relations.SecondaryCalls
	} else {
		out.limit("本次未执行跨章模型复核，仅汇总已有核对结果。")
	}
	return out, extra
}

// ReviewRelations 用途 仅将已验证的模型跨章回执纳入快照，本地字段按当前原件重新计算。
// 参数 ctx 携带审核授权和预算，docs 为原件，first 为首轮审核覆盖记录。
// 返回值 已绑定证据的跨章关系和未能执行的原因。
func (d *ModelClient) ReviewRelations(ctx context.Context, docs []Document, first *Coverage) *ComprehensiveReview {
	return d.ReviewRelationsResuming(ctx, docs, first, nil)
}

// ReviewRelationsResuming 用途 仅补审同版同对象未完成的跨章窗口，按本轮材料重算范围限制。
// 参数 ctx 携带授权和预算，docs 为本次原件，first 为首轮覆盖，previous 为上次未完成回执，可为空。
// 返回值 本轮已验收的跨章明细与范围限制，仍有未完成窗口时附带内部续审索引。
func (d *ModelClient) ReviewRelationsResuming(ctx context.Context, docs []Document, first *Coverage,
	previous *ComprehensiveReview,
) *ComprehensiveReview {
	out := &ComprehensiveReview{Status: "complete"}
	if !TargetImagesAuthorized(ctx) && slices.ContainsFunc(docs, hasTargetVisionMaterial) && (first == nil || first.VisionSkipReason == "") {
		out.limit("未授权目标图像外发，未执行模型识图。")
	}
	d.reviewRelations(ctx, semanticObjects(docs), out, first, previous)
	return out
}

// Finalize 用途 使用终审后的子项状态建立同对象证据清单，独立呈现实例及论证结果。
// 参数 docs 为本次主材，coverage 为终审结果，secondaryCalls 为实际追加的模型调用数。
// 返回值 无。
func (r *ComprehensiveReview) Finalize(docs []Document, coverage *Coverage, secondaryCalls int64) {
	if coverage.classifyReviewGaps() {
		r.limit("基础审核有未完成的核验，详见技术未完成项。")
	}
	if coverage.VisionSkipReason != "" {
		r.limit(coverage.VisionSkipReason)
	}
	owners := make(map[materialKey]string)
	fields := slices.Clone(coverage.Subchecks)
	for _, object := range semanticObjects(docs) {
		if !object.unresolved && len(object.documents) == 2 && !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
			return strings.HasPrefix(check.Key, "core_") && check.target.materialKey() == object.documents[0].materialKey()
		}) {
			fields = append(fields, semanticCoreMatrixWithDatePolicy(object, true)...)
		}
		for _, doc := range object.documents {
			owners[doc.materialKey()] = object.id
			owners[redactEvidence(doc.evidenceAt("", "")).materialKey()] = object.id
			if doc.Kind == report && !object.unresolved {
				r.addCausalFacts(doc, object.id)
			}
		}
	}
	anchors := newConclusionSourceIndex(docs)
	roles := newEvidenceMaterialKinds(docs)
	r.addFields(fields)
	for i := range r.Items {
		item := &r.Items[i]
		if item.Status == "pending" {
			r.Unresolved++
		}
		if len(item.Evidence) > 0 && item.ObjectID == "" {
			item.ObjectID = owners[item.Evidence[0].materialKey()]
		}
		item.Evidence = roles.markBilateral(anchors.bindEvidence(item.Evidence))
		item.Evidence = item.Evidence[:min(len(item.Evidence), 4)]
		item.Subject = maskPersonalData(item.Subject)
		item.Message = maskPersonalData(item.Message)
	}
	r.SecondaryCalls = secondaryCalls
	r.Reviewed = len(r.Items)
	if r.Reviewed == 0 {
		r.limit("未取得可定位的核对明细。")
	}
}

// addFields 用途 汇总已实际执行的字段，保留同字段在不同附表和对象上的不同位置。
// 参数 checks 为终审后的逐项回执，图像记录已在终审前按实例取出。
// 返回值 无。
func (r *ComprehensiveReview) addFields(checks []AuditSubcheck) {
	type identity struct {
		key, scope, location, quote string
		material                    materialKey
	}
	seen := map[identity]int{}
	for _, check := range checks {
		if check.Status == "not_applicable" || len(check.Evidence) == 0 || check.Key == "" {
			continue
		}
		ref := check.Evidence[0]
		if ref.Kind == "image" || ref.Kind == "image_location" || !hasPhysicalReviewLocation(ref) {
			continue
		}
		id := identity{check.Key, check.ScopeKey, ref.Location, ref.Quote, ref.materialKey()}
		status := "pending"
		switch check.Status {
		case "checked":
			if !check.partial {
				status = "checked"
			}
		case "issue_found", "fail":
			if !IsAdvisoryText(check.Message) {
				status = "defect"
			}
		}
		domain := "field"
		if strings.HasPrefix(check.Key, "core_") {
			domain = "consistency"
		}
		item := ComprehensiveItem{Domain: domain, Key: check.Key, Subject: firstNonEmpty(check.Title, auditConclusionRuleTitles[check.RuleID], check.Key),
			Message: firstNonEmpty(check.Message, check.Title), Status: status, Evidence: check.Evidence}
		if prev, ok := seen[id]; ok {
			if status == "defect" || r.Items[prev].Status == "pending" && status == "checked" {
				r.Items[prev] = item
			}
			continue
		}
		seen[id] = len(r.Items)
		r.Items = append(r.Items, item)
	}
}

// addCausalFacts 用途 展示两类定级论证中已验证的客体、程度、具体后果，缺失不推断。
// 参数 doc 为本对象定级报告，owner 为该对象标识。
// 返回值 无。
func (r *ComprehensiveReview) addCausalFacts(doc Document, owner string) {
	for _, spec := range checkpointRegistry {
		if checkpointEvidenceKinds[spec.CheckpointID] != "causal" {
			continue
		}
		title := "业务信息"
		if spec.CheckpointID == "service_impact_reason" {
			title = "系统服务"
		}
		for i, ref := range localCausalEvidence(doc, spec) {
			role := []string{"受侵害客体", "损害程度", "具体后果"}[i]
			r.Items = append(r.Items, ComprehensiveItem{ObjectID: owner, Domain: "reasoning", Key: spec.CheckpointID,
				Subject: title + " · " + role, Status: "checked", Message: ref.Quote, Evidence: []Evidence{ref}})
		}
	}
}

// Publish 用途 在基础规则结算前接入独立审核事实，并以最终覆盖状态汇总明细。
// 参数 docs 为主材，coverage 为覆盖账本，issues 和 checks 为既有问题和规则回执，level 为申报等级。
// 返回值 无，写入同批次待复核卡片和全面审核范围。
func (r *ComprehensiveReview) Publish(docs []Document, coverage *Coverage, issues []Issue, checks []Result, level int) {
	if level == 1 {
		// 与表六适用性保持一致，明确缺陷不能因申报等级被隐藏。
		r.Items = slices.DeleteFunc(r.Items, func(item ComprehensiveItem) bool {
			return item.Domain == "data" && item.Status == "pending"
		})
	}
	coverage.Comprehensive = r
	coverage.Conclusions = BuildAuditConclusionsWithResults(coverage, issues, checks, docs...)
	r.Finalize(docs, coverage, r.SecondaryCalls)
}
