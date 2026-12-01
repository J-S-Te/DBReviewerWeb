package filingaudit

import (
	"regexp"
	"strings"
)

var matrixSelectionMarker = regexp.MustCompile(`实际(?:已)?(?:勾选|涂黑|选中)|已(?:勾选|涂黑|选中)|(?:已选|所选)客体|(?:勾选项|涂黑单元格|选中单元格)\s*[:：]`)
var matrixSelectedTarget = regexp.MustCompile(`合法权益|社会秩序|公[众共]利益|国家安全|地区安全|国计民生`)
var matrixSelectedDamage = regexp.MustCompile(`一般损害|严重损害|特别严重损害`)
var matrixInstruction = regexp.MustCompile(`应当|应选|请选|可选择|示例|说明|未见|没有|无法|标记不清|未(?:实际)?(?:涂黑|勾选|选中)|[□☐]`)
var serviceMatrixLocation = regexp.MustCompile(`表\s*[二2２]|系统服务(?:安全保护等级)?矩阵`)
var businessMatrixLocation = regexp.MustCompile(`表\s*[一1１]|业务信息(?:安全保护等级)?矩阵`)

// isServiceMatrixIssue 用途 识别没有编号但明确涉及表二实际选择的旧式缺陷。
// 参数 text 为模型旧式失败说明。
// 返回值 有表二及矩阵选格核验语义时为真。
func isServiceMatrixIssue(text string) bool {
	return serviceMatrixLocation.MatchString(text) && (strings.Contains(text, "选格") ||
		strings.Contains(text, "勾选") || strings.Contains(text, "涂黑"))
}

// hasReadableServiceMatrix 用途 检查 R13 缺陷能否定位到报告中已选择的矩阵内容。
// 参数 observation 为发现描述，refs 为该发现的证据，index 为本轮原件出处。
// 返回值 引文显示实际选项，或报告图像附有具体可观察选择时为真。
func hasReadableServiceMatrix(observation string, refs []Evidence, index map[string]preparedSource) bool {
	for _, ref := range refs {
		for _, source := range index {
			if source.Prompt.Category != report || source.Prompt.Locator ||
				ref.Location == "" || ref.Location != source.Ref.Location || !sameFilingDocument(ref, source.Ref) {
				continue
			}
			if !belongsToServiceMatrix(source, index) {
				continue
			}
			if source.Prompt.Image && ref.Kind == "image" && describesMatrixSelection(observation) {
				return true
			}
			quote := strings.TrimSuffix(ref.Quote, "…")
			if !source.Prompt.Image && quote != "" && strings.Contains(source.Prompt.Text, quote) &&
				describesMatrixSelection(quote) && describesMatrixSelection(source.Prompt.Text) {
				return true
			}
		}
	}
	return false
}

// belongsToServiceMatrix 用途 将可见选格约束在系统服务矩阵的实际出处。
// 参数 source 为当前引用来源，index 为本轮全部材料位置。
// 返回值 原件明确指向表二且无表一归属冲突时为真。
func belongsToServiceMatrix(source preparedSource, index map[string]preparedSource) bool {
	label := source.Ref.Location + " " + source.Prompt.Text
	if businessMatrixLocation.MatchString(label) {
		return false
	}
	if serviceMatrixLocation.MatchString(label) {
		return true
	}
	if !source.Prompt.Image {
		return false
	}
	for _, candidate := range index {
		if sameFilingDocument(source.Ref, candidate.Ref) && source.Ref.Location == candidate.Ref.Location &&
			serviceMatrixLocation.MatchString(candidate.Prompt.Text) {
			return true
		}
	}
	return false
}

// describesMatrixSelection 用途 识别已标记的客体与损害程度，排除标题和未选择的模板。
// 参数 text 为原件引文或直接关联图像的观察。
// 返回值 至少有一段明确说明实际选择时为真。
func describesMatrixSelection(text string) bool {
	for _, sentence := range actualLevelSentences(text) {
		if !matrixInstruction.MatchString(sentence) && matrixSelectionMarker.MatchString(sentence) &&
			matrixSelectedTarget.MatchString(sentence) && matrixSelectedDamage.MatchString(sentence) {
			return true
		}
	}
	return false
}
