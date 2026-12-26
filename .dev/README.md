# silvermoon-ai 独立开发工作区

准备日期：2026-11-16。开发主分支 `custom/main`；本次准备变更在 `codex/prepare-development-workspace`。
GitHub：`halfisnine/silvermoon-ai`；Docker Hub：`vidbin/silvermoon-ai`。
初始代码来自国内干净副本，提交见 baseline.json；已通过 GitHub API 核对当时远程主分支提交一致。
这不是完整网络 fetch；New API 仍保留浅历史，未来获取更早历史需受控深化。
Instabox 尚未推送的前端修改未导入，也未删除。旧国内源码目录保留为历史副本。

## 工具入口

在项目根目录执行 `.dev/run go version`。工具入口只依赖本项目、Docker、Python 3 和 POSIX shell，
不挂载运维目录或凭证、不要求项目位于固定绝对路径。源码只读依赖约束，缓存和产物在本项目内。
单个工具容器 2 CPU / 3 GiB，无额外 swap。共享宿主机上，编译、构建与测试必须串行，
Go 与前端不得并行；启动前检查可用内存、Swap 及现有任务，为常驻服务保留余量。
内存紧张时不追加重型任务，不停止无关项目或生产服务来腾资源。
`.dev/run` 用于命令行检查和编译，不发布服务端口。独立开发服务现由 `.dev/stack` 管理，
包含专属 PostgreSQL、Redis 和前端开发服务，详见 [开发环境说明](ENVIRONMENT.md)。

Go 使用固定 1.26.10，默认 CGO_ENABLED=0；竞争检测使用 `CGO_ENABLED=1 .dev/run go test -race ./...`。
Go 依赖代理默认 goproxy.cn，可单次设置 GOPROXY；不关闭 TLS 或校验和验证。
依赖下载遇到网络异常应有限重试并说明原因，不修改锁文件以绕过问题。

默认使用国内已缓存的镜像入口，`--pull=never` 不自动下载；迁移机器先按 toolchains.lock.json
拉取固定摘要。海外机器可设置 `DEV_IMAGE_SOURCE=official` 使用相同摘要的官方入口。
首次移机必须实际验证拉取、工具版本及架构；当前工具与发布目标为 linux/amd64。

## Git、检查与发布

新建工作分支统一使用 `YYYYMMDD_分支名称`，日期按北京时间，例如 `20261205_admin-initial-gift`。
固定主分支和既有分支保留原名。切下一项工作的分支前，先检查未提交/未跟踪文件并获取远程更新，确认上一
工作分支已合入 `origin/custom/main`，再从最新远程主分支创建；无法确认或尚未合并时不自行续切。
通常使用 `git merge-base --is-ancestor <上一工作分支> origin/custom/main`；squash/rebase 合并须另核实
PR 合并状态与实际改动。不得清理、重置或覆盖未保存修改来绕过检查。
本地 commit 不依赖网络，push/fetch 需要网络。
主分支提交、目标为主分支的 PR 触发 CI；仅推送功能分支而未开 PR 不会触发当前工作流。
自有版本标签或显式勾选 publish 的手动发布才推送 Docker Hub；日期命名工作分支（兼容既有 codex/* 分支）手动发布仅生成
candidate-完整提交 标签，供合并前验证。主分支手动发布保留原标签规则，不生成 latest，也不自动部署线上。
不要恢复归档的上游工作流，不改变已锁定工具链，不读取或复制其他机器的认证文件。
当前 GitHub SSH 443 凭证在本机仓库配置中指定，不属于受跟踪文件。2026-11-16 两仓库 Deploy key 已开启写权限，认证及推送 dry-run 通过；迁移到新机器需重新配置密钥和授权。
网络中断时保留本地提交，推送结果不明时先核对远程提交，不使用 force push 解决网络问题。

## 迁移与并行开发

先检查未提交、未跟踪文件及未推送分支，提交推送或单独安全备份。独立 Git 对象库不依赖旧源码目录。
`.cache/` 和 `build/` 是可重建缓存/产物，不提交；`.dev/private/` 保留给本地敏感配置并忽略。
开发数据库、Redis、端口和 Compose 项目名均独立，服务仅监听回环，不复用生产数据。
新环境为 `silvermoon-ai-dev`，从空库初始化；没有迁移或启动旧 snewapi-dev 栈。
运维与生产部署由 /opt/snewapi 工作区管理，该路径是当前位置，移机可调整；开发工具不依赖它。
源码迁移不自动迁移聊天历史，重要结论写入项目文件；运维资料和密钥/数据需分别备份。
迁移后重新授权 GitHub SSH、验证工具和相关功能，再停用旧工作机；不要在两个副本同时开发同一功能。

## 接手必读

先读项目 AGENTS.md 和所修改子目录规范，再读本说明和现有发布工作流。
reference/ 保存 2026-11-16 接手时的非敏感背景快照；后续设计变更应明确记录和同步，不能把计划当现状。

2026-12-23 已确认的管理员功能需求：[邮箱管理](admin-email-management.md)（代注册选填邮箱、root 修改他人邮箱）与
[余额调整](admin-balance-adjustment.md)（添加、减少、覆盖及独立账务记录）。按文档中的范围与验收推进，先邮箱后余额；
两项功能已在本地分支实现；各自文档记录实际验证和边界，当前尚未推送、发布或部署。

2026-12-25 已整理[空回补偿需求与开发验收](empty-response-compensation.md)：涵盖用户自助领取、
管理员手动补偿、按请求逐笔记录、模型选择与共享笔数规则，以及按消耗时剩余有效期补发赠金。
首期按输出 token 阈值补偿、手动不占自助名额及赠金补发方式已确认；用户已授权在当前邮箱／余额分支继续开发。
开发版实现、真实三库／跨进程与前端及真实页面验证已完成，实际命令和限制见文档第 12 节；
自动范围及历史依据边界见第 10 节。自助默认关闭，启用及参数由管理员设置；后续用户侧交互优化已更新预览，未推送或部署到生产。

Bun 固定 1.4.4；`.dev/run bun --version`、`.dev/run bun install --frozen-lockfile`、
`.dev/run bun run typecheck` 在 web/ 内运行，node_modules 单独挂载到本项目缓存。
New API 主程序依赖 web/dist，先构建前端再编译根模块；发布沿用 `.silvermoon/Dockerfile`。
`relaykit` 和 `tokenkit` 的独立验证分别用 `.dev/run go -C relaykit test ./...` 等。
开发启动使用本项目 `.dev/stack up`；不要调用旧 /opt/snewapi/dev/stack 并假定它使用此目录。
本站基线为 New API v1.0.0-rc.49，许可证、官方署名、模块路径和业务代码未修改。
发布详情见项目根 README.silvermoon.md。
