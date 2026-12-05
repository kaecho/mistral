<div align="center">

# Mistral

把 Mistral API 接到 CLIProxyAPI（CPA），客户端继续用 CPA 的地址和 key。

[![Release](https://img.shields.io/github/v/release/kaecho/mistral?style=flat&color=2563eb)](https://github.com/kaecho/mistral/releases/latest)
[![Platforms](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows-64748b)](https://github.com/kaecho/mistral/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/github/license/kaecho/mistral?color=16a34a)](LICENSE)

[English](README.md) · [下载安装](https://github.com/kaecho/mistral/releases) · [反馈问题](https://github.com/kaecho/mistral/issues)

</div>

## 这个插件做什么

- 接收 OpenAI Chat Completions、Responses、Claude、Gemini 四种请求，统一转成 Mistral 的 chat completions（默认走 `/openai/v1` 兼容端点）。
- 把 Mistral 返回的思考块改写成各协议自己的字段，客户端不用猜 `delta.content` 里的数组结构。
- 管理多把 Mistral API key。每把可以设优先级、停用、单独检测。
- 上游失败时自动换下一把凭据，并按冷却时间避开刚失败的 key。
- 从上游拉取模型列表，勾选后直接生成模型映射，不用手抄模型 ID。
- 对单条模型映射发一个小请求，验证 key、模型 ID、思考档位能不能一起工作。
- 记录请求日志和统计，包括首字耗时、总耗时、输出速度、缓存命中、失败切换次数。
- 稳定下发 `prompt_cache_key`，并同步到 `x-affinity` 头，让 Mistral 的负载均衡把同一会话固定到已缓存该前缀的节点。客户端带了 key 就用客户端的，否则按会话内容根（system 指令 + 首条用户消息）生成，同一会话的后续轮次和压缩重放都能命中同一个节点。
- 流式请求长时间没有新字节时自动截断，避免客户端一直挂着。
- 可选忽略 CPA 的全局代理；宿主 HTTP 桥没有直连开关时，插件可以自己直连上游。
- 读取 Mistral 账单接口（`/billing/subscription` 和 `/billing/budget`）里的月度额度，在控制台显示 API 额度和 Vibe Code 额度；API 额度用尽时自动绕开这把 key，到重置日期后自动恢复。
- 控制台支持中文和英文，首次加载跟随 CPA 的语言，也可以手动切换。

## 安装

插件 id 是 `mistral`。需要支持动态库插件和 JSON ABI v1 的 CPA。

1. 在 CPA 插件市场安装 **Mistral**，或者从 [Releases](https://github.com/kaecho/mistral/releases) 下载对应平台的压缩包。
2. 把库文件放到 CPA 的 `plugins/<os>/<arch>/`，文件名保持压缩包里的名字：
   - Linux amd64 / arm64：`mistral.so`
   - macOS arm64 / amd64：`mistral.dylib`
   - Windows amd64：`mistral.dll`
3. 重启 CPA。同名文件替换后不重启，进程会继续用旧库。
4. 在 `auths/` 下放一个 `mistral.json`：

```json
{"type":"mistral"}
```

没有这个 auth 文件，路由会返回 `auth_not_found`。文件里不需要写 key，key 由插件自己管理。

## 快速开始

打开 CPA 管理页的 **Mistral** 菜单，或者直接访问：

```text
http://<cpa>/v0/resource/plugins/mistral/console
```

控制台会尝试复用 CPA 管理页的登录状态。直连 CPA 时读浏览器里的 `cli-proxy-auth`；从 CPA 管理页的插件菜单进入时，也会从同源父页面读取。两处都读不到时，页面会提示从管理页的 Mistral 菜单打开，不会弹窗问密钥。

第一次使用按这个顺序：

1. 在「凭据」里添加 Mistral API key，点「检测」确认 `GET /models` 能通过。没有 key 时点「创建 Vibe API key」，会打开 `https://chat.mistral.ai/code/extensions`。
2. 在「模型」里选择凭据，点「拉取上游模型」，勾选要用的模型后添加。
3. 在客户端填 CPA 的地址和 CPA 的客户端 key，模型名用映射表左边的客户端名称。

## 配置

保存控制台设置时，插件会把整个 `plugins.configs.mistral` 块写回 CPA 配置文件。旧版只有一把 `api-key` 加 `models` 列表的写法仍然能读，第一次在控制台保存后会变成下面的结构。

```yaml
plugins:
  configs:
    mistral:
      enabled: true
      priority: 100
      base-url: "https://api.mistral.ai/v1"
      console-url: "https://console.mistral.ai"
      endpoint: "auto"
      log-retention: 200
      stream-idle-seconds: 300
      first-byte-seconds: 300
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
        - id: "backup"
          label: "备用凭据"
          api-key: "mstrl_..."
          disabled: false
          priority: 5
      models:
        - id: "deepseek-v4.1-flash"
          upstream-id: "deepseek-v4-1-flash-1017"
          reasoning: ""
        - id: "glm-5.3"
          upstream-id: "zai-glm-5-3"
          reasoning: "max"
```

| 字段 | 说明 |
| --- | --- |
| `base-url` | Mistral API 地址，带 `/v1`。默认 `https://api.mistral.ai/v1`。模型列表和账单接口始终走这个地址。 |
| `endpoint` | `auto`（默认）、`openai` 或 `native`。`auto` 在官方地址上用 `https://api.mistral.ai/openai/v1/chat/completions`，自定义地址上保持原生 `/chat/completions`；`openai` 强制走兼容端点；`native` 强制回原生端点。兼容端点接受 `store=false`、`developer`、`reasoning_content`、`seed`、`user`、`metadata`、`max_completion_tokens` 等原生端点会 422 的字段，并直接返回 `reasoning_content`。 |
| `console-url` | 控制台地址，用来读 `/api/vibe/whoami` 显示 key 类型和套餐名。默认 `https://console.mistral.ai`。留空则控制台不显示 key 类型；自动停用只看 `api_budget`，不受影响。 |
| `log-retention` | 保留多少条请求日志，范围 10 到 5000。 |
| `stream-idle-seconds` | 流式空闲截断。0 关闭，大于 0 时上游超过这个秒数没有模型输出就取消本次流，并按超时告知客户端。默认 300。 |
| `first-byte-seconds` | 直连流式请求的首字预算。0 关闭，大于 0 时超过这个秒数还没收到响应头就取消本次尝试并按超时上报。默认 300，只作用于直连。 |
| `failover` | 打开后，上游失败会按优先级尝试下一把凭据。关闭时只用当前排在最前的一把。 |
| `ignore-proxy` | 打开后插件直连 Mistral，不走 CPA 的全局代理。默认关闭。 |
| `cooldown-seconds` | 失败后的基础冷却秒数，范围 0 到 3600。0 表示不冷却，但仍然会按顺序切换。 |
| `quota-monitoring` | 默认开启。读取套餐的月度额度，额度用尽时自动绕开这把凭据。 |
| `quota-refresh-seconds` | 后台检查额度的间隔，范围 10 到 3600，默认 60 秒。 |
| `credentials[].priority` | 数字越大越先用。 |
| `credentials[].disabled` | 为 true 时不参与调度。 |
| `models[].id` | 客户端看到的模型名。 |
| `models[].upstream-id` | 实际发给 Mistral 的模型 ID。 |
| `models[].reasoning` | 留空则沿用客户端的 `reasoning_effort`。填 `low`、`medium`、`high`、`xhigh`、`max` 等值时强制覆盖。 |

如果网关只实现了原生 `/v1`，把 `endpoint` 设为 `native`；官方地址上如果 `/openai/v1` 返回 404，也切回 `native`。

## 调用模型

假设映射是 `deepseek-v4.1-flash` → `deepseek-v4-1-flash-1017`，向 CPA 发请求时 `model` 填客户端名称：

```json
{
  "model": "deepseek-v4.1-flash",
  "messages": [{"role": "user", "content": "你好"}],
  "stream": true
}
```

插件会把请求体里的 `model` 换成上游 ID，保留 `reasoning_effort`。默认的 `endpoint: auto` 在官方地址上使用 OpenAI 兼容端点，`store=false`、`developer`、`reasoning_content` 等字段可以直接透传；只有 `native` 模式才会去掉原生端点不接受的字段（`store`，以及 assistant 消息上的 `reasoning_content`、`reasoning`、`refusal`），并把历史里的思考内容折回 Mistral 认识的 content 数组。

## 思考块

兼容端点直接把思考内容放在 `reasoning_content` 里返回，流式时是 `delta.reasoning_content`。原生端点则把思考内容放在 `delta.content` 数组里，元素形如 `{"type":"thinking", ...}`，插件会把它拆成 `reasoning_content`。两条路最终给 CPA 的都是同一种出口，再由 CPA 转成其他协议：

| 客户端协议 | 思考字段 |
| --- | --- |
| OpenAI Chat Completions | `reasoning_content` |
| Claude | `thinking` |
| Responses | `reasoning` |
| Gemini | `thought: true` |

触发思考靠保留 `reasoning_effort`。OpenAI Chat 请求优先用 `OriginalRequest`，因为 CPA 的 `Payload` 可能在预处理时丢掉这个字段。模型映射里的 `reasoning` 非空时，插件会覆盖客户端传来的档位。

## 凭据调度与冷却

按 `priority` 从高到低排。正常凭据排在前面，冷却中的凭据排在后面，停用或没有 key 的凭据直接跳过。所以某把 key 刚失败时，请求会先走其他 key；所有 key 都在冷却时，仍然会尝试优先级最高的那把，避免短暂故障把整条链路堵死。

这些情况会切到下一把：

- `401`、`403`：key 无效或没有权限
- `408`、`425`、`429`：超时、过早请求、限流
- `5xx`：上游错误
- 传输错误，包括连不上、连接中断

`400`、`404`、`422` 不重试，这类错误换 key 也一样。一次请求最多尝试 3 把凭据。

失败后冷却时间按 `cooldown-seconds × 2^(连续失败次数-1)` 增长，最长 15 分钟。任意一次成功会清掉这把 key 的失败计数和冷却。控制台可以手动「解除冷却」。

流式请求只有在打开上游连接时才能切换。上游已经返回 `200` 并开始推流后，如果中途断开，插件会记录错误并结束这次流，不会把半截内容重放一遍。

## 上游模型发现与测试

「凭据」里的「检测」会调用 `GET /models`，确认 key 能用，并显示模型数量和延迟。

「模型」里的「拉取上游模型」也用同一接口，把上游模型列出来。勾选后批量写入映射，已经存在的上游 ID 会标成「已添加」。客户端名称默认等于上游 ID，可以在表格里再改。

「测试」会对单条映射发一个非流式请求，`max_tokens` 是 64，并带上这条映射的思考档位。测试结果只用于确认 key、模型 ID 和参数能通过，会计入 Mistral 账单。测试请求写进日志时带 `probe` 标记，不计入统计。

## 额度监控

插件读取 Vibe 官方客户端使用的同一组账单接口：

```text
GET {base-url}/billing/subscription
GET {base-url}/billing/budget
GET {console-url}/api/vibe/whoami
```

`/billing/subscription` 给出套餐名（`EDU`、`INDIVIDUAL`、`TEAM` 等）和是否开启按量计费。`/billing/budget` 返回两份包月额度：

- `api_budget`：普通 API 和 Studio 的用量。
- `vibe_budget`：Vibe Code 的用量。

这两份额度是分开的：`vibe_budget` 只给 Vibe 官方产品（网页、CLI、编辑器插件）用，`api_budget` 给 API 用。Mistral 的订阅文档明确写了，通过非 Mistral 产品（第三方工具、harness）产生的用量计入 **API 月度额度**。本插件就是第三方工具，所以默认情况下不管 key 的 scope 是 `CHAT`、`MISTRAL_CODE` 还是 `API`，插件转发出去的请求都只消耗 `api_budget`。`/api/vibe/whoami` 仍然读取，用来在控制台显示 key 类型和套餐名，但不参与自动停用判断。

网关实际是按请求里的 `metadata` 分账的：请求带上 `metadata.call_type`（官方 Vibe 客户端每次调用都带这个字段）就记到 `vibe_budget`，不带就记到 `api_budget`。2026-12-01 在 EDU 账号的 s1 上逐项实测：`metadata` 里放 `{"x":"y"}` 或 `{"user_plan":"EDU"}` 都只动 API 额度，放 `{"call_type":"main_call"}`、`{"call_type":"secondary_call"}` 甚至 `{"call_type":"bogus"}` 都只动 Vibe 额度；只改 `User-Agent`（`mistral-client-python/Mistral-Vibe/3.2.0`）或模型（`mistral-vibe-cli-latest`）不起作用，原生 `/v1` 和兼容 `/openai/v1` 两条路都一样。所以配置里把 `vibe-billing` 设为 `true` 后，插件会给每个请求补上 `metadata.call_type: main_call`（客户端自己带的值优先保留），流量改记 Vibe 额度，自动停用也随之改看 `vibe_budget`。

这个开关默认开启：插件面向的是 Vibe 套餐账号，Vibe 那份额度才是大头的。但文档写的是第三方工具计入 API 额度，主动补 `call_type` 是在绕开计费规则，Mistral 随时可能修掉或按滥用处理。想按文档走就把 `vibe-billing` 设成 `false`，账号风险自己权衡。

两份额度按凭据缓存在本地：「凭据」页显示已用 / 总额、进度条、套餐名、key 类型和重置时间，「概览」页显示紧凑的摘要；插件实际会使用的 API 额度会标出来。页面每 30 秒用缓存重绘一次，后台按 `quota-refresh-seconds` 读取账单，「刷新额度」按钮会立即读一次。

当插件当前计费的那份额度（默认 `vibe_budget`，`vibe-billing: false` 时是 `api_budget`）达到 100%、且没有开启按量计费时，整把凭据会被移出调度。停用是整把 key，不按模型分。插件不会把自动停用写回 CPA 配置，手动停用仍然是手动停用，自动停用只是根据最近一次账单读数推导出来的。过了 `reset_at` 之后凭据自动重新可用，下一次后台检查确认新的额度。没有读到 `api_budget` 时视为未知，插件不会停用；账单读取失败、或 key 没有权限查看账单时也一样。

最近一次读数和额度状态缓存在：

```text
<config dir>/plugin-data/mistral/quota.json
```

CPA 重启后先按上一次的数字显示。后台检查不依赖管理页会话，所以是直连；控制台刷新走宿主 HTTP 桥，和普通请求一样遵循 `ignore-proxy`。如果部署环境只能在 CPA 的代理下访问 Mistral，后台自动检查会失败，但客户端请求和控制台触发的刷新仍会更新额度并完成自动停用/恢复。

插件还注册了 CPA 的 `quota_provider` 能力，Mistral 的凭据会出现在管理中心的 **额度管理** 页面：套餐名、两份额度（已用金额、剩余比例、重置时间），以及插件当前计费的那一份的标记。页面显示的是调度会优先选中的那把凭据；有多把 key 时每组名字前面带 key 标签，单把 key 的细节仍然看 Mistral 控制台。

## 配置与数据位置

控制台保存配置时插件会改写 CPA 的配置文件。找文件的方式和宿主一致：

1. 设了 `CLIPROXY_CONFIG_PATH` 就用它；
2. 宿主启动参数里的 `-config` / `--config`（`-config=/path` 也认）；
3. `/CLIProxyAPI/config.yaml`，官方镜像的布局；
4. 工作目录下的 `config.yaml`，也就是宿主自己的默认值。

请求日志和额度缓存放在配置文件旁边的 `plugin-data/mistral/` 下。systemd 或包安装会把自己的数据留在自己的应用目录（例如 `/var/lib/cliproxyapi/app/plugin-data/mistral/`），不需要再建 `/CLIProxyAPI` 软链。

## 请求日志与统计

日志在容器里的：

```text
/CLIProxyAPI/plugin-data/mistral/requests.jsonl
```

每条记录包含时间、客户端模型、上游模型、实际使用的凭据、状态码、尝试次数、首字耗时、总耗时、输入 token、输出 token、缓存 token、输出速度和错误。旧日志没有新字段时按零处理。

控制台「日志」页显示最近 50、100 或 200 条，按状态过滤，逐条列出输入、输出和缓存 token。时间统一用秒显示，保留一位小数。统计只算真实客户端请求，排除管理页的测试请求。输出速度是 completion token 除以生成时间；缓存命中率是缓存 token 除以输入 token。Mistral 不在流式响应里返回 usage 时，这两个值会留空。

## 流式截断

卡住的请求会在两个不同位置失败，所以有两个独立的预算。

`stream-idle-seconds`（默认 300，0 关闭）管的是响应开始之后的沉默。插件会对上游流挂一个看门狗，检查最近一次真正收到模型输出的时间。超过阈值没有输出就取消上游请求，同时关闭下游流。

`first-byte-seconds`（默认 300，0 关闭，只作用于直连）管的是等待响应头。响应头要等模型开始回答才会下发，所以这是首字预算，不是往返预算：`max` 档位的一轮经常在首字之前安静好几分钟。把它调小可以让已经死掉的尝试更早结束；观测到的健康首字最慢到过 232 秒，低于这个值就会掐掉本来能成功的轮次。它只在 `ignore-proxy` 打开、插件自己连 Mistral 时生效；走宿主桥时这段等待由宿主的 HTTP 客户端负责。

被空闲截断的流按超时上报：请求日志写 504 和 `upstream timed out after Ns without model output`，客户端收到同样原因的 SSE error 事件，紧跟一个 `[DONE]`。直连尝试如果连响应头都没回来，日志写 504 和 `upstream first byte timeout after Ns without response headers`。这个超时对 CPA 标记为 request-scoped：直接返回给客户端，不由 CPA 在内部重试，避免客户端自己的超时先到、而第二份首字预算还在等。客户端会把超时当成可重试，所以卡住的流会自愈，而不是把整轮判死。空闲截断这个值不要设得太小：Mistral 的 tool call 是生成完整后才下发，60 秒会把正在生成工具调用的正常请求掐掉。

等首字的这段预算是可取消的：直连请求在等响应头期间，插件每两秒问一次宿主这个请求是否还有人要；客户端断开或放弃这一轮时，上游连接立即丢掉，日志记 499 `downstream stream closed before the response was delivered`，而不是抱着死连接等满预算。

## 从源码构建



需要 Go 1.26 和 C 编译器。Linux amd64 可以用仓库里的 Dockerfile：

```bash
docker build --platform linux/amd64 -f Dockerfile.build --output type=local,dest=dist .
```

产物是 `dist/mistral.so`。其他平台的构建方式见 [发布工作流](.github/workflows/release.yml)。

## 发布

版本以 `marketplace/registry.json` 的 `plugins[0].version` 为准，必须等于 `cmd/mistral/version.go` 里的 `pluginVersion`。

推送 `v` 加这个版本的 tag，例如 `v0.3.0`，Actions 会：

1. 在各平台跑测试并编译动态库。
2. 打包 linux amd64、linux arm64、darwin arm64、darwin amd64、windows amd64 五个压缩包。
3. 生成 `checksums.txt`，创建或更新 GitHub Release，并标成 latest。

tag 和版本不一致时，工作流直接失败，不会发版。

## 许可

[MIT License](LICENSE)。
