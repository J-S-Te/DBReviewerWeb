package filingaudit

import (
	"regexp"
	"strconv"
	"strings"
)

// 表六 06 允许多选，未成年人和敏感信息是两个可同时成立的维度。
type personalClass uint8

const (
	personalGeneral personalClass = 1 << iota
	personalSensitive
	personalMinor
	personalNone
)

type personalFact struct {
	class  personalClass
	field  string
	risk   string
	denied personalClass
	source Evidence
	name   Evidence
}

var (
	privacyExample = regexp.MustCompile(
		`例如|示例|样例|填写说明|是否|假设|如需|若涉及|如果涉及|其他平台|模拟|虚拟|测试数据|其他系统|` +
			`其它系统|(?:拟|计划|准备|将要)(?:采集|收集|接入|存储|使用|新增|处理|上线)|将来|未来|` +
			`暂未|待建设`)

	privacyNegative = regexp.MustCompile(
		`(?:未|不|无须|无需|没有|禁止|并非)(?:曾|再|直接)?(?:涉及|含|收集|保存|采集|存储|` +
			`记录|包含|包括|提供|留存|使用|处理|获取|属于)|排除|去除|删除|不予留存|` +
			`无(?:任何)?(?:个人信息|敏感个人信息|未成年人信息|身份证号|手机号|病历|银行卡号|人脸信息)`)
	privacyAnonymous           = regexp.MustCompile(`匿名化|匿名统计|不可复原|不可逆汇总|号段|统计量|样本总数|仅统计`)
	privacyBeforeAnonymization = regexp.MustCompile(`(?:采集|收集|保存|处理|存储).+(?:然后|后|再).*(?:匿名化|匿名统计)`)

	privacyNonData = regexp.MustCompile(
		`未成年人保护(?:制度|办法|法)|非未成年人|(?:指纹|人脸)识别(?:模块|设备|功能|算法)|` +
			`设备指纹|浏览器指纹|文件指纹|病历模板|脱敏规则|匿名化规则|字段示例|健康检查服务`)

	privacySubject = regexp.MustCompile(
		`申请人|联系人|办理人|经办人|用户|员工|患者|病人|个人|会员|居民|学生|职工|客户|自然人|儿童|` +
			`未成年人|访客|收件人|人员`)
	privacyNonPerson = regexp.MustCompile(`单位|企业|公司|机构|办公|客服|热线|公用|公共账号|设备|法人|对公|浏览器|文件指纹|服务器|商品`)

	privacyGeneralField = regexp.MustCompile(
		`手机号码?|身份证号码?|公民身份号码|护照号码?|姓名|个人信息|(?:个人|用户|员工|学生|居民|` +
			`申请人|患者|会员|收件人|联系人)(?:账号|邮箱|电子邮箱|电话|住址|工号|学号|地址|联系方式)|` +
			`学籍号`)
	privacySensitiveField = regexp.MustCompile(
		`敏感个人信息|个人敏感信息|生物识别信息|个人基因|` +
			`人脸(?:识别)?(?:特征|模板|数据|信息|样本)|指纹(?:模板|特征|信息)?|掌纹|声纹|虹膜|步态特征|` +
			`宗教信仰|残障人士身份|残疾人证|特定身份信息|医疗健康信息|` +
			`既往病史|家族病史|传染病史|生育信息|病历|健康档案|诊疗记录|就诊记录|用药记录|诊断记录|体检报告|检查检验报告|` +
			`患者处方|住院志|医嘱单|护理记录|麻醉记录|手术记录|` +
			`银行卡号|个人(?:银行|证券|基金|公积金|保险|支付)账[户号]|金融账户|个人征信|征信信息|` +
			`个人收入明细|个人交易流水|支付密码|行踪轨迹|连续定位轨迹|精确定位轨迹|` +
			`精准定位(?:轨迹|信息)|个人精准位置|车辆行驶轨迹|性取向|犯罪记录信息|` +
			`(?:居民)?身份证(?:件)?(?:照片|影印件|复印件|扫描件|正反面)|护照(?:照片|扫描件|复印件)`)
	privacyChild = regexp.MustCompile(`(?:不满|未满)(?:14|十四)周?岁|(?:14|十四)周?岁以下`)

	privacyAge = regexp.MustCompile(
		`(?:^|[^0-9])(?:[0-9]{1,2}周?岁?[至到~～—-])?([0-9]{1,2})周?岁(?:的)?(?:儿童|学生|学员|用户|人员|未成年人|患者|孩子)`)
	privacyContext = regexp.MustCompile(`在线问诊|问诊记录|就诊信息|信贷申请|信贷审批|贷款申请|心理咨询|宗教活动|精准定位|精确位置`)
)

// personalSelectionClass 用途 将一个已选标记映射为当前表六的申报类别。
// 参数 mark 是从值格逐项取出的勾选原文。
// 返回值 对应类别，空值或未知选项返回零。
func personalSelectionClass(mark string) personalClass {
	switch {
	case selectedFilingConditionOption(mark, "不涉及") != "":
		return personalNone
	case strings.Contains(mark, "未成年"):
		return personalMinor
	case strings.Contains(mark, "敏感"):
		return personalSensitive
	case strings.Contains(mark, "一般"):
		return personalGeneral
	}
	return 0
}

// personalAgeClass 用途 区分未成年人身份和不满十四周岁的额外敏感属性。
// 参数 text 为带明确对象或年龄范围的数据描述。
// 返回值 明确成立的属性，不能从学校、年级或行业推断年龄。
func personalAgeClass(text string) personalClass {
	if privacyChild.MatchString(text) {
		return personalMinor | personalSensitive
	}
	if m := privacyAge.FindStringSubmatch(text); m != nil {
		n, err := strconv.Atoi(m[1])
		if err == nil && n < 14 {
			return personalMinor | personalSensitive
		}
		if err == nil && n < 18 {
			return personalMinor
		}
	}
	if strings.Contains(text, "未成年人") {
		return personalMinor
	}
	return 0
}

// personalInformation 用途 从一个肯定陈述中识别具体字段及需要结合用途核实的组合。
// 参数 clause 为单一业务范围的数据清单或说明，不含相邻事实。
// 返回值 仅保留字段类别及固定词，不把原始身份值写入结论。
func personalInformation(clause string) personalFact {
	text := qualityPrivacyPlaceholder.ReplaceAllString(fieldText(clause), "")
	if privacyExample.MatchString(text) || privacyNegative.MatchString(text) {
		return personalFact{}
	}
	var fact personalFact
	var name, document, context bool
	for _, part := range strings.Split(text, "、") {
		if privacyNonData.MatchString(part) || privacyAnonymous.MatchString(part) && !privacyBeforeAnonymization.MatchString(part) ||
			privacyNonPerson.MatchString(part) && !privacySubject.MatchString(part) {
			continue
		}
		part = strings.ReplaceAll(part, "非敏感个人信息", "一般个人信息")
		if age := personalAgeClass(part); age != 0 {
			fact.class |= age
			if age&personalSensitive != 0 {
				fact.field = "不满十四周岁未成年人信息"
			} else if fact.field == "" {
				fact.field = "未成年人信息"
			}
		}
		if field := privacySensitiveField.FindString(part); field != "" {
			fact.class |= personalSensitive
			fact.field = field
		} else if field := privacyGeneralField.FindString(part); field != "" {
			fact.class |= personalGeneral
			if fact.field == "" {
				fact.field = field
			}
		}
		name = name || strings.Contains(part, "姓名")
		document = document || containsOne(part, []string{"身份证号", "公民身份号码", "护照号"})
		context = context || privacyContext.MatchString(part)
	}
	if fact.class&personalSensitive == 0 && fact.class&personalGeneral != 0 {
		switch {
		case name && document:
			fact.risk = "姓名与证件号码"
		case context:
			fact.risk = "个人标识与相关业务记录"
		}
	}
	return fact
}

// personalIdentifier 用途 供质量建议与表六结论按同一识别口径合并。
// 参数 text 是已定位的一项数据原文。
// 返回值 确认的字段，否定或不确定时返回空串。
func personalIdentifier(text string) string {
	return personalInformation(text).field
}

// personalMismatch 用途 只把同范围直接矛盾判为缺陷，组合风险单独交人工。
// 参数 selected 为表六全部勾选，fact 为本表或唯一配对报告的实填事实。
// 返回值 问题说明和是否为可证实的直接冲突。
func personalMismatch(selected personalClass, fact personalFact) (string, bool) {
	where := "表六数据名称"
	if fact.name.Location != "" {
		where = "定级报告对应数据项"
	}
	switch {
	case fact.denied&selected != 0:
		return "定级报告明确声明“" + fact.field + "”，与表六 06 实际勾选冲突，请核对两份材料的个人信息范围。", true
	case fact.class == 0:
		return "", false
	case selected&personalNone != 0:
		return where + "列有“" + fact.field + "”，表六 06 却勾选“不涉及”，请核对数据清单与勾选项。", true
	}
	var missing []string
	if fact.class&personalSensitive != 0 && selected&personalSensitive == 0 {
		missing = append(missing, "敏感个人信息")
	}
	if fact.class&personalMinor != 0 && selected&personalMinor == 0 {
		missing = append(missing, "未成年人个人信息")
	}
	if len(missing) > 0 {
		return where + "列有“" + fact.field + "”，表六 06 未选“" + strings.Join(missing, "、") + "”，请核对实际处理范围。", true
	}
	if fact.risk != "" && selected&personalSensitive == 0 {
		return where + "同时列出" + fact.risk + "，请核实能否关联到同一自然人及泄露后果，确认表六 06 是否涉及敏感个人信息。", false
	}
	return "", false
}

// comparePersonalSelection 用途 让本表实填和已配对报告共用一个勾选回执，直接冲突优先。
// 参数 doc、table 为当前备案表与物理表六，selected 为勾选集合，reported 为同项报告事实，out 为勾选回执。
// 返回值 无。
func comparePersonalSelection(doc Document, table filingSubcheckRows, selected personalClass, reported []personalFact, out *evaluation) {
	var facts []personalFact
	if input := carriedDataNameInput(doc, table); input.known {
		for _, candidate := range input.evidence {
			ref, ok := carriedValueAnchor(doc, candidate)
			if !ok {
				continue
			}
			for _, clause := range splitDataList(ref.Quote, "，,。；;\n") {
				fact := personalInformation(clause)
				if fact.class != 0 {
					fact.source = ref
					facts = append(facts, fact)
				}
			}
		}
	}
	var risk personalFact
	var note string
	for _, fact := range append(facts, reported...) {
		message, defect := personalMismatch(selected, fact)
		if message == "" {
			continue
		}
		if defect {
			out.Failed = []string{message}
			if fact.name.Location != "" {
				out.addEvidence(fact.name)
			}
			out.addEvidence(fact.source)
			return
		}
		risk = fact
		note = message
	}
	if note != "" {
		out.Manual = []string{note}
		if risk.name.Location != "" {
			out.addEvidence(risk.name)
		}
		out.addEvidence(risk.source)
	}
}
