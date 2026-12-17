# 原型与预览

[页面对照说明](../docs/product/FRONTEND_V2_ALIGNMENT.md) · [正式 Web 前端](../web/)

`prototypes/` 保存可运行的页面、脚本和依赖素材。`previews/` 保存评审用的静态截图和动图。
设计文件不随 Web 或独立审核镜像发布。

| 原型 | 入口 | 预览与说明 |
| --- | --- | --- |
| 管理端 | [首页](prototypes/admin/index.html) | [P0](previews/admin/p0/) · [P1](previews/admin/p1/) |
| 服务机构 | [首页](prototypes/institution/index.html) | [历史备份](archive/institution/) |
| 运营者 | [首页](prototypes/operator/index.html) | [表单回填](prototypes/operator/U2-②抽取结果与表单回填-改造方案.md) |
| 材料审阅 | [设计稿](prototypes/material-review/材料审阅工作台-设计稿.html) · [修订稿](prototypes/material-review/材料审阅工作台-修订稿.html) | [评审结论](prototypes/material-review/设计评审结论.md) |
| 登录页 | [Three.js 版](prototypes/login/README.md) · [概念方案](prototypes/login-concept/README.md) | [适配截图](previews/login/) · [交互动图](previews/login-concept/) |
| 驾驶舱 | [三维沙盘](prototypes/dashboard/README.md) · [改版方案](prototypes/dashboard-concept/README.md) | [预览图](previews/dashboard-concept/) |
| 风险分析 | [原型说明](prototypes/risk-analysis/README.md) | [页面](prototypes/risk-analysis/index.html) |

从仓库根目录运行 `python3 -m http.server 8080 --bind 127.0.0.1 --directory design/prototypes`，
访问 [管理端](http://127.0.0.1:8080/admin/)、[机构端](http://127.0.0.1:8080/institution/)
或[运营者端](http://127.0.0.1:8080/operator/)。需要单独安装依赖的登录页按其说明启动。
