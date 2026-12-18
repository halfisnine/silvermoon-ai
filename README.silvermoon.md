# Silvermoon AI 构建与发布

本仓库基于 [QuantumNous/new-api](https://github.com/QuantumNous/new-api) 二次开发。
官方说明、署名、LICENSE、NOTICE、THIRD-PARTY-LICENSES.md 和 Go 模块名保留。
当前变更仅涉及构建与发布，没有修改业务功能。发布通过不等于真实模型调用、
计费、多数据库兼容性或生产容量验收。

- 自有源码仓库：`halfisnine/silvermoon-ai`；主分支：`custom/main`。
- 镜像仓库：`vidbin/silvermoon-ai`，当前发布 Linux amd64。
- 上游基线：`v1.0.0-rc.49`，提交见 `.silvermoon/source.lock.json`。
- 工具链：Go 1.26.10、Bun 1.4.4，容器镜像按摘要固定。
- 前后端构建使用同一个 `v1.0.0-rc.49-custom.<12位源码提交>` 版本，不改上游 VERSION 文件。
  当前前端页面从后端状态接口取版本，不要求版本字符串出现在压缩 JS 中；
  前端产物版本另记在镜像内 `/usr/share/silvermoon/frontend-version` 并在运行检查时核对。
- 保留 PGO 编译和上游运行时依赖。原始 Dockerfile 保留，自有构建使用 `.silvermoon/Dockerfile`。

## GitHub Actions

`.github/workflows/silvermoon-build.yml` 是当前自有构建发布工作流。
上游六个工作流完整保留在 `.github/upstream-workflows/`，移出自动扫描目录，
避免触发官方镜像、Electron、多平台 release 和 GitCode 同步。未来升级需逐项审查。
上游 Dependabot 配置也保存在该归档目录，暂不自动提出依赖升级，依赖变更需显式审查。

| 触发 | 检查与构建 | 上传 Docker Hub |
| --- | --- | --- |
| custom/main 提交、目标为该分支的 PR | 是 | 否 |
| 自有版本标签 v* | 是 | 是 |
| 在 custom/main 手动运行 | 是 | 仅勾选 publish 时 |
| 在 `YYYYMMDD_*` 工作分支手动运行（兼容既有 `codex/*`） | 是 | 仅勾选 publish 时，上传 candidate-完整提交 标签 |

不要推送官方版本标签来触发自有发布。正式发布使用新的自有版本标签，不移动旧标签。
合并前的验证使用功能分支手动候选构建，不需要创建版本标签或先合并主分支。
GitHub 仓库需设置 `DOCKERHUB_USERNAME`、`DOCKERHUB_TOKEN`。
普通检查不注入这两个发布凭证，流水线不登录或修改生产服务器。

检查包括：冻结前端依赖、类型检查、银月首页功能测试、前端生产构建、Go 依赖校验、根模块 vet、
两个独立模块 build/test、PGO 主程序构建及运行镜像检查。
运行检查使用无网络、无宿主机数据挂载的临时 SQLite 容器；只读取健康状态、
前端和初始化状态，不初始化管理员、不调用模型。没有运行完整根模块与前端测试集，
不等价于 PostgreSQL/MySQL 业务验收。

正式发布生成版本标签与 `sha-完整提交` 标签；功能分支候选只生成 `candidate-完整提交`，不生成 latest。镜像标签仍可被仓库写入者
覆盖，部署时使用任务摘要中记录的 `vidbin/silvermoon-ai@sha256:...`。

## 合并前验证候选镜像

1. 推送 `YYYYMMDD_*` 工作分支（兼容既有 `codex/*`）。仅推送该分支不会自动构建或发布镜像。
2. 在 GitHub Actions 打开 **Silvermoon AI build and publish**，点击 **Run workflow**，
   在分支下拉框中选择该功能分支，勾选 `publish` 后手动运行。不要选择 `custom/main`。
3. 等待测试、构建、镜像启动检查和 Docker Hub 上传全部成功。
4. 从该次运行的 Summary 复制候选标签和 digest，以 `docker pull vidbin/silvermoon-ai@sha256:...`
   拉取这次构建的确切镜像，在独立本地测试配置、数据库和 Redis 中验证。
5. 验证通过后再合并 `custom/main`，随后另行执行正式发布。候选工作流不会合并分支或部署服务。

功能分支候选标签示例为 `vidbin/silvermoon-ai:candidate-<40位提交SHA>`；实际 SHA 以运行摘要为准。
未勾选 `publish` 时仍执行检查与构建，但不会登录 Docker Hub 或上传镜像。

新安装默认站点名称为“银月”，Logo 为镜像内的 `/silvermoon/moonlight.webp`。
初始化引导和初始化后的页面共用该默认品牌，无需先运行开发配置脚本或手动设置名称与 Logo。
已有数据库中显式配置的站点名称和 Logo 继续优先，不自动覆盖。镜像启动检查会用空数据库
验证初始化前的品牌和默认图片资源；前端状态测试覆盖默认品牌和自定义品牌保留。

## 本地构建

在源码根目录执行，按当前提交为前后端提供一致版本：

```bash
CUSTOM_VERSION="v1.0.0-rc.49-custom.$(git rev-parse --short=12 HEAD)"
docker build --platform linux/amd64 -f .silvermoon/Dockerfile \
  --build-arg CUSTOM_VERSION="$CUSTOM_VERSION" -t silvermoon-ai:dev .
python3 .silvermoon/smoke-image.py silvermoon-ai:dev "$CUSTOM_VERSION"
```

此示例适用于干净提交；正式镜像以 CI 的已提交源码为准。Debian 基础镜像摘要已固定，
apt 安装的运行时软件包仍受仓库更新影响，因此不宣称整个构建逐字节可复现。
源代码、容器构建文件和许可证应随每次发布保留，遵守上游许可证要求。

## 请求中断持久诊断

入口、正文读取、模型解析、渠道选择、Token计算、网络响应及流结束新增独立诊断记录；结算仅快照原有用量/资金来源/流状态，不改变扣费规则。异常原始客户正文在允许范围内以gzip二进制存入主SQL库独立表，单份原文上限8MiB；普通成功请求只存摘要。支持SQLite/MySQL/PostgreSQL，独立于可选ClickHouse消费日志。

目标保留7天。`REQUEST_DIAGNOSTIC_SUMMARY_BYTES`默认128MiB、`REQUEST_DIAGNOSTIC_BODY_BYTES`默认512MiB，是逻辑内容预算，不含索引、WAL或备份，不保证任何流量下都能留满7天。队列、压缩与正文配额有界；保存失败不改变转发或结算。gzip不加密，原文需要按敏感客户数据保护磁盘与备份。旧故障中已截断的正文无法恢复。

管理员只读`GET /api/log/diagnostics/:request_id`查询摘要；增加`?body=1`下载原始正文，响应no-store，沿用AdminAuth和PAT的log:read权限，普通用户不可查询。该接口不新增前台客户入口。现有响应请求ID仍为X-Oneapi-Request-Id。

内部Prism Gate关联仅对精确origin注入X-Diagnostic-Trace-ID及X-Silvermoon-Request-ID；默认允许`http://prism-gate:8080`，其他内部地址用`REQUEST_DIAGNOSTIC_PEER_ORIGINS`配置逗号分隔的完整origin。外部供应商不带这两个内部头。网关摘要返回的X-PrismGate-Request-ID作为链路关联记录，不作为鉴权值。

配套跨层只读CLI、Nginx合并配置示例和完整设计位于Prism Gate仓库的`scripts/request_diagnostics.py`、`.dev/diagnostics/`、`docs/workstreams/request-diagnostics.md`。模板须合并到已有入口并保留TLS、认证、路由及超时；没有自动部署生产。诊断记录的是连接取消、读写失败及协议结束等本层事实，不直接推断客户断开动机或供应商内部根因。
