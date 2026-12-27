# 入站请求取消：排查记录与诊断准备

2026-12-27 北京时间。开发目录内的准备材料，不是已经部署的配置。

现网三文件合并稿、Gate 是否需要变更、诊断预算与分阶段部署步骤见[基于现网配置的部署准备](production-rollout.md)。

## 已确认的业务口径

补偿条件继续使用可配置的输出 token 阈值，0 是示例而非固定值；阈值 1 包含日志输出 0 和 1。客户端没看到内容但日志输出超过阈值，不属于本次按阈值补偿范围。已最终扣费、仍有未退费用、原资金来源、赠金期限、唯一补偿及管理员设置的时间／笔数条件仍需核对。

本轮修复移除估算用量、用量确认及 compensation_text／compensation_output_known 标记等额外门槛。client_gone 由新增的 `compensate_client_gone` 开关控制：默认关闭，仅排除有该标记的请求；开启后仍须满足其他条件。管理员手动补偿独立。所有资金变更仍需原最终扣费及来源核对；生产未部署或发钱。

## 链路和证据边界

客户端 → Cloudflare 灰云 DNS 解析 → Nginx → Silvermoon → Prism Gate → 渠道。灰云通常不代理 HTTP；本轮没有读取 Cloudflare 账户核实域名状态，灰云状态依据用户说明。第三方客户端也可能使用自己的网络代理，此项未知。

用户补充该请求来自安卓，应该没有开启代理；未取得 Kelivo 的具体版本，未将“应该没有”视为设备侧验证结果。本机已有参考源码中的 3 秒常量用于等待取消后的清理，不是聊天请求的 3 秒超时；另有可配置的请求超时与替换同标识请求时取消旧请求的路径。参考源码不能证明与故障客户端同版本，也不能证明这些路径在本次触发，不能因时间接近就认定根因。

目标 Silvermoon 请求为 `202612261419490208145808268d9d6f2oaYGfm`。跨层本地证据位于用户提供的 gateway 私有 incident 目录；不复制请求正文、会话、密钥或全部业务记录到本文。

2026-12-26 16:30 UTC 起对生产执行了只读检查：运行 Silvermoon 镜像 b93a26…、源码 319b8a86ec42…，Prism Gate 镜像 e16e1f…、源码 a308b2122e91…；两实例 restart_count 均 0，启动时间早于目标请求。没有重启、修改配置、改变账务或重放收费请求。

Silvermoon 在北京时间 22:19:49.020858 入站、22:19:52.790570 观察到取消、22:21:01.045938 收到上游响应头，随后关闭响应体。读取／写出正文均 0；Gate 已捕获正文，但没有完整结束帧或最终 usage。当前普通 HTTP 请求创建未绑定入站 context，隔离真实 HTTP 实验已复现流式／非流式等待响应头时取消未传播。此问题能解释后续约 68 秒等待，不能解释最初取消的触发者。

生产 `silvermoon-home-access.log` 中有高度吻合的候选：UTC 14:19:52、POST /v1/chat/completions、HTTP/2.0、499、0 正文字节、request_time=3.773、upstream_response_time=3.772。当前访问日志没有请求 ID、连接 ID、毫秒结束时间或 User-Agent，因此只能按时间／路径／耗时关联，不能宣称已通过共享 ID 精确对应。499 表示 Nginx 观察到其调用方请求中止，不能证明用户手动点击停止；HTTP/2 单流取消也不能等同于整个 TCP 连接断开。

当前生效 Nginx 配置的 client_body_timeout=120s、proxy_connect_timeout=5s、proxy_read_timeout／proxy_send_timeout／send_timeout 均 3750s。该请求在约 0.85 秒已发往 Gate，这些配置没有提供一个 3.77 秒的超时解释。Silvermoon 自身记录 relay=0、stream_idle=300，单凭这些仍不能排除客户端、网络或其他调用方行为。目标时段 nginx.service 日志无条目，当前 error.log 为 0 字节；错误日志默认级别未保留 HTTP/2 取消细节。未凭日志缺失断言不存在网络错误。

同日两份 Nginx 聊天 POST 访问日志读取时共见 78 条 499，其中 21 条小于 5 秒；这是连接层观察，不是 78 笔空回或可补偿记录，不与供应商 CSV 强配。

## 第一阶段准备：先让每次中止可关联

两个 .conf 文件是可合并的配置片段，均未安装到生产：

1. 在现有 http {} 中定义 http-log-format.conf 的日志格式。
2. 在现有两个站点各自已有 access_log 的同一作用域追加一条日志：

   ```nginx
   access_log /var/log/nginx/silvermoon-cancellation.log silvermoon_cancellation;
   ```

3. 在代理 Silvermoon 的作用域内，保留现有全部 proxy_set_header，并合入 proxy-trace-header.conf 的一条指令。不能在更低层单独加入 proxy_set_header 而意外覆盖父层继承的其他设置。

Nginx 生成 trace_id／edge_request_id（两个字段为同一值），通过既有 X-Diagnostic-Trace-ID 传给 Silvermoon；后者已有 trace_id 和向 Gate 传播逻辑。trace_id 字段兼容 Gate 现有跨层诊断工具，已用取消请求验证匹配。因此即使上游尚未响应、拿不到 Silvermoon 的响应头请求 ID，也能关联 Nginx → Silvermoon → Gate。额外日志记录毫秒时间、连接及连接上请求序号、HTTP 协议、请求完成状态、各段耗时及字节数；不记录查询串、请求正文、Authorization 或 Cookie。

不改变 TLS、路由、超时、重试、响应头或计费。没有把灰云切成橙云，也没有添加网络抓包。日志使用 .log 后缀便于接入现有轮换，但上线前仍须实测实际 logrotate 的匹配、保留期和磁盘预算，不能仅凭后缀宣称已经轮换。

第一阶段能帮助区分单个 HTTP/2 请求中止与整条连接结束，也能按共享 ID 精确定位最早观察到中止的一层。它不会直接记录 HTTP/2 RST_STREAM 的错误码，更不能知道用户是否点击过停止。若原始应用还在同一连接上继续请求，这是请求级中止的证据；不能仅凭同 IP 推断同客户端或同连接。

## 第二阶段：进一步查清自动取消触发者

- 对复现客户端，保存该次请求的开始／结束、软件版本、实际超时配置、自动重试和取消触发点。优先软件现有诊断功能，不要求提供 Token、对话正文或全部设备日志。
- Silvermoon 的后续诊断补充取消时阶段、入站 deadline、内部显式取消的原因、运行版本及实例；内部业务主动取消应记录稳定原因，不把所有取消统一写成“客户主动停止”。
- 如需 Nginx 更细的 HTTP/2 取消原因，先实现有范围和时限的脱敏收集，再单独评估启用。不能直接长期全站开启 info/debug：Nginx 错误日志可能包含原始请求行及查询串，后者可能含凭据。
- 只凭 499、context canceled、RST_STREAM 或连接 EOF 都不能推出“客户操作了什么”。服务端通常只能确定先在哪个边界观察到中止，区分客户端软件与本地网络还需要客户端侧证据。

## 验证和上线边界

准备材料需在无外网的隔离环境，使用缓存 Nginx 1.28 镜像与合成 HTTP 后端验证：配置校验、正常请求、等待响应头时取消、HTTP/2 同连接其他请求继续、共享 trace 关联，以及日志不含测试查询串／正文／凭据。该验证不调用供应商、不连接生产或业务数据库。

取消传播修复必须覆盖真实转发函数的等待响应头、生成中取消、非流式取消、正常慢响应、心跳、重试和协议转换，核对停止、资源释放、诊断和计费路径。第一阶段日志模板验证不能替代这些验收。本轮已绑定普通 HTTP／表单入站 context，加入真实 HTTP 回归及独立账务生命周期三库回归，详见需求文档的本轮验证记录。

生产部署和日志启用需在本地验证、合并配置、备份及回退方案具体完成后按授权范围执行；当前授权为只读排查和本地准备，不执行生产 reload。

本轮无凭据证据：build/dev/incident-initial-cancel-production-inventory.jsonl、incident-initial-cancel-nginx-window.jsonl、incident-initial-cancel-nginx-correlation.jsonl；隔离现象复现：build/dev/empty-stream-cancellation-probe-results.json。

## 本地准备验证结果

已使用缓存固定摘要 `nginx@sha256:a8b39bd9cf0f83869a2162827a0caf6137ddf759d50a171451b335cecc87d236`（1.28）完成 nginx -t，以及真实 TLS／HTTP/2 的“正常请求 → 等待响应头时取消 → 后续正常请求”。两临时容器共享无外网网络命名空间，没有发布宿主机端口，测试后已删除。

同一 HTTP/2 连接上，前后正常请求均 200，中间请求 499、0 正文字节；三个请求记录了相同 connection 和不同 connection_requests，生成的 edge_request_id 均与合成后端的 trace_id 精确对应。测试查询串、正文、Authorization 和 Cookie 的 canary 均未出现在新增访问日志中。未采集 HTTP/2 reset 错误码，不宣称已查明最初取消原因，也未在该模板测试中覆盖真实 Silvermoon 转发或账务路径。

配置准备命令：`DEV_IMAGE_SOURCE=official .dev/run go build -o /artifacts/cancellation-diagnostics-fixture /artifacts/cancellation-diagnostics-fixture.go`，随后 `python3 build/dev/validate-cancellation-diagnostics.py`；配置校验与 HTTP 验证均通过，汇总为 `build/dev/cancellation-diagnostics/verification.json`。生产未启用这些配置，未 reload。后续已按用户授权实现转发与补偿修复，应用测试和运维交接以需求文档及 production-rollout.md 为准，不能把最初模板测试当成完整应用验收。

## 正常完成后关闭连接：诊断分类回归（2026-12-27）

已读取用户提供的 Gate 联调报告及 normal_slow_json／keepalive 对照。保留旧 middleware／Finish 最终判定运行新用例，完整非流式正文后关闭连接复现误标 inbound_context_done；keepalive 对照为 success。另发现旧代码在 Finish 后改 EndReason，会使 finished 事件与摘要不一致。

修复将完整正文写出与 relay 最终结果分开记录，结合已有协议结果判定；写失败、短写、Flush 失败、供应商／解析错误及 incomplete／failed／缺少结束标记均不提升为成功。传输层在错误脱敏之前记录取消事实；仅保留有限布尔事实，不保存额外错误正文，也不改变对外错误格式。取消传播、取消不重试、账务和补偿条件保持原流程，历史记录不回填。

实际验收：

- 新增的 19 个完成边界用例及既有真实 HTTP 诊断回归通过；重点 controller／relay/channel／relay/helper 的 -race 回归通过。
- 完整应用链路为真实 HTTP 客户端 → Silvermoon → 原 Prism Gate 程序 → 本地模拟供应商；八个场景全部通过，每场仅一次模拟供应商调用，四种取消均及时传到供应商，没有重试。
- 等待响应头取消（流式／非流式）均为 inbound_context_done；出字后／心跳后取消均为 client_gone；完整非流式读完关闭连接、保持连接、正常慢流及先心跳再正常结束均为 success。
- 关键非流式对照 received_bytes=276、written_bytes=276、usage 为输入 5／输出 2；response_body_written 后约 4.7 ms 真实观察到 inbound_context_done，最终摘要和 finished 事件均为 success。保持连接对照没有入站取消，结果同为 success。
- 最终候选版本 v1.0.0-rc.49-dev.diagnostic-completion；程序 SHA256 为 `6f58d8a49f2ab576adadd778fee7675bc86652d4cb63ac75053026c5aa6ab96d`。Gate 程序摘要与用户原联调相同：`7091e1c118a49784392aa47e14080c688ec105822aa0da980b4e60cb812d3f39`，本项修复不需要 Gate 变更。

主要串行执行命令：

```sh
CGO_ENABLED=1 DEV_IMAGE_SOURCE=official .dev/run go test -race -p 1 ./controller ./relay/channel ./relay/helper -run '^TestRequestDiagnostic(CompletionBoundary|ActualStreamSuccessAndCancellation|NonStreamWriteFailureAndDisabledHeaderFiltering)$|^TestOrdinaryAPIRequest|^TestStreamScannerHandler_(ClientCancelAbortsUpstreamAndReturns|RequestKeepAliveHandoff)$' -count=1 -timeout=120s
DEV_IMAGE_SOURCE=official .dev/run go build -trimpath -ldflags '-s -w -X github.com/QuantumNous/new-api/common.Version=v1.0.0-rc.49-dev.diagnostic-completion' -o /artifacts/diagnostic-completion-new-api .
python3 .dev/request-cancellation/verify-chain.py --silvermoon-binary build/dev/diagnostic-completion-new-api --prismgate-binary /opt/dev-workspace/silvermoon-gateway/build/dev/prismgate --output .dev/private/diagnostic-completion-e2e-20261227
git diff --check
```

汇总为 `build/dev/diagnostic-completion-verification.json`；完整链路的 summary.json 及逐场景证据在 `.dev/private/diagnostic-completion-e2e-20261227/`。启动阶段曾因 Gate Unix socket 路径过长失败，已缩短本仓库内的临时运行路径；完整应用首次复跑暴露错误脱敏丢失取消原因，补回归并修复后重建，未放宽原八场景断言。两次失败证据分别保留在同名 -startup-failure／-classification-failure 目录。

临时应用、Gate 进程和内部网络均已清理。没有修改相邻仓库、现有预览、生产数据库／配置、消费账务或生产服务，没有提交或发布候选。本轮不包含 Nginx、真实安卓客户端或外部供应商，不能据此宣称最初 3.77 秒取消的触发者已查明。部署安排仍按 production-rollout.md 执行。
