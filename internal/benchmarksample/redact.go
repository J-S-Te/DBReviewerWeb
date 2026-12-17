package benchmarksample

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/filingcontract"
)

// 这些标签之后是实填主体，字段值中即使有模板词也应作为整体替换。
const privateFields = `
备案单位 单位名称 统一社会信用代码 单位地址 详细地址 邮政编码 行政区划代码
单位负责人 网络安全责任部门 网络安全管理部门 数据安全管理部门
网络安全联系人 数据安全联系人 联系人 姓名 职务 办公电话 移动电话 手机 电子邮箱
身份证号 直接负责的主管人员 定级责任单位 安全主管部门 填表人 备案编号
定级对象名称 定级对象编号 系统名称 子系统名称 移动应用软件名称
数据名称 数据管理责任部门 数据安全负责人 数据存储地点 数据存储位置
`

// 仅保留公开模板标签、封闭选项和规则所需的陈述关系。原文中的人名、单位、
// 系统、编号、地址、路径和其余非词表片段一律按同一案内的出现次序另行命名。
const vocabulary = `
网络安全等级保护备案表 网络安全等级保护定级报告 定级报告 备案表
备案日期 填表日期 盖章 定级日期 定级时间 单位基本情况 负责建设 运行维护
隶属关系 单位类型 行业类别 党委机关 政府机关 事业单位 企业 卫生 教育
本次备案定级对象数量 定级对象总数 定级对象情况 定级对象定级情况
定级对象类型 业务类型 业务描述 服务范围 服务对象
投入运行日期 投入运行时间 建设时间 网络部署范围 网络性质 互联情况
通信网络设施 信息系统 数据资源 云计算技术 移动互联技术 物联网技术
工业控制技术 大数据技术 互联网 业务专网 局域网 城域网 广域网 单位内部人员
社会公众人员 两者均包括 与其他行业系统连接 与本行业其他单位系统连接
与本单位其他系统连接 新技术新应用场景信息表 通用终端
专用终端 移动通信网 公共WIFI 专用WIFI 私有云 公有云 混合云 政务云
非云计算平台 本单位机房 外单位机房 国内第三方托管机房 境内 境外
数据摸底调查表 数据分类最小单元 数据类别 数据级别 数据等级
数据总量 每月新增数据量 数据来源
数据处理活动 数据流转 数据调用
网络安全保护义务 网络安全保护等级 安全保护等级 业务信息 系统服务
定级对象描述 责任主体 定级对象构成 承载业务 承载数据 安全责任
业务信息描述 系统服务描述 受到破坏时 所侵害的客体 所侵害客体
对相应客体的侵害程度 对侵害客体的侵害程度 的确定 矩阵表
公民、法人和其他组织的合法权益 社会秩序、公共利益 国家安全或地区安全、国计民生
一般损害 严重损害 特别严重损害 一般数据 重要数据 核心数据 个人信息
最终确定 较高者 定级结论 序号 业务功能描述
网络拓扑图 网络结构 网络边界 物理环境 安全措施 设备部署
未采用 采用 不是 不为 不属于 属于 归为 划为 定为 不含 包含
已评审 未评审 已审核 未审核 附件名称 其他 其它 是否
`

const checks = "☑☒☐✓✔√□■×○●"

var (
	privateLabel = regexp.MustCompile(`^(?:[0-9]{1,2})?(?:` +
		strings.Join(strings.Fields(privateFields), "|") + `)$`)
	// 限定编号的位数和语境，不将任意数字、英文标识或标点串视为模板内容。
	templateParts = regexp.MustCompile(
		`(?:\b[0-9]{1,2} ?)?(?:` + strings.Join(strings.Fields(privateFields+vocabulary), "|") + `)` +
			`|表[一二三四五六]|为?第[一二三四五1-5]级|(?:[一二三四五]|\b[1-5])、|（[一二三四五]）` +
			`|^[是否有无]$|[是有] ?[` + checks + `]? ?[否无]|[` + checks + `] ?[是否有无]` +
			`|[` + checks + `，。；、：:（）() ]`)
	generatedAlias = regexp.MustCompile(`〔代称[1-9][0-9]{0,5}〕`)
)

// aliases 仅在一次 Build 期间持有同值关系，不跨样本复用或导出对应表。
type aliases map[string]string

// value 用途 为同一对材料中的每个非模板值分配不依赖原文特征的代称。
// 参数 raw 为白名单以外的原始片段。
// 返回值 不可由样本还原的代称，空片段保持空白。
func (a aliases) value(raw string) string {
	if raw == "" {
		return ""
	}
	if a[raw] == "" {
		a[raw] = "〔代称" + strconv.Itoa(len(a)+1) + "〕"
	}
	return a[raw]
}

// line 用途 复用平台敏感信息识别，再由固定词表重建一段可公开文字。
// 参数 raw 为原段落，mask 为本案实填值替换器。
// 返回值 仅含模板词、勾选及案内代称的段落，不复制未识别片段。
func (a aliases) line(raw string, mask *strings.Replacer) string {
	raw = strings.Join(strings.Fields(raw), " ")
	if a[raw] != "" {
		return a[raw]
	}
	label, sep, value := splitField(raw)
	if privateLabel.MatchString(label) {
		return label + sep + a.value(value)
	}
	if filingcontract.RedactIssue(filingcontract.Issue{Message: raw}).Message != raw {
		// 两个号码可能被平台遮成同一个值，故仅用原文在内存里区分，绝不保留尾号。
		label, value, ok := strings.Cut(raw, "：")
		if ok && isTemplateLabel(label) {
			return label + "：" + a.value(strings.TrimSpace(value))
		}
		return a.value(raw)
	}
	// 零字节仅由替换器包围代称。原文一旦包含同一标记，整段替换。
	if strings.ContainsRune(raw, 0) {
		return a.value(raw)
	}
	var line strings.Builder
	for index, text := range strings.Split(mask.Replace(raw), "\x00") {
		if index%2 == 1 {
			line.WriteString(text)
			continue
		}
		start := 0
		for _, match := range templateParts.FindAllStringIndex(text, -1) {
			line.WriteString(a.value(text[start:match[0]]))
			line.WriteString(text[match[0]:match[1]])
			start = match[1]
		}
		line.WriteString(a.value(text[start:]))
	}
	return line.String()
}

// replacements 用途 在普通句子中先替换明确的敏感实填值，避免其片段因命中模板词而泄漏。
// 参数 无，接收者只包含两件材料的已知实填值。
// 返回值 优先匹配较长值的单次替换器，重叠名称按最长者处理。
func (a aliases) replacements() *strings.Replacer {
	values := slices.Sorted(maps.Keys(a))
	slices.SortStableFunc(values, func(x, y string) int { return len(y) - len(x) })
	pairs := make([]string, 0, len(values)*2)
	for _, value := range values {
		pairs = append(pairs, value, "\x00"+a[value]+"\x00")
	}
	return strings.NewReplacer(pairs...)
}

// isTemplateLabel 用途 防止个人信息前的自由文本冒充字段标签。
// 参数 label 为全角冒号前的候选标签。
// 返回值 整个候选文本恰好是一个已知标签时为真。
func isTemplateLabel(label string) bool {
	return label != "" && templateParts.FindString(label) == label
}

// splitField 用途 识别紧邻实填主体的字段标签，兼容模板的分散对齐和中英文冒号。
// 参数 line 为正文中的一整段文字。
// 返回值 去掉布局空格的字段名、分隔符及原实填值，纯标签的值为空。
func splitField(line string) (label, sep, value string) {
	if index := strings.IndexAny(line, ":："); index >= 0 {
		sep = ":"
		if line[index] != ':' {
			sep = "："
		}
		value = strings.TrimSpace(line[index+len(sep):])
		line = line[:index]
	}
	return strings.Join(strings.Fields(line), ""), sep, value
}

// bindFields 用途 在处理两件材料之前识别敏感字段，确保独立出现的同名值也按整值脱敏。
// 参数 body 为原件的段落和表格结构。
// 返回值 无，仅更新当前样本在内存中的同值关系。
func (a aliases) bindFields(body content) {
	for _, line := range body.paragraphs {
		label, _, value := splitField(strings.Join(strings.Fields(line), " "))
		if privateLabel.MatchString(label) {
			a.value(value)
		}
	}
	for _, table := range body.tables {
		for _, row := range table.Rows {
			for col := 1; col < len(row); col++ {
				label, _, previous := splitField(row[col-1].Text)
				if previous != "" || !privateLabel.MatchString(label) {
					continue
				}
				cell := row[col]
				for _, raw := range body.paragraphs[cell.FirstParagraph:cell.End] {
					value := strings.Join(strings.Fields(raw), " ")
					// 结论表和子系统清单相邻的是表头，不能降为实填值。
					if !strings.ContainsAny(value, checks) && !privateLabel.MatchString(value) &&
						!strings.HasSuffix(value, "安全保护等级") && value != "业务功能描述" {
						a.value(value)
					}
				}
			}
		}
	}
}
