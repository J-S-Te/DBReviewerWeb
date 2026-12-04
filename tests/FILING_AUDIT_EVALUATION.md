# 备案材料审核评测

自动预审和人工复核后的召回率分别计算。每个样本以脱敏编号关联审核前冻结的缺陷标注和对应材料版本的结果。分层由标注集决定，可给一份材料同时标记扫描件、长报告、跨材料冲突等场景。

## 采集实际业务结果

1. 使用经授权的脱敏业务样本建立独立标注集。包含无缺陷的正常备案，记录每处缺陷的规则、对象、字段、脱敏附件号和原件位置。ZIP 成员另外填写 `memberPath`。在运行模型前固定标注、材料版本和评测口径。
2. 对同一模型与规则版本运行预审。由有权限的人员从 `GET /api/v1/filings/{id}/prechecks/{jobId}/issues?offset=0` 开始读取同一批次，依次沿 `nextOffset` 取完。将响应原有字段和请求的 `offset` 一并放入 `issuePages`。脱敏时统一样本编号、附件编号和对象别名，删去无需评分的文件名原文、引文、意见正文和审核人信息。ZIP 证据保留脱敏的 `备案.zip / 成员路径` 格式。
3. 自动阶段使用问题的原有 `status`，排除人工补录。对照原件完成整案人工复核后，由评测负责人填写 `reviewComplete: true`，并保留每条问题的 `review.decision`。已经人工确认的内容缺陷计入最终阶段。覆盖缺口须标为 `checked`，它表示核查了范围。遗漏的实际缺陷通过人工补录形成独立问题。
4. 有多处证据时用 `issueAnchors` 按 `issueId` 指明评分方案约定的主证据，须匹配该问题已有的附件、位置和 ZIP 成员路径。已确认的人工补录若只记录了外层 ZIP，可以由评测人员对照该批次归档原件核验包内成员，再在同一附件和同一位置下补填 `memberPath` 和 `memberPathVerified: true`，并在评测记录中保留核验依据。缺少对象、字段或可确定证据的确认问题会进入 `unscorable`。

命令从本地文件读取数据，不请求业务接口。

```bash
python3 tests/filing_audit_eval.py gold.json observed.json > report.json
```

报告分别提供 `automated`、`endToEnd`、`byRule` 和有标签时的 `byStratum`。未完成采集的样本在 `missingCases`，其标注缺陷仍进入召回分母。没有任何闭合复核时，`endToEnd` 为空。阶段内有缺失样本或无法匹配的确认问题时，`scoringComplete` 为假。无法匹配确认问题时精确率置空。不同分层允许重叠。

## 子项覆盖与证据定位评测

在黄金样本的 `cases[].subchecks` 中加入事先标注的应审子项。每条填 `ruleId`、`key`、`scopeKey`，相同规则和子项键下的不同设备、材料或区域各用自己的范围键。标注时根据同份冻结材料确定预期范围，保留与审核回执相同的范围键或在两侧一致脱敏。需要评价原件定位的子项可另外标注非空 `evidence` 列表。

为观测样本从 `GET /api/v1/filings/{id}/prechecks/{jobId}` 采集同一批次、同一材料版本的 `coverage.subchecks`，放到 `cases[].coverage` 下，与该批次的问题分页或扁平缺陷记录一并评测。保留每条 `ruleId`、`key`、`scopeKey`、`status` 和完整证据列表。证据仅保留脱敏的 `attachmentId`、`location`、适用的 `scopeId`、`visualRegionId`、`wordAnchor` 和归档成员。ZIP 成员可用 `memberPath`，或保留脱敏后的 `外层.zip / 成员路径` 格式。Word 表格证据保留同份文件的 `paragraph`、`table`、`row`、`column`。评分不需要报告原文或证据引文。

- `subcheckCoverage` 以全部标注子项为分母。唯一且身份匹配的回执计入 `recorded`，其中 `checked` 和 `issue_found` 计入 `verified`。`not_applicable`、`insufficient_evidence` 和 `execution_failed` 在 `byStatus` 单独计数。缺失、重复和计划外回执各有明细。旧批次缺 `scopeKey` 的回执无法匹配新版应审子项。
- `evidenceExactMatch` 以标有证据的子项为分母。观察到的完整原件位置集合与标注一致才计一次匹配。证据顺序或同一位置的重复项不影响结果。原件、归档成员、合订范围、图像区域或 Word 坐标不符，缺少双边证据之一，或者多返回其他位置时，均计入 `mismatched`。缺失或重复的对应子项列入 `missingSubchecks`，仍计入证据评分分母。
- 历史标注无需新增字段。只有标注包含 `subchecks` 时报告才追加子项覆盖指标，只有标有原件证据时才追加证据精确匹配指标。原有自动审核及人工复核缺陷评分仍按自己的标注计算。

## 必传材料单独验收

必传缺件来自预审批次的 `findings`，逐条内容审核接口的 `issuePages` 范围是材料内容及覆盖缺口。验收必传缺件可复用原来的扁平 `automated`、`final` 输入。对确实不存在的附件采用固定虚拟定位。例如将规则 `classification_report.missing` 编码为 `ruleId`，以 `classification_report` 为 `field`，用 `@missing` 和 `必传材料清单` 作为 `attachmentId` 与 `location`，`subject` 使用样本相同的脱敏对象名。按同一口径转换标注和已确认结果，并将这个分项的指标单独报告。

## 三方案离线比较

使用同一份冻结标注比较原流程、分流、分流加兜底。先用相同的材料原件、
规则、模型版本和采集口径运行三种实现，再按前文导出每案结果。记录实现版本，
并固定评测环境、预算、并发、缓存初始状态和人工复核口径。涉及多种模型时，
用统一的版本标识记录整个冻结配置，包括预先约定可被兜底路径调用的模型。

```bash
python3 tests/filing_audit_eval.py gold.json original.json \
  --compare routing.json routing-with-fallback.json > comparison.json
```

标注和三份结果均须提供相同的 `metadata.datasetVersion`、`metadata.ruleVersion`、
`metadata.modelVersion`，使用非空字符串。可在各方案的 `metadata.implementationVersion`
记录实际实现或构建标识，随质量报告原样输出。以下为仅演示输入形状的合成标注。

```json
{
  "metadata": {
    "datasetVersion": "fixture-1",
    "ruleVersion": "rules-1",
    "modelVersion": "model-profile-1"
  },
  "cases": [
    {"id": "case-a", "materialRevision": 7, "defects": []}
  ]
}
```

三份结果都须完整覆盖相同样本编号，顺序可不同。黄金标注与扁平结果逐案填写
`materialRevision`。使用 `issuePages` 时以完整分页的版本为准，若同时填写案级版本，
二者须一致。保留采集到的失败或不可用回执及其正确版本，质量报告会标记缺失阶段，
并将该案保留在分母内。漏采样本及样本或版本不一致会使比较报错。

每份结果可在 `cases[].metrics` 记录下列实测量。各项接受非负整数、`null` 或省略。
确实观测为零时填写 `0`。例如一案有两项人工待核并实际调用三次模型，其中一次
送图，模型有一笔用量回执缺失，自动预审耗时 1500 毫秒时，填写如下。

```json
{
  "manualReviewItems": 2,
  "modelRequests": 3,
  "visualRequests": 1,
  "totalTokens": null,
  "wallClockMs": 1500
}
```

| 字段 | 采集口径 |
| --- | --- |
| `manualReviewItems` | 自动预审完成、人工处置前同一批次的 `recommendation.pendingIssueCount`，即面向人工的内容待核项数。已确认缺陷和独立覆盖缺口另见质量报告。历史版本也须按同一口径采集。 |
| `modelRequests` | 整案各阶段实际发出的模型请求数，包含重试和 OCR。确认回执记录完整时，可使用整案模型用量汇总的 `calls`。 |
| `visualRequests` | 模型请求中实际发送图像的请求次数，包含送图的视觉模型和 OCR。可核对逐次请求的 `call_trace.imageCount` 和调用类型，每次请求只计一次。 |
| `totalTokens` | 整案实际输入 Token 与完成 Token 之和，完成 Token 已包含推理 Token。仅在计量完整且汇总的 `usageUnknownCalls` 为 0 时使用 `inputTokens + completionTokens`。 |
| `wallClockMs` | 同一批次自动预审的 `finishedAt - createdAt`，转成整数毫秒。包括排队及自动续审等待。 |

报告 `variants` 中的 `original`、`routing`、`routingWithFallback` 分别提供
原口径的 `quality` 和新增的 `operations`。质量报告保留漏报、误报、精确率、
分层、规则明细，以及有黄金子项证据时的精确定位指标。使用 `scoringComplete`
及缺失明细判断各阶段评分是否齐备。

`operations.byCase` 保存逐案测量。`operations.metrics` 按整组样本汇总请求、
Token 和人工待核总数。耗时以毫秒计，P50 使用中位数，P95 使用最近秩
`ceil(0.95 × 样本数)`。某指标只要有一案未知，该方案的相应总数或耗时分位数
便为 `null`，并在 `missingCases` 列出缺数样本。

## 可执行的合成样本

在仓库根目录运行以下命令。它验证分页、去重、人工补录、未闭合复核、归档定位、分层、子项覆盖、证据定位，以及三方案比较、版本约束和未知实测指标。

```bash
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s tests -p test_filing_audit_eval.py
```
