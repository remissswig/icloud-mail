# 原生登录边车与部署维护

账户列表中的 Apple 原生登录需要 `device-sidecar`。管理后台和数据库正常，并不代表原生认证服务已启用。遇到“未启用 Apple 原生认证服务”时，应检查服务、URL、共享令牌和 Compose 文件组合。

## 安装和启动

在部署目录执行官方脚本，校验和构建所需组件：

```bash
docker buildx version
bash scripts/stage-and-build-sidecar.sh --fetch --build
```

脚本需要兼容的 Docker BuildKit；旧版 builder 不支持 Dockerfile 的 `COPY --chmod`。构建脚本会检查可用内存，不应在正在承载其他应用的主机上盲目跳过检查。可在资源充足的构建机上构建并通过 `docker save` / `docker load` 搬运镜像。依赖下载失败时先依据实际网络错误重试，保留组件校验与 Go 模块校验。

在权限为 `0600` 的 `.env` 中保存配置。共享令牌应随机生成，只保存在服务器上；主服务与边车须使用同一个值。

```dotenv
COMPOSE_FILE=compose.yaml:compose.sidecar.yaml:compose.element.yaml
ICLOUD_API_DEVICE_SIDECAR_URL=http://device-sidecar:7979
# ICLOUD_API_DEVICE_SIDECAR_TOKEN: set a private random token here
```

`compose.element.yaml` 是由 `compose.element.example.yaml` 复制得到的自定义前端覆盖文件；使用它时还需设置 `ICLOUD_API_WEB_DIST`。没有自定义前端时，从文件组合中去掉该覆盖文件。保留原来的其他覆盖文件。

```bash
docker compose config --quiet
docker compose up -d --pull never --wait --wait-timeout 180
docker compose ps
curl -fsS http://127.0.0.1:8788/healthz
```

升级时使用相同的 Compose 组合。单独执行 `docker compose -f compose.yaml up` 会漏掉边车与前端覆盖。生产实例应在 `.env` 中固定 `ICLOUD_API_IMAGE` 和 `ICLOUD_API_POSTGRES_IMAGE` 的镜像 digest；升级前备份，再单独评估版本兼容性。

## 验证

- 主服务、数据库、边车均应为 `healthy`；边车不应发布宿主机端口。
- 在“系统自检”中确认边车节点可连接，认证服务没有配置告警。
- 边车 `/healthz` 中的 `token_configured` 和 `nac_ready` 应为 `true`。诊断接口应拒绝没有共享令牌的请求。
- 确认主服务仍挂载预期的 `/app/web:ro`，重建后界面仍为自定义版本。
- 真实 Apple 登录与双重认证需要账户所有者操作。基础设施健康检查不能替代真实登录、收发信或隐藏邮件地址业务验证。

## 备份与恢复

官方一致性备份命令：

```bash
bash scripts/backup-local.sh
docker compose up -d --pull never --wait --wait-timeout 180
```

备份过程中会短暂停止应用与原生认证相关服务，然后恢复。已有边车数据卷时，备份应包含 `device_sidecar_data.tar.gz`，同时保留数据库、密钥、邮件归档、恢复环境和 `.env`。

自定义部署还应备份实际使用的 Compose 覆盖文件、Nginx 配置和挂载的前端构建产物；补充文件后重新生成并验证 `SHA256SUMS`。可通过 systemd timer 定时运行，设置备份数量和磁盘限额，并检查服务退出状态。服务器内备份用于本机恢复，不能覆盖整机丢失场景；另行配置自己的异地备份目标。

恢复时先核对备份哈希，按对应版本的官方恢复文档恢复数据库、密钥和边车卷，再应用原 Compose 文件组合与镜像版本。不要只恢复数据库而遗漏解密所需密钥。不要将 `.env`、共享令牌、备份、私钥或用户数据提交到 GitHub。

## 代理会话与调用失败诊断

管理台的全局代理入口为“安全设置 → 防封护栏 → 全局默认兜底代理”（`/admin/security?tab=antiban`）。配置加密存储并热生效；未配置独立代理的账号使用该出口，账号独立代理优先级更高。

动态住宅代理的“连通性测试成功”不表示适合账号登录。一次原生接入需要设备注册、推送连接、认证头和登录等多条连接；应检查这些连接是否共享稳定的出口。2026-12-27 的实际检查中，按请求轮换的代理在连续三次连接中返回三个不同 IP；切换到服务商的粘性会话格式后，连续连接返回相同 IP。

Kookeey 的[官方安全策略文档](https://help.kookeey.com/docs/GT9LvG)区分：密码参数仅包含国家时为按请求轮换，增加八位随机会话标识时为粘性会话。应依照服务商文档生成会话参数；不要将真实连接密码写入文档、截图或源码。粘性会话仍属于动态资源，资源失效后可能更换 IP，不能当作永久静态 IP。

Sidecar 为设备注册、取头、快照等操作输出结构化诊断：`operation`、`status`、允许列表中的 `reason` 和 UTC 时间。不会记录完整 URL、设备 profile key、请求体、认证头、证书或代理凭据。健康检查与普通未知路径不产生操作日志。

```bash
docker compose logs --since 10m device-sidecar
python3 sidecar/apple-device/test_safe_operation_log.py
```

后台日志中的请求编号可定位操作时间；再对照同一时段的 Sidecar 日志，区分设备注册失败、工作进程超时、认证头生成失败和代理错误。该诊断不会改变上游请求、TLS 校验或失败处理逻辑，也不会自动重放密码登录或验证码。

验证应覆盖全新测试设备的注册和第一次取头，并明确区分这些前置步骤与账户所有者的真实登录、双重认证和收信验证。
