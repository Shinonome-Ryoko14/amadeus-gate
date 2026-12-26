# AmadeusGate —— 架构蓝图与 4 周执行计划

> **唯一权威执行计划**（自 2026-12-26 ADR-0016 起生效；原秒杀学习计划已归档于 `docs/archive/seckill-plan-v0.md`）。
> **定位**：面向 AI Agent 与大模型 API 的**高并发防超刷双层硬预算闸门与双分录异步计费账本引擎**——兼顾资深 Go 后端架构深度（高并发、缓存三兄弟、Redis+Lua 原子门、Kafka 异步削峰/幂等/DLQ、ZSET 延时回补、可观测与压测）与开源社区真实刚需（目标 GitHub 100+ Star）。

---

## 0. 本项目解决的核心痛点

多 Agent 并发编排（Claude Code / OpenCode / Sub-agent Swarm）面临一个高发噩梦：**失控 Agent 陷入死循环或瞬时拉起数百并发请求，直接打穿 API 预算**。传统网关大多在响应结束后异步扣费，高并发下极易出现**余额超刷（负余额）**、流式挂起占额不释放或数据库行锁打满。

**一句话核心承诺**：
> 给每个 AI Agent 签发带硬预算上限与 RPM 限制的 API Key（例如 `$5 max`, `60 RPM`）——即使 500 个并发失控子 Agent 同时轰炸，Redis+Lua 原子预冻结保证 **`0.000000%` 超刷**，Kafka + MySQL 提供可审计的双分录账本，断线/挂起流由 Redis ZSET 到点自动退还押金。

---

## 1. 架构拓扑与范围边界

### 1.1 2 进程冷热分离架构（ADR-0016）

摒弃单人强拆 5 个 CRUD 微服务的内网 HTTP 胶水，收敛为**2 个可独立水平扩缩容的核心进程** + 1 个轻量测试工具：

```text
           AI Agents / OpenAI SDK / Generic Tool Callers
                                 │
                                 ▼
┌───────────────────────────────────────────────────────────────────┐
│  Process 1: cmd/gateway (:8080 · 热路径 + 控制面 + 嵌入薄运维台)   │
│  TraceID → Auth(JWT/ag-key) → RPM Lua限流 → Catalog(缓存三兄弟)    │
│           → QuotaGate(Redis+Lua 双层原子预冻结 + ZSET租约入队)      │
│           → OpenAI SSE透明代理 (max_tokens硬封顶) / Reserve-Settle │
│           → //go:embed web/dist (Thin Ops Console)                │
└──────────────────┬──────────────────────────────┬─────────────────┘
                   │                              │ Kafka (franz-go)
                   ▼                              ▼
             [ Redis 7 ]                 [ amadeus-usage-events ]
          (闸门/缓存/ZSET延时)                      │
                   ▲                              ▼
                   │      ┌─────────────────────────────────────────┐
                   └──────┤ Process 2: cmd/worker (:8081 · 异步结算) │
     ZSET超时回收 & 兜底清理│  Kafka幂等消费 + 重试 + DLQ            │
                          │  ZSET租约超时自动解冻 (reclaim_expired)  │
                          │  Worldline Reconciler (Redis vs MySQL)  │
                          └──────────────────┬──────────────────────┘
                                             ▼
                                     [ MySQL 8 (3307) ]
                                (wallets / ledger_entries 唯一事实源)
```

- **`cmd/gateway`（`:8080`）**：进程内模块化装配 `auth`、`catalog`、`ledger`、`quota`、`proxy` 与嵌入式薄运维台 `web/`。
- **`cmd/worker`（`:8081`）**：专职消费 Kafka、幂等落账与 DLQ、轮询 ZSET 过期租约并执行 Worldline 对账。
- **`cmd/mock-llm`（`:8090`）**：零 API 费用的 OpenAI 兼容模拟上游（支持非流式、SSE 流式 + `include_usage` 及故障/挂起注入）。
- **`cmd/seed`**：幂等演示数据初始化 CLI（`make seed`）。

### 1.2 刻意不做的清单（范围铁律）

- 不引入 Kubernetes / Istio / Service Mesh / Nacos / Sentinel / Seata。
- 不引入 ClickHouse / Elasticsearch / MongoDB / Flink / Loki / OpenTelemetry。
- 不做 80 家模型商渠道堆砌（聚焦 OpenAI 兼容协议 + 通用 `Reserve/Settle/Release` 原语，不做 One-API 克隆体）。
- 不引入独立 Node 运行时容器（`web/` 仅在构建期编译，运行期经 `//go:embed` 打进 `gateway`）。

---

## 2. 数据模型与一致性设计

### 2.1 MySQL 8 六张核心表（单一事实源）

金额全链路采用整数 **`BIGINT` 微美元（`1 USD = 1,000,000 micro-USD`）**，杜绝浮点误差。

| 表 | 职责 | 关键约束 |
|---|---|---|
| `users` | 租户账号（bcrypt 密码哈希） | `UNIQUE(username)` |
| `wallets` | 账户总余额单一事实源 | `PK(user_id)`，`balance_micros` / `total_topup_micros` / `total_spent_micros` |
| `api_keys` | 单 Agent 硬预算与 RPM 凭证（仅存 SHA-256） | `UNIQUE(key_hash)`，`budget_limit_micros` / `spent_micros` / `rpm_limit` |
| `models` | 上游模型路由与每百万 Token 微美元单价 | `UNIQUE(model_key)`，受缓存三兄弟保护 |
| `usage_events` | 用量结算幂等记录（无外键防热路径父行锁） | `UNIQUE(event_id)` + `UNIQUE(reservation_id)` 兜底精确一次落账 |
| `ledger_entries` | 不可变双分录资金审计流水 | `UNIQUE(entry_no)`，记录 `delta_micros` / `balance_after_micros` / `overage_micros` |

### 2.2 Redis Key 与 4 个原子 Lua 脚本（M2/M3）

| Key | 类型 | 用途 |
|---|---|---|
| `ag:model:{model_key}` | string | 模型目录缓存（含 JSON `null` 负缓存 + `singleflight` + `±15%` TTL 抖动） |
| `ag:apikey:{key_hash}` | string | API Key 鉴权元数据缓存（吊销即删） |
| `ag:rl:rpm:{key_id}` | hash | 单 Key 令牌桶限流（`ratelimit.lua`） |
| `ag:wallet:avail:{user_id}` | string | 实时可用账户余额闸门值（微美元） |
| `ag:key:avail:{key_id}` | string | 实时可用单 Key 剩余硬预算（微美元） |
| `ag:rsv:{rsv_id}` | hash | 预冻结租约态（`FROZEN / SETTLED / RELEASED / EXPIRED`） |
| `ag:idemp:{key_id}:{idemp_key}` | string | 幂等映射（带 TTL） |
| `ag:rsv:delay` | zset | 租约超时延时队列（`member=rsv_id`, `score=expires_at_unix`） |

**一致性闭环（4 个核心机制）**：
1. **`reserve.lua`**：同一次 Lua 原子执行中校验幂等 + 双层余额，完成 `DECRBY` 与 `ZADD ag:rsv:delay`，Gateway 任意时刻崩溃都不会造成冻结资金泄漏。
2. **先 Kafka ACK，再 `finalize.lua`**：结算时先同步写入 Kafka `amadeus-usage-events`，ACK 后立即运行幂等 `finalize.lua` 退还多余押金并 `ZREM`。
3. **Worker 幂等落账 + 兜底清理**：`SettleEventTx` 依靠 `usage_events.reservation_id` 唯一约束保证精确一次扣款，落库后幂等调用 `finalize.lua` 兜底清理冻结态；连续失败进 `amadeus-usage-events-dlq` 支持回放。
4. **`reclaim_expired.lua` + Worldline Reconciler**：多 Worker 副本安全抢占过期租约自动全额解冻并记审计事件；对账器周期性核对 `MySQL balance - Redis 活跃 FROZEN` 与 `Redis avail` 偏差。

### 2.3 Kafka Topic 设计（M3）

- `amadeus-usage-events`（3 分区，按 `reservation_id` 分区）：承载 `settled / released / expired` 结算事件。
- `amadeus-usage-events-dlq`（1 分区）：承载经 3 次指数退避重试仍失败的死信消息，配套 `dlq-replay` 回放工具。

---

## 3. 4 周压缩排期（二八分层加速模式）

| 周次 | 里程碑 | 核心交付 | 验收门槛 |
|---|---|---|---|
| **W1** | **M1：原地升级 + V0 同步直连基线** | 模块改名、6 表微美元 Schema、`auth`/`catalog`(完整缓存三兄弟)/`ledger`(V0 双层同步扣款)、`cmd/{gateway,mock-llm,seed}`、`k6/v0_direct_deduct.js` | `make lint && go test -race ./... && make build` 全绿；记录 V0 同步直连 MySQL 基线压测数据 |
| **W2** | **M2：Redis+Lua 双层原子门 + 双模 Gateway（V1）** | `ratelimit.lua` / `reserve.lua` / `finalize.lua`、1000 并发 0 超刷单测、OpenAI SSE 透明流式代理（`max_tokens` 硬封顶）+ 通用 `/api/v1/quota/{reserve,settle,release}` | 1000 并发轰炸 `$1` 预算严格 `0` 超刷；Python `openai` SDK 改一行 `base_url` 跑通流式调用 |
| **W3** | **M3：Kafka 异步账本 + ZSET 回收 + 对账（V2）** | `internal/kafkacli` (`franz-go`)、`cmd/worker`、Kafka KRaft 接入、幂等落账+重试+DLQ+回放、`reclaim_expired.lua`、Worldline Reconciler、故障注入演练 | 重复消息只记 1 笔账；断流挂起自动解冻回补；Kill Redis / Kill Kafka 故障演练落盘 |
| **W4** | **M4：薄运维台 + 可观测 + 压测报告 + 开源发布（V3）** | `web/` (Vite+TS+Tailwind `//go:embed`，含辉光管 `OVERSPEND: 0.000000%` 与 Chaos Lab)、Prometheus + Grafana 预置面板、GitHub Actions CI、k6 V0→V2 对比报告、中英双语 README + 15s GIF | `docker compose up -d` 60 秒全栈拉起；诚实压测报告落档；GitHub Rename `amadeus-gate` 并发布 `v0.1.0` |

---

## 4. API 清单

| 分类 | 方法 | 路径 | 鉴权 | 状态 |
|---|---|---|---|---|
| 运维 | GET | `/healthz`、`GET /metrics` (M4) | 公开 | M1 / M4 |
| 账号 | POST | `/api/v1/auth/register`、`/api/v1/auth/login` | 公开 | M1 |
| Key 管理 | POST/GET/DELETE | `/api/v1/keys`、`/api/v1/keys/:id` | JWT | M1 |
| 模型目录 | GET / POST | `/api/v1/models`、`/api/v1/models/:model_key`、`/v1/models` | GET 公开 / POST JWT | M1 |
| 钱包账本 | GET / POST | `/api/v1/wallet`、`/api/v1/wallet/topup`、`/api/v1/ledger/entries` | JWT | M1 |
| V0 基线 | POST | `/api/v1/quota/direct-deduct` | API Key | M1 |
| 双模核心 | POST | `/v1/chat/completions`（OpenAI SSE 代理） | API Key | M2 |
| 双模核心 | POST | `/api/v1/quota/{reserve,settle,release}` | API Key | M2 |
| 对账与演练 | GET / POST | `/api/v1/reconcile/status`、`/api/v1/lab/burst` | JWT | M3 / M4 |

---

## 5. 技术栈与诚实压测叙事

- **核心栈**：Go 1.25.0 · Gin · MySQL 8 (`database/sql` + 手写 SQL + `golang-migrate`) · Redis 7 (`go-redis/v9` + Lua + ZSET + `singleflight`) · Kafka (`franz-go`) · Docker Compose · Prometheus + Grafana · k6 · GitHub Actions · Vite/TS/Tailwind (`//go:embed`)。
- **面试与开源主线（V0 → V1 → V2 → V3）**：
  - **V0**：直连 MySQL 双层条件更新同步扣款（实测低并发正确，高并发连接池与行锁瓶颈数据留档）。
  - **V1**：Redis+Lua 双层硬预算原子预冻结 + RPM 限流 + OpenAI SSE 硬封顶（把高并发流量挡在 DB 外）。
  - **V2**：Kafka `franz-go` 异步削峰 + 唯一索引精确一次账本 + DLQ + ZSET 租约超时回补 + Worldline 对账。
  - **V3**：可观测指标 + 故障演练 + 薄运维台实弹验证（诚实标注单机/WSL 环境与相对提升倍数）。
