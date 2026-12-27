# Element Plus 界面

本分支将管理台改为 Element Plus 风格：标准蓝色、实色侧栏、浅灰页面背景、白色卡片、清晰表格、4–6px 圆角，以及统一的登录表单、弹窗和外观面板。支持浅色、深色、跟随系统和手机导航。既有 API、数据库和业务权限不在改造范围内。

## 源码与版本

- `web/src/styles/element-admin.css`：统一配色、布局、表格、表单、弹窗与响应式规则。
- `web/src/components/ElementAppearance.vue`：使用 Element Plus 控件的主题与缩放设置。
- `web/public/assets/theme-init-v5.js`：首屏主题，首次迁移至 100% 标准缩放。
- `web/src/main.js`：停止加载玻璃控件和运动覆盖层，并停用全局折射挂载；保留仍被业务页面使用的布局规则。
- `web/src/App.vue`：去除环境光背景与登录棱镜动画。
- `web/src/components/AppBrand.vue`：使用简洁的信封标志。

`main` 保留原仓库更新并应用新界面。`element-plus-production-rc9` 保存当前部署实例对应的 v0.3.0-rc.9 源码基线（`f90985f77c05364768178ebb171003500c06abb1`）与同一界面改造。两个分支分别构建检查；现有服务采用后一个分支构建的前端，以免引入后端版本变化。

## 构建

在本分支对应的工作副本执行：

```bash
cd web
npm ci --no-audit --no-fund
npm run build
```

使用与仓库 Vite 版本匹配的 Node.js。生成目录为 `web/dist`。若需要完整重建服务，可以沿用仓库 `compose.build.yaml`；这会同时构建应用后端，应单独评估升级。

## 仅替换现有实例的前端

前端源码版本应匹配当前服务镜像的 `org.opencontainers.image.revision`，避免 API 不兼容。建议每次使用独立 release 目录，并先备份 `.env` 和当前 `/app/web`。

```bash
# Existing container; run from the deployment directory.
docker inspect icloud-api --format '{{index .Config.Labels "org.opencontainers.image.revision"}}'
docker cp icloud-api:/app/web /path/to/private-backup/web-before
```

1. 将构建好的 `dist` 放入固定绝对路径，例如 `/opt/icloud-mail-ui/releases/20261227/dist`，确保容器用户可读。
2. 复制 `compose.element.example.yaml` 为本地 `compose.element.yaml`。
3. 先合并已有 Compose 文件设置，再在 `.env` 中配置以下变量。已有 Sidecar 等覆盖文件应继续保留：

```dotenv
COMPOSE_FILE=compose.yaml:compose.element.yaml
ICLOUD_API_WEB_DIST=/opt/icloud-mail-ui/releases/20261227/dist
```

4. 验证并重建应用容器：

```bash
docker compose config --quiet
docker compose up -d --no-deps --pull never --wait --wait-timeout 120 icloud-api
curl -fsS http://127.0.0.1:8788/healthz
```

该覆盖只为 `/app/web` 添加只读挂载，沿用原镜像、环境、网络和数据卷。保留上一版哈希命名的 JS/CSS 可帮助已打开的浏览器完成延迟路由加载，复制时不得覆盖新构建资源。更新后刷新页面加载新入口。

**此仓库的源码修改不会改变官方 GHCR `latest` 镜像中的前端。** 使用本地构建或上述只读挂载才能部署新界面。后续官方镜像升级后应按匹配版本重新构建，不要长期复用旧前端。

## 回退

移除 `.env` 中新增的前端 Compose 覆盖设置，恢复部署前的 `.env`，再重建应用容器即可使用镜像自带前端。不要删除数据卷。

`scripts/rollback-element-ui.sh` 可用于本次部署记录结构：记录目录包含 `env.before`，本地覆盖文件为 `compose.element.yaml`。它先恢复环境、改名保留覆盖文件，再重建应用；`--config-only` 模式只验证配置恢复。

```bash
sh scripts/rollback-element-ui.sh /absolute/path/to/record --config-only
# Production restore, when required:
sh scripts/rollback-element-ui.sh /absolute/path/to/record
```

## 验证记录（2026-12-27）

- 线上基线的生产构建成功；目标仓库 main 基线单独执行安装与构建。
- 浏览器检查总览、账号列表、审计记录列表、标准弹窗、浅色/深色外观设置。
- 390×844 视口检查筛选表单和导航抽屉，无水平溢出；顶部保留官方社区入口，社区完整性检查继续工作。
- 真实退出并从新登录页重新登录成功；浏览器本轮检查没有记录到 console error。
- 公网 HTTPS、CSRF、登录、会话、账号读取、退出与静态资源检查通过。
- 部署前后应用镜像 ID 相同，应用和数据库均健康；原有四个站点返回 200。
- 回退脚本在额外配置副本上通过校验；没有对正式实例执行回退。

源码仓库仅保存代码与通用配置。服务器密码、管理员密码、私钥、`.env`、业务数据和私有备份不属于提交内容。
