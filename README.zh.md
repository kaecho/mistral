<div align="center">

# Mistral

把 Mistral API 接到 CLIProxyAPI（CPA），客户端继续使用 CPA 的地址和 key。

[![Release](https://img.shields.io/github/v/release/kaecho/mistral?style=flat&color=2563eb)](https://github.com/kaecho/mistral/releases/latest)
[![Platforms](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows-64748b)](https://github.com/kaecho/mistral/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/github/license/kaecho/mistral?color=16a34a)](LICENSE)

[English](README.md) · [架构文档](ARCHITECTURE.md) · [更新日志](CHANGELOG.md) · [下载安装](https://github.com/kaecho/mistral/releases) · [反馈问题](https://github.com/kaecho/mistral/issues)

</div>

## 这个插件做什么

- 单遍 JSON 流水线接收 OpenAI Chat Completions、Responses、Claude、Gemini 四种协议，转换为 Mistral chat completions（默认走 `/openai/v1` 兼容端点，完整支持工具调用、`tool_choice`、多模态图片以及顶层 `thinking` 字段翻译与清理）。
- 把 Mistral 返回的思考块统一改写为 `reasoning_content`，让 CPA 正确转换到各客户端协议。
- 管理多把 Mistral API key，支持按优先级（`priority`）或同优先级轮询（`round-robin`）调度，遇到 `402` 或上游故障时在当前请求上自动切换下一把凭据，并支持不改写配置文件的即时冷却重置。
- 直连模式使用 Go 1.26 原生 `HTTP2Config` PING 健康检查、紧凑 TCP 保活、Linux `TCP_USER_TIMEOUT`、`httptrace` 连接复用追踪、可选的首字超时单次新鲜连接重试与粘性节点 `x-affinity` 逃逸，以及可选的超时会话级 `x-affinity` 纪元轮换。
- 稳定维护 `prompt_cache_key` 与 `x-affinity` 请求头，让长对话与压缩重放持续命中同一推理节点的 KV 缓存。
- 读取 Mistral 账单接口（`/billing/subscription`、`/billing/budget`、`/api/vibe/whoami`），在控制台展示 API 与 Vibe Code 两份月度额度；根据当前 `vibe-billing` 配置动态判定生效额度，用尽时自动绕开并在重置日期后自动恢复。
- 内嵌单文件 React + TypeScript 现代化控制台（支持亮/暗色主题与中/英文切换），提供概览指标、凭据与额度管理、上游模型发现与交互式操场、服务端日志检索/筛选/详情抽屉、传输诊断与多端点并发探测，以及脱敏配置导出与校验。

## 安装

插件 id 是 `mistral`，需要支持动态库插件和 JSON ABI v1 的 CPA。

1. 在 CPA 插件市场安装 **Mistral**，或从 [Releases](https://github.com/kaecho/mistral/releases) 下载对应平台的压缩包。
2. 将库文件放入 CPA 的 `plugins/<os>/<arch>/` 目录并保持文件名不变：
   - Linux amd64 / arm64：`mistral.so`
   - macOS arm64 / amd64：`mistral.dylib`
   - Windows amd64：`mistral.dll`
3. 重启 CPA。同名替换后必须重启才会加载新库。
4. 在 `auths/` 下创建 `mistral.json`：

```json
{"type":"mistral"}
```

没有这个 auth 文件，路由会返回 `auth_not_found`。文件内不需要填写 API key，凭据由插件自行管理。

## 快速开始

在 CPA 管理页打开 **Mistral** 菜单，或直接访问：

```text
http://<cpa>/v0/resource/plugins/mistral/console
```

控制台会自动从浏览器的 `cli-proxy-auth` 或同源父页面复用 CPA 管理会话，不会弹窗索要密钥。

首次配置顺序：

1. 在「凭据」页添加 Mistral API key，点击「检测」（`GET /models`）验证连通性。
2. 在「模型」页拉取上游模型目录并批量添加映射，也可直接在「模型操场」输入自定义提示词与思考档位进行测试。
3. 将客户端指向 CPA 地址和客户端 key，使用映射表中的客户端模型名发起调用。

## 配置

控制台保存时会通过 `yaml.v3` AST 原子更新 CPA 配置文件中的 `plugins.configs.mistral` 块（保留注释、同级其他插件配置、原有 `enabled`/`priority` 及文件权限，并在覆盖前写入 `.mistral.bak` 备份）。旧版单 `api-key` 与 `client=upstream` 列表写法仍然完全兼容。

```yaml
plugins:
  configs:
    mistral:
      enabled: true
      priority: 100
      base-url: "https://api.mistral.ai/v1"
      console-url: "https://console.mistral.ai"
      endpoint: "auto"
      routing-strategy: "priority"
      log-retention: 200
      stream-idle-seconds: 300
      first-byte-seconds: 300
      first-byte-retries: 0
      affinity-rotate-on-timeout: false
      h2-ping-interval-seconds: 15
      idle-conn-timeout-seconds: 45
      failover: true
      ignore-proxy: false
      cooldown-seconds: 60
      quota-monitoring: true
      quota-refresh-seconds: 60
      vibe-billing: true
      credentials:
        - id: "primary"
          label: "主凭据"
          api-key: "mstrl_..."
          disabled: false
          priority: 10
      models:
        - id: "deepseek-v4.1-flash"
          upstream-id: "deepseek-v4-1-flash-1017"
          reasoning: ""
        - id: "glm-5.3"
          upstream-id: "zai-glm-5-3"
          reasoning: "max"
```

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `base-url` | `https://api.mistral.ai/v1` | Mistral API 地址（含 `/v1`）。模型目录和账单接口始终走此地址。 |
| `console-url` | `https://console.mistral.ai` | 控制台地址，用于读取 `/api/vibe/whoami` 显示 key 类型和套餐名。留空关闭类型检测，不影响额度自动停用。 |
| `endpoint` | `auto` | `auto`、`openai` 或 `native`。`auto` 在官方地址走 `/openai/v1/chat/completions`，自定义地址保持原生 `/chat/completions`。 |
| `routing-strategy` | `priority` | `priority`（严格按优先级从高到低）或 `round-robin`（在相同优先级的健康凭据间轮询分摊流量）。 |
| `log-retention` | `200` | `requests.jsonl` 保留的日志条数（`10`–`5000`）。 |
| `stream-idle-seconds` | `300` | 流式空闲截断秒数（`0`–`3600`，`0` 关闭）。仅真实模型输出重置计时，心跳注释不会重置。 |
| `first-byte-seconds` | `300` | 直连模式等待响应头的首字预算（`0`–`900`，`0` 关闭）。开启 `ignore-proxy` 后同时作用于流式与非流式直连请求。 |
| `first-byte-retries` | `0` | 可选首字超时重试次数（`0` 或 `1`）。仅当 `1 <= first-byte-seconds <= 90` 且下游未断开时生效，强制新建连接并逃离拥堵节点（默认去掉 `x-affinity`；开启 `affinity-rotate-on-timeout` 时改用新纪元键预热新节点）。 |
| `affinity-rotate-on-timeout` | `false` | 可选的会话级 `x-affinity` 纪元轮换开关（纯内存 30 分钟 TTL、上限 1024 个会话，零磁盘 I/O）。开启后遇到 `504` 首字超时会自动递增该会话纪元，使本次重试及后续多轮对话迁移并固定到健康推理节点（同步更新同源 `prompt_cache_key`）；代价是迁移当轮会产生一次约 2–4 秒的冷 KV 缓存预填充，随后在新节点恢复高缓存命中率。 |
| `h2-ping-interval-seconds` | `15` | 直连 HTTP/2 PING 健康检查间隔秒数（`0`–`300`，`0` 关闭）。死连接可在 `间隔 + 10s` 内被主动摘除。 |
| `idle-conn-timeout-seconds` | `45` | 直连 HTTP 连接池空闲超时秒数（`0`–`600`，`0` 关闭）。 |
| `failover` | `true` | 遇到 `401`、`402`、`403`、`408`、`425`、`429`、`5xx` 或传输错误时自动切换下一把凭据。 |
| `ignore-proxy` | `false` | 开启后绕过 CPA 全局代理，使用内置加固 HTTP/2 连接池直连 Mistral。 |
| `cooldown-seconds` | `60` | 凭据故障后的指数退避基础冷却秒数（`0`–`3600`，上限 15 分钟）。 |
| `quota-monitoring` | `true` | 读取月度额度，当前计费额度用尽时自动绕开该凭据。 |
| `quota-refresh-seconds` | `60` | 后台账单轮询间隔秒数（`10`–`3600`）。 |
| `vibe-billing` | `true` | 默认开启：为转发请求附带 `metadata.call_type: main_call` 以计入 `vibe_budget`，自动停用也随 `vibe_budget` 动态判定。Mistral 文档规定第三方工具计入 `api_budget`，此选项属于实验性机制，账号风险由运维方自负；设为 `false` 即可按文档计入 API 额度。 |
| `credentials[].priority` | `10` | 优先级数值越大越优先（`0`–`1000`）。 |
| `credentials[].disabled` | `false` | 为 `true` 时不参与调度。 |
| `models[].id` | — | 客户端可见的模型名。 |
| `models[].upstream-id` | — | 实际发往上游的 Mistral 模型 ID。 |
| `models[].reasoning` | `""` | 留空沿用客户端 `reasoning_effort`；填写 `none`/`low`/`medium`/`high`/`xhigh`/`max` 时按模型支持档位强制映射覆盖。 |

## 凭据调度、故障切换与额度监控

- **调度策略**：健康凭据优先于冷却凭据，按 `priority` 降序排列。开启 `routing-strategy: round-robin` 时，同一优先级内的健康凭据按请求轮询。
- **故障切换**：`401`、`402`（余额/额度不足）、`403`、`408`、`425`、`429`、`5xx` 与传输故障会在当前请求立即切换到下一把凭据（最多尝试 3 把）；`400`、`404`、`422` 不重试。
- **额度监控**：`api_budget` 和 `vibe_budget` 缓存在 `<配置目录>/plugin-data/mistral/quota.json`（权限 `0o600`）。插件每次读取都会根据当前 `vibe-billing` 开关动态解析生效额度（开启看 `vibe_budget`，关闭看 `api_budget`），切换开关即时生效无需等待下次拉取。未开启按量计费且生效额度满 100% 时仅在内存中暂停调度，不写回 `config.yaml`，并在 `reset_at` 后自动恢复；同时对接 CPA「额度管理」页面。
- **冷却重置**：「解除冷却」支持单把或全部重置，同时清除故障冷却与 `402` 疑似用尽标记，不会写入 `config.yaml`。

## 传输加固、超时策略与诊断

开启 `ignore-proxy: true` 后，插件启用内置加固 Go 1.26 HTTP/2 传输层：
- **死连接快检**：`HTTP2Config.SendPingTimeout`（默认 `15s`）+ `PingTimeout`（`10s`）+ `WriteByteTimeout`（`30s`）+ TCP 保活（`15s/5s×3`）+ Linux `TCP_USER_TIMEOUT`（`25s`）。
- **双预算保护**：
  - `first-byte-seconds` 限制等待响应头的时间。若开启 `first-byte-retries: 1` 且 `first-byte-seconds <= 90`，遇首字超时会在下游存活时新建连接并脱粘重试一次（默认去掉 `x-affinity`，开启 `affinity-rotate-on-timeout: true` 时改用新纪元键直接在新节点预热 KV 缓存）。开启 `affinity-rotate-on-timeout: true`（默认 `false`）后，即使 `first-byte-retries: 0`，首字超时也会在内存中递增该会话的 30 分钟 TTL 纪元（最多追踪 1024 个会话），使客户端重试与后续对话迁移到健康节点（代价是迁移当轮有一次约 2–4 秒的冷缓存预填充）；重试仍超时则返回 `request_scoped` `504` 且不冷却凭据。
  - `stream-idle-seconds` 限制收到响应头后连续无真实模型输出的静默时长（兼容原生 `[]any` 思考块与 OpenAI 字符串增量，心跳注释不重置计时）。超时记为 `504` 并向客户端发送错误 SSE 事件与 `[DONE]`。
- **下游断开感知**：CPA schema v11+ 环境下持续探测 `host.context.done`，客户端断开后立即中断上游连接并记录 `499`。
- **诊断面板**：直连请求记录 `httptrace` 关键指标（`reused_conn`、`conn_idle_ms`、`dial_ms`、`wrote_request_ms`、`remote_addr`、`protocol`、`upstream_request_id`、`affinity_dropped`、`affinity_epoch`），在「诊断」页提供实时计数（含 `affinity_rotations` 与 `active_affinity_rotations`）、一键重置空闲连接以及 `/models`、`/billing/budget`、`/api/vibe/whoami` 并发探测。

## 从源码构建

需要 Go 1.26+、C 编译器（`gcc`/`clang`）以及 Node 22 + `pnpm`（用于编译前端控制台）：

```bash
make ui       # 编译 web/ 单文件控制台到 internal/webui/assets/index.html
make verify   # 执行 go vet、golangci-lint、go test -race -count=1 ./... 与动态库编译
```

也可直接通过 Docker 构建 Linux amd64 动态库：

```bash
make docker-build
```

产物输出到 `dist/mistral.so`。

## 发布

`marketplace/registry.json` 中的 `plugins[0].version` 必须与 `cmd/mistral/version.go` 的 `const pluginVersion = "..."` 及推送的 `v<version>` tag 完全一致。GitHub Actions 会单次构建前端并注入五个平台（`linux_amd64`、`linux_arm64`、`darwin_arm64`、`darwin_amd64`、`windows_amd64`），执行 `-race` 全量测试、生成 `checksums.txt` 并发布 GitHub Release。

## 许可

[MIT License](LICENSE)。
