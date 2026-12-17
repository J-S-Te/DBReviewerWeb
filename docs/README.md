# Web 文档索引

[回到仓库首页](../README.md) · [原型与预览](../design/README.md) · [OpenAPI](../api/openapi.yaml)

## 开发与发布

| 任务 | 入口 |
| --- | --- |
| 本地启动、账号配置、数据库与验收 | [平台运行手册](deployment/platform.md) |
| Web 按变更测试、发布与回退 | [流水线](../.github/workflows/ci-cd.yml) · [范围选择](../deploy/ci_scope.py) · [测试服发布验证](deployment/platform.md#github-测试服发布验证) |
| 独立报告审核 | [权限与接口](review/AI_REVIEW_INTEGRATION.md) · [镜像、切换和回滚](review/report-review-independent-release.md) |
| 备案审核服务 | [平台接入](deployment/platform.md#备案详情的-ai-预审) · [独立服务发布](deployment/filing-reviewer.md) · [规则关系](architecture/audit-rule-relationships.md) |
| 内网发布 | [Gitea 与 Ubuntu](deployment/platform.md#gitea-发布到-ubuntu) |

除非另有说明，命令在仓库根目录运行。独立报告审核使用 `web/dist-report-review/`，
Web 使用 `web/dist/`。两套构建共用 `web/package.json` 和锁文件。

## 产品与业务

- [产品需求](product/)包含[信息架构](product/信息架构与导航结构V2.md)、[页面清单](product/系统页面清单.md)、[角色权限](product/角色与权限清单.md)和[功能基线](product/软件开发功能清单（原型基线版）.md)。
- [业务设计](business/)按办理流程组织，主要入口有[三端工作台](business/BUSINESS_WORKBENCH.md)、[运营者备案](business/BUSINESS_OPERATOR_FILING.md)和[机构审核](business/BUSINESS_INSTITUTION_REVIEW.md)。
- [三端业务手册](manuals/THREE_PORTAL_BUSINESS_MANUAL.md)和[用户操作手册](manuals/USER_OPERATION_MANUAL.md)面向平台使用者。
- [备案模板](../templates/filing/)供 Word 解析与附件联测使用。保留两份原始文件的名称和相对位置。

[历史归档](archive/)保留阶段基线、验收记录及日志。归档中的命令和路径对应记录产生时的版本。
