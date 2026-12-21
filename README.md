# 综合业务管理平台

平台为管理人员、服务机构和运营单位提供独立工作台，支持材料申报、项目实施、评估报告、整改复核和监督检查。

## 业务入口

| 工作台 | 入口 | 主要业务 |
| --- | --- | --- |
| 管理端 | 登录后选择业务管理 | 审阅材料、审核报告、跟进整改、查看审计记录。全平台用户管理仅限系统管理员。 |
| 服务机构端 | `/institution/workbench` | 办理机构范围内的申报协作、实施登记、评估报告、补正和复测。 |
| 运营者端 | `/operator/workbench` | 办理本单位的申报、变更和注销，查看整改、监督检查和公告。首报时可选填服务机构。支持[智能备案填报助手](docs/business/BUSINESS_OPERATOR_FILING.md#智能备案填报助手)。 |
| [AI 数据中心与专家标注](docs/business/ai-dataset.md) | `/review/#annotation`、`/system/dataset` | AI 智能审核内核对原文和双人盲审。系统管理内接入审核结果、冻结和下载数据集。仅系统管理员可见。 |
| M8 AI 智能审核 | `/review/` | 独立部署时按辖区展示独立上传的 PDF，系统管理员可见全部，沿用平台登录与角色权限。正式报告从评估管理进入。 |

从管理员分配的入口登录。通用入口为 `/login`。本级监管员可查看本级及全部下属分区的业务，分区监管员只看本分区。不同上级范围之间相互隔离。工作日历、标签、屏幕水印和知识库由全平台共享。

平台负责材料授权、任务排队、原文定位和人工复核。独立审核服务负责提取证据并生成预审结果。接入方式见[平台运行说明](docs/deployment/platform.md)。

M8 报告审核可[独立构建和部署](docs/review/report-review-independent-release.md)，沿用 Web 登录、前端组件和数据权限。独立上传的 PDF 保留上传人并固定上传时的辖区，不进入正式报告目录。市级监管员可看全市，区县监管员只看本区县。无辖区记录仅系统管理员可见。

## 本地启动

需要 Go 1.26、Node.js 24、pnpm、Docker Compose 和 OpenSSL。pnpm 版本见 [前端包配置](web/package.json)。以下命令从仓库根目录运行，创建一个本地测试库。

```sh
umask 077
if [ ! -f deploy/.env ]; then
  printf 'GRADE_BUSINESS_DB_PASSWORD=%s\n' "$(openssl rand -hex 24)" > deploy/.env
fi

docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --wait
pnpm --dir web install --frozen-lockfile
pnpm --dir web build

grade_business_db_password=$(sed -n 's/^GRADE_BUSINESS_DB_PASSWORD=//p' deploy/.env)
export GRADE_BUSINESS_DSN="postgres://grade_business:$grade_business_db_password@127.0.0.1:${GRADE_BUSINESS_DB_PORT:-15444}/grade_business_test?sslmode=disable"
go run ./cmd/manager
```

启动后访问 [本地登录页](http://127.0.0.1:18444/login)。应用启动时自动执行数据库迁移，可通过 `/readyz` 检查就绪状态。系统需要先开通账号，临时口令账号首次登录须改密。开户命令、PDF 和 OCR 工具、附件目录与 AI 预审设置见 [业务模块运行文档](docs/deployment/platform.md)。

## 开发与测试

前端使用 Vue 3、TypeScript、Vite 和 Vue Router，后端使用 Go、`net/http`、pgx 和 PostgreSQL。运行下列命令前，在仓库根目录安装前端依赖。

```sh
go test ./...
pnpm --dir web test
pnpm --dir web typecheck
pnpm --dir web build
pnpm --dir web build:review
```

数据库集成测试使用独立测试库。相关环境变量和真实数据库测试命令见 [执行验收](docs/deployment/platform.md#执行验收) 和 GitHub Actions 配置（`ci-cd.yml`）。

## 部署

- 项目以 `main` 为长期分支。改动通过短期分支提交 PR，合入后清理对应分支。
- Web 流水线（`ci-cd.yml`） 按变更选择测试。需要发布的变更合入 `main` 并通过检查后，自动发布到 GitHub `test` 环境。仅改文档、设计、申报模板或独立审核专属文件时不发布 Web。测试环境的 `DEEPSEEK_API_KEY` 从 GitHub Actions Secrets 注入。
- 备案审核仓库为私有时，主分支推送联测支持临时的 `FILING_REVIEWER_ARCHIVE_URL` Actions Secret。使用 GitHub 为该仓库当前 main 完整提交号签发的短时 tarball 链接，联测核对归档提交号和回执契约。不要提交链接或个人令牌。凭据过期后需重新授权。
- 独立报告审核流水线（`report-review-test.yml`） 在相关 PR 验证审核路由、会话、前端和专用镜像。从 `main` 手动选择预构建、发布、启用或回滚。详见[独立发布说明](docs/review/report-review-independent-release.md)。
- 内网 Ubuntu 由 Gitea Runner 发布，使用独立的业务数据库与附件目录。[内网发布说明](docs/deployment/platform.md#gitea-发布到-ubuntu)

## 仓库与文档

[文档索引](docs/README.md) · [设计与预览](design/README.md) · [接口契约](api/openapi.yaml)

仓库根目录也是 Go 模块和两套 Docker 镜像的构建上下文。Go 模块名仍为 `grade-business`。
从旧检出升级时，先核对本地未跟踪的配置、附件及测试资料。旧目录下的 `deploy/.env`、
`data/`、`config/` 和 `scripts/benchmark/` 不随 Git 迁移，请保留原有访问权限并按需迁移。
服务器上的数据卷、服务名和运行时绝对路径保持不变。

| 位置 | 内容 |
| --- | --- |
| [`cmd/`](cmd/) | Go 服务入口和账号开通工具 |
| [`internal/`](internal/) | 业务服务、数据范围校验和授权 |
| [`web/`](web/) | 三端 Vue 前端和驾驶舱 |
| [`web/public/review/`](web/public/review/) | 审核工作台静态资源，独立 Vue 入口见 [web/src/report-review/](web/src/report-review/) |
| [`migrations/`](migrations/) | PostgreSQL 数据库迁移 |
| [`deploy/`](deploy/) | Docker Compose 与发布脚本 |
| [原型](design/prototypes/) · [材料模板](templates/) | 界面原型与业务材料样例 |

- [三端业务操作手册](docs/manuals/THREE_PORTAL_BUSINESS_MANUAL.md)
- [角色与权限清单](docs/product/角色与权限清单.md)
- [OpenAPI 接口契约](api/openapi.yaml)
- [运营者业务办理](docs/business/)
- [材料预审配置](docs/deployment/platform.md) · [独立报告审核接入](docs/review/AI_REVIEW_INTEGRATION.md)
