# 上游错误帧识别与失败结算修复

**2026-12-27 修复后状态：独立复测通过，本工作分支用于提交合并；正式部署单独执行。**

首次独立评测在旧候选中发现两个 P1 和两项协议/用量边界问题；这些发现已修复，并用冻结的原失败输入和原断言重新验证通过。旧评测结果保留于 `private/independent-stream-error-evaluation/评测报告.md`；本次可随代码审阅的结果见 [脱敏验证记录](stream-error-validation.json)；原始修复后复测报告位于本机 `.dev/private/independent-stream-error-evaluation/修复后复测报告.md`。

修复后二进制：`build/dev/silvermoon-stream-error-repaired`，SHA-256：`23111e1fb50a2778dd00387642b292c3b50681d576e99989db34d6cddeca57e4`。前一候选的真实模型验证属于历史记录；本轮修复验证没有新增付费模型调用，也没有修改生产环境。

本次问题：上游已经返回 SSE 错误，但 HTTP 状态仍为 200。Silvermoon 曾将该帧当成普通分块，继续生成本地 usage 与正常结束帧，并进入按次收费。

## 处理原则

- 依据协议中的错误对象、`error` / `response.failed` / `response.error` 事件识别失败；不依赖模型名称、供应商名称或某个错误码。
- HTTP 200 内的明确 JSON 错误不能作为成功返回；无有效错误 HTTP 状态时使用 502。已有 HTTP 非 200 处理继续遵循现有策略。
- 明确失败且没有真实用量、已生成输出或已执行工具的请求，走现有失败退款路径，释放原付费、赠金和令牌预扣。
- 已有输出或真实 usage 的失败请求，保留相应结算，再报告失败。已经结算的会话不能再次退款或重复收费。
- 已开始的错误流不追加正常完成的 usage 或成功结束事件；客户端错误由统一路径写出，已发送的原生错误不重复发送。现有 OpenAI 错误转发器可在错误帧后发送 `[DONE]` 作为传输终止符，不能据此将业务标为成功。
- `error: null`、正文中的 “error”、工具调用、正常的零输出或少 token 回答不因本修复被判成上游错误。
- 不修改补偿规则、输出 token 阈值、`client_gone` 开关及历史账务。无明确错误的断流、缺少结束帧、取消仍保留各自诊断与现有结算策略，不统一视为免费请求。

## 验证与复现

跨协议测试：

```sh
DEV_IMAGE_SOURCE=official .dev/run go test ./relay ./relay/channel/openai ./relay/channel/claude ./relay/channel/gemini ./controller -count=1
```

真实 HTTP 与账务回归在 `controller/responses_websocket_test.go`，覆盖纯 SSE 错误、部分输出后错误、HTTP 200 JSON 错误、HTTP 429，以及 Responses HTTP/WebSocket 的失败、真实用量、正常零输出和输出上限。

三数据库验证（独立测试数据库及独立日志库，串行执行）：

```sh
python3 .dev/compensation-validation.py build --package controller
python3 .dev/compensation-validation.py run --package controller --suite stream-error
```

保留此前完整链路的八个取消与正常完成场景：

```sh
python3 .dev/request-cancellation/verify-chain.py \
  --silvermoon-binary build/dev/silvermoon-stream-error-repaired \
  --prismgate-binary /opt/dev-workspace/silvermoon-gateway/build/dev/prismgate \
  --output .dev/private/stream-error-repaired-e2e-new
```

它使用真实 HTTP 客户端 → Silvermoon → Prism Gate → 本地模拟供应商，不访问付费模型。每次复验须选择新的输出目录，保留旧验证结果；使用当前源码重新编译的候选，不能复用旧二进制。

## 真实模型与费用边界

在 `silvermoon_compensation_working` 测试库建立专用账号、限制模型的令牌和独立渠道。使用短提示词、64 输出 token 上限，分别验证 JSON 与 SSE。首先验证一次 JSON、一次 SSE，最后用最终二进制追加一次短 SSE，共三次均收到正文；Gate 均记录一次供应商尝试、成功、无重试。测试钱包合计扣除 1,500 额度，使用专用测试定价，不代表供应商费用。

上游使用开发 Gate 已发布的 `gemini-3.5-flash`。保存的线路参考价为 CNY 0.025/次，三次按参考价约 CNY 0.075；该参考快照日期为 2026-12-14，不是供应商实际账单。Gate 本轮日志没有实扣费用，不能声称已经核实供应商扣款。

测试令牌、专用渠道及模型能力已停用，测试渠道密钥和独立测试定价已清理，临时应用容器已移除；原有预览保持运行。没有重放客户请求、调用生产 Silvermoon 或修改生产配置、账务。真实模型测试不刻意触发限流；错误分支由隔离供应商和真实数据库测试覆盖。

敏感原始结果仅保存在 `.dev/private/stream-error-validation-20261227/`，不随 Git 提交。

## 部署交接

这是 Silvermoon 内的协议识别与结算分支修复。Prism Gate 已经能返回错误帧，本修复不要求修改 Gate，也没有新增环境变量或数据库字段。无需修改 Nginx/Cloudflare 配置。

按正常流程合并、构建并部署 Silvermoon 新镜像。现有日志与诊断配置继续沿用。上线后以新请求核查错误事件、失败分类、单次供应商尝试、预扣释放与成功请求正常结算，不重放历史收费请求。

此修复不会自动退回此前两笔历史费用；历史补偿仍使用已有补偿机制并逐笔确认。也不能据此认定已经解释了此前 Android 客户端约 3.77 秒的首次取消原因。

## 首次候选的历史验证结果（后续独立评测发现问题，已由末节修复复测取代）

- 后端 8 个相关包完整测试通过；最后补充的错误兜底翻译在三种后台语言下可用，相关回归与竞争检查通过。
- SQLite 3.50.4、MySQL 8.4.13、PostgreSQL 17.11 的真实 HTTP/账务矩阵通过，包含独立日志库；WebSocket 控制消息归属不确定时保留原处理，迟到的前一请求错误不能干扰后一请求。
- 最终二进制的八个完整 HTTP 链路场景全部通过，每个模拟供应商只调用一次。
- 最终二进制的真实 SSE 请求通过；Silvermoon 与 Gate 已通过诊断 trace 关联。
- 原预览 `/api/status`、`/compensation` 均返回 HTTP 200。

可供后续接手核验的脱敏机器记录：`.dev/stream-error-validation.json`。该文件包含真实测试请求编号、最终二进制 SHA-256、测试命令对应日志、数据库版本及费用核验边界，不包含令牌或渠道密钥。

## 独立评测发现后的修复与复测

- 停止错误流后，通过请求对应的协议转换补发已收到的最后一帧正文；保留失败状态，避免正常完成收尾。OpenAI 上游的 token 解析按上游格式执行，不因入站为 Claude/Gemini 而漏计实际部分输出。
- 先处理旧正常帧，再合并后到错误帧的有效累计 usage。错误帧输出 7 不再被旧值 1 覆盖；缺失维度保留已有有效值，沿用既有非零快照合并约定。
- OpenAI 错误转 Claude 时，缺少 code 则回退到原错误 type；原生 `overloaded_error` 不再变成 `<nil>`。
- OpenAI JSON 的 message-only、typed 错误均保留明确报告的用量，先完成已有结算再统一返回错误；明确的特殊费用错误仍进入原专门结算路径。

本次主代理三库正式 HTTP/账务矩阵在 SQLite 3.50.4、MySQL 8.4.13、PostgreSQL 17.11 全部通过，包含独立日志库；新增 Claude/Gemini 转换、无 usage 的部分输出、最新错误 usage，以及两类 JSON 错误场景。`relaykit` 在 `GOWORK=off` 下独立构建及全模块测试通过。

同一个独立代理复测结果：冻结 probe 与 HTTP/SQLite 六场景全部通过，原八个完整 HTTP 链路场景通过，标准八包完整回归通过，关键新增用例 `-race` 通过。付费/赠金/令牌、预扣释放、逐笔消费记录及 mock 调用次数均已核对；独立复测未冒称其在 MySQL/PostgreSQL 重跑，后两者由主代理的正式矩阵覆盖。

测试定价下：Claude 转换正文已送达，仍按已报告用量结算 1,000（赠金 500 + 付费 500）；最新输出 7 及两类 JSON error+usage 均结算 700（赠金 500 + 付费 200），纯错误退款至 0。本轮新增真实/付费模型调用为 0，未调整历史线上请求费用。
