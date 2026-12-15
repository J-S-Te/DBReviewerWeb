package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var mergedReportFacts = map[string]*regexp.Regexp{
	"report_data_system_scope": regexp.MustCompile(
		`(?:系统(?:主要)?(?:承载|处理|产生)(?:的)?(?:业务)?数据(?:主要)?(?:包括|包含|分为)[：:]?[^。；;
]{2,120}|(?:所有|全部|上述)数据仅(?:由|供|在)?(?:本|该)系统(?:自身|本身)?(?:处理|使用|存储))`),
	"report_data_categories": regexp.MustCompile(
		`(?:承载的数据|处理的数据|业务数据)(?:主要)?(?:包括|包含|分为)[：:]?[^。；;\n]{2,120}`),
	"report_data_classification": regexp.MustCompile(
		`[^。；;\n，,]{2,100}(?:均为|均属于|均划分为)(?:一般数据|重要数据|核心数据)`),
	"report_data_exchange": regexp.MustCompile(
		`(?:所有数据|全部数据|上述数据)仅[^。；;\n]{2,28}(?:自身|本身)使用[，,](?:与|同)(?:其他|其它)系统(?:不存在|无)数据(?:交换|流转)(?:情况)?`),
}

// mergedReportReceipt 用途 补齐通过原句可确定、但被模型漏掉的合写报告字段回执。
// 参数 spec、job 为当前检查点和本轮已冻结的同对象来源。
// 返回值 精确可定位的报告自身事实。独立的跨文件或证书判断不参与复用。
func mergedReportReceipt(spec checkpointRegistration, job semanticJob) (Result, bool) {
	if spec.CheckpointID == "report_data_storage_location" {
		return mergedReportStorage(spec, job)
	}
	pattern := mergedReportFacts[spec.CheckpointID]
	var ref Evidence
	switch {
	case pattern != nil:
		for _, source := range job.sources {
			if !semanticTargetSource(spec, source, job.sources) || source.Ref.Kind != "" ||
				source.Prompt.Metadata.ObjectID != job.owner || nonActualProtectionText.MatchString(source.Prompt.Text) {
				continue
			}
			quotes := pattern.FindAllString(source.Prompt.Text, -1)
			if spec.CheckpointID == "report_data_system_scope" || spec.CheckpointID == "report_data_categories" {
				for _, statement := range countedDataLists(source.Prompt.Text) {
					if spec.CheckpointID == "report_data_categories" || systemDataList(statement) {
						quotes = append(quotes, statement)
					}
				}
			}
			for _, quote := range quotes {
				if ref.Quote != "" && comparable(ref.Quote) != comparable(quote) {
					return Result{}, false
				}
				ref = source.Ref
				ref.Quote = quote
			}
		}
	case spec.CheckpointID == "report_business_data_volume":
		ref = mergedReportDataVolume(spec, job)
	case spec.CheckpointID == "report_interconnection":
		for _, doc := range job.docs {
			if doc.Kind == report {
				ref = mergedReportInterconnection(spec, job, doc)
				break
			}
		}
	}
	if ref.Quote == "" {
		return Result{}, false
	}
	return Result{RuleID: spec.RuleID, Status: "pass", Message: "已核对报告原文所载实填事实",
		CheckKeys: []string{spec.CheckpointID}, Evidence: []Evidence{ref}}, true
}

// systemDataList 用途 区分本对象数据归属声明与没有主体的分类名单。
// 参数 statement 为已核实名单和数量的报告语句。
// 返回值 明确属于当前系统或对象时为真。
func systemDataList(statement string) bool {
	return strings.HasPrefix(statement, "本系统") || strings.HasPrefix(statement, "本次定级对象") || strings.HasPrefix(statement, "本定级对象")
}

var reportCloudDeployment = regexp.MustCompile(
	`(?:^|[，,。；;\n])\s*((?:本系统|该系统|系统)?部署在[^，,。；;\n]{1,90}(?:云平台|云环境))`)
var reportDatabaseDeployment = regexp.MustCompile(
	`(?:^|[，,。；;\n])\s*((?:在该平台内)?部署了[^，,。；;\n]{0,58}数据库服务器)`)
var multipleDeploymentSites = regexp.MustCompile(
	`(?:[两二三四五六七八九十多2-9]个|分别|、|[+＋]|云(?:平台|环境)(?:和|与|及|或))`)
var reportPersistentDatabase = regexp.MustCompile(
	`持久层(?:位于|部署于|部署在)[^，,。；;]{1,40}[，,]\s*(?:提供|承载|部署)[^，,。；;]{0,30}数据库`)
var reportSeparateStorage = regexp.MustCompile(
	`(?:数据(?:库)?(?:备份)?(?:存储|存放|保存)(?:在|于|位置|地点)|(?:主库|备份库)(?:设在|位于|存放|存储))`)

var nonPrimaryStorage = regexp.MustCompile(
	`测试(?:环境|数据|用|库|机房|服务器|系统|阶段|平台|场景|区)|用于测试|仅供测试|待定|演练|非生产|不存储|未存储|未使用|不使用|暂未|将来|迁移前|曾经|历史上`)
var reportActualStorage = regexp.MustCompile(
	`^(?:[^：:，,；;。]{0,24})数据(?:实际|均|主要)?(?:存储|存放|保存)(?:[于在]|(?:位置|地点)(?:为|是|[：:]))\s*([^：:，,；;。]{2,100})$`)
var reportStoragePlace = regexp.MustCompile(`云平台|云环境|政务云|私有云|公有云|数据中心|机房|机柜|服务器区`)
var reportDataVolumeContext = regexp.MustCompile(`数据(?:存储)?(?:总量|容量|体量|规模|增长量|量)`)

// reportStorageClause 用途 从报告实际数据描述中定位明确填写的主存储地点。
// 参数 text 为 R04 同一来源的正文片段。
// 返回值 连续原句；仅有数量、处理活动或备份地点时为空。
func reportStorageClause(text string) string {
	var location string
	for _, clause := range auditFactClauses(text) {
		match := reportActualStorage.FindStringSubmatch(clause)
		if match == nil || !reportStoragePlace.MatchString(match[1]) ||
			nonPrimaryStorage.MatchString(clause) || containsOne(clause, []string{"备份", "计划", "拟", "预计", "应当", "可存", "示例", "例如",
			"如果", "填写说明", "缺少", "未明确", "未说明", "是否", "尚未", "待核"}) {
			continue
		}
		if location != "" && location != clause {
			return ""
		}
		location = clause
	}
	return location
}

// specificStorageClause 用途 区分已经识别出的存储声明中的实际地点和笼统云类型。
// 参数 clause 为 reportStorageClause 已定位的原文短句。
// 返回值 存储地点可与表六的实际值对照时为真。
func specificStorageClause(clause string) bool {
	match := reportActualStorage.FindStringSubmatch(clause)
	return match != nil && carriedReportStoragePlace(match[1]) != ""
}

const processingLocationGap = "报告 R04 提到存储处理活动，尚不能确认主存储位置，请核实实际存放的机房或平台。"

// storageProcessingClause 用途 定位仅描述数据处理环节的存储原句，供人工核对背景。
// 参数 text 为当前报告 R04 的原文段落。
// 返回值 实际处理活动原句，无相关内容时为空，不能作为地点证据。
func storageProcessingClause(text string) string {
	for _, clause := range auditFactClauses(text) {
		if strings.Contains(clause, "存储") && containsOne(clause, []string{"处理活动", "处理环节", "处理过程"}) &&
			!nonActualProtectionText.MatchString(clause) && !batchSpeculation.MatchString(clause) &&
			!nonPrimaryStorage.MatchString(clause) && reportStorageClause(clause) == "" {
			return clause
		}
	}
	return ""
}

// reportDataVolumeClause 用途 识别报告中已实际填写的存储量或数据增长量。
// 参数 text 为同一报告的 R04 或 R06 原文块。
// 返回值 能定位的数据量原句，计划值和一般设备容量无需采用。
func reportDataVolumeClause(text string) string {
	for _, clause := range auditFactClauses(text) {
		if reportDataVolumeContext.MatchString(clause) && semanticScaleQuantity.MatchString(clause) &&
			!nonActualProtectionText.MatchString(clause) &&
			!containsOne(clause, []string{"计划", "拟", "预计", "可达", "最大可", "应当", "上限"}) {
			return clause
		}
	}
	return ""
}

// mergedReportDataVolume 用途 以报告自身已注明的当前数据量结清单边核验。
// 参数 spec、job 为数据量检查点及其同对象语义包。
// 返回值 可定位的实填原文；多处不同量级无法唯一解释时返回空。
func mergedReportDataVolume(spec checkpointRegistration, job semanticJob) Evidence {
	var ref Evidence
	for _, src := range job.sources {
		if !semanticCrossSectionSource(spec, src) || src.Prompt.Metadata.ObjectID != job.owner ||
			!hasPhysicalReviewLocation(src.Ref) {
			continue
		}
		quote := reportDataVolumeClause(src.Prompt.Text)
		if quote == "" {
			continue
		}
		if ref.Quote != "" {
			if comparable(ref.Quote) != comparable(quote) {
				return Evidence{}
			}
			continue
		}
		ref, ref.Quote = src.Ref, quote
	}
	return ref
}

// mergedReportStorage 用途 核验报告 R04 实填存储地点，或在无独立说明时核验同处部署。
// 参数 spec、job 为存储地点检查点及同对象已发送的原文。
// 返回值 可回查的实填回执或具体待核背景。无法定位时返回假。
func mergedReportStorage(spec checkpointRegistration, job semanticJob) (Result, bool) {
	var direct, processing Evidence
	var separate bool
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || meta.DocType != report || meta.SectionCode != "R04" ||
			meta.ObjectID != job.owner || src.Ref.Kind != "" || !hasPhysicalReviewLocation(src.Ref) {
			continue
		}
		line := src.Prompt.Text
		separate = separate || reportSeparateStorage.MatchString(line)
		if quote := reportStorageClause(line); quote != "" {
			if direct.Quote != "" && comparable(quote) != comparable(direct.Quote) {
				return Result{}, false
			}
			direct, direct.Quote = src.Ref, quote
		} else if processing.Quote == "" {
			processing, processing.Quote = src.Ref, storageProcessingClause(line)
		}
	}
	result := Result{RuleID: spec.RuleID, CheckKeys: []string{spec.CheckpointID}, Status: "pass"}
	if direct.Quote != "" {
		result.Evidence = []Evidence{direct}
		result.Message = "已核对报告 R04 所载实际数据存储地点"
		if !specificStorageClause(direct.Quote) {
			result.Status, result.Message = "manual", carriedStorageGeneric
		}
		return result, true
	}
	if !separate {
		if refs := mergedReportStorageDeployment(spec, job); len(refs) > 0 {
			result.Evidence = refs
			result.Message = "已核对报告 R02 所载云平台及该环境内实际部署的数据库服务器"
			return result, true
		}
	}
	if processing.Quote == "" {
		return Result{}, false
	}
	result.Status, result.Evidence = "manual", []Evidence{processing}
	result.Message = processingLocationGap
	return result, true
}

// mergedReportStorageDeployment 用途 从同一处实际部署识别云平台内的数据库服务器。
// 参数 spec、job 为存储地点检查点及其同对象语义包。
// 返回值 同段或相邻段落的唯一部署依据，证据不足时为空。
func mergedReportStorageDeployment(spec checkpointRegistration, job semanticJob) []Evidence {
	var site, database Evidence
	var databaseLine string
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || meta.DocType != report || meta.ObjectID != job.owner || src.Ref.Kind != "" {
			continue
		}
		line := src.Prompt.Text
		if meta.SectionCode != "R02" || !semanticCrossSectionSource(spec, src) ||
			src.Ref.WordAnchor.Paragraph == 0 || src.Ref.WordAnchor.Table != 0 ||
			nonActualProtectionText.MatchString(line) || nonPrimaryStorage.MatchString(line) ||
			batchSpeculation.MatchString(line) || strings.Contains(line, "备份") {
			continue
		}
		deployment := line
		if job.summary != nil && job.summary.Name != "" {
			if afterName, found := strings.CutPrefix(line, job.summary.Name); found {
				deployment = afterName
			}
		}
		for _, match := range reportCloudDeployment.FindAllStringSubmatch(deployment, 2) {
			if site.Quote != "" || multipleDeploymentSites.MatchString(match[1]) {
				return nil
			}
			site, site.Quote = src.Ref, match[1]
		}
		databaseQuote := reportPersistentDatabase.FindString(line)
		if match := reportDatabaseDeployment.FindStringSubmatch(line); match != nil {
			databaseQuote = match[1]
		}
		if databaseQuote != "" {
			if database.Quote != "" {
				return nil
			}
			database, database.Quote = src.Ref, databaseQuote
			databaseLine = line
		}
	}
	if site.Quote == "" || database.Quote == "" || site.materialKey() != database.materialKey() ||
		database.WordAnchor.Paragraph < site.WordAnchor.Paragraph ||
		database.WordAnchor.Paragraph > site.WordAnchor.Paragraph+1 {
		return nil
	}
	// 同一原段保留连续引文，避免只展示部署位置而丢失数据库依据。
	if site.Location == database.Location {
		start, end := strings.Index(databaseLine, site.Quote), strings.Index(databaseLine, database.Quote)
		if start < 0 || end <= start {
			return nil
		}
		site.Quote = databaseLine[start : end+len(database.Quote)]
		return []Evidence{site}
	}
	return []Evidence{site, database}
}

// mergedReportInterconnection 用途 复用已有实际互联识别，锁定当前报告同章中的明确陈述。
// 参数 spec、job、doc 为互联子项、已送审出处和同对象原件。
// 返回值 唯一事实方向下可定位的原文，正反冲突或只有旁证时返回空值。
func mergedReportInterconnection(spec checkpointRegistration, job semanticJob, doc Document) Evidence {
	claims := reportInterconnectionClaims(doc)
	if (len(claims.present) == 0) == (len(claims.absent) == 0) {
		return Evidence{}
	}
	for _, ref := range slices.Concat(claims.present, claims.absent) {
		for _, src := range job.sources {
			if src.Ref.materialKey() != ref.materialKey() || src.Ref.Location != ref.Location ||
				!strings.Contains(src.Prompt.Text, ref.Quote) || !semanticTargetSource(spec, src, job.sources) {
				continue
			}
			anchored := src.Ref
			anchored.Quote = ref.Quote
			return anchored
		}
	}
	return Evidence{}
}
