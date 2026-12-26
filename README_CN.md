# AmadeusGate

<p align="center">
  <strong>面向 AI Agent 与大模型 API 的高并发防超刷双层硬预算闸门与双分录异步计费账本引擎</strong><br/>
  <em>基于 Redis+Lua 原子预冻结、Kafka 异步账本结算与 ZSET 租约超时回补，在高并发失控 Agent 冲击下将超刷率严格收束至 <code>0.000000%</code>。</em>
</p>

<p align="center">
  <a href="README.md">English</a> ·
  <a href="docs/PLAN.md">架构与计划</a> ·
  <a href="docs/DECISIONS.md">架构决策 (ADR)</a> ·
  <a href="#快速开始">快速开始</a>
</p>

---

## 为什么做 AmadeusGate？

在多 Agent 并发编排场景（如 Coding Agent、并发子任务 Swarm、自动化工具循环）中，一旦 Agent 陷入死循环或瞬时发起上百个并发调用，传统「请求结束后再异步扣费」的网关很容易在结算窗口期被直接打穿预算，造成**余额超刷（负余额）**、流式长连接挂起占额不释放或数据库行锁打满。

**AmadeusGate** 用克制、硬核的 Go 分布式架构专治这一痛点：

- **双层硬预算防火墙**：同时强约束 **账户总钱包（Wallet）** 与 **单 Agent API Key 硬预算上限 + RPM 限流**；全链路采用整数 **微美元（`1 USD = 1,000,000 micro-USD`）**，彻底杜绝浮点精度漂移。
- **两阶段配额语义（预冻结 → 多退少补）**：请求转发前通过 Redis+Lua 原子预冻结上限押金；响应完成后按真实 Token 费用通过 Kafka 异步落 MySQL 双分录账本，并立即退还多余冻结额度。
- **零资金泄漏的租约回收**：`reserve.lua` 在同一次 Lua 原子执行中完成双层扣减与 Redis ZSET 延时入队，即使网关宕机或流式连接中断，冻结额度也会在超时后自动回收。
- **双模交付形态**：Gateway 内置零改动的 **OpenAI 兼容透明流式代理**（按剩余预算自动封顶 `max_tokens`），同时开放通用 **`/api/v1/quota/{reserve,settle,release}`** 接口，覆盖 MCP 工具、代码沙箱与任意按量付费 API。
- **2 进程冷热分离架构**：收敛为可独立扩缩容的 `cmd/gateway`（热路径 + 控制面 + `//go:embed` 薄运维台）与 `cmd/worker`（Kafka `franz-go` 幂等落账 + 重试/DLQ + ZSET 租约回收 + Worldline 对账器），并内置 `cmd/mock-llm` 实现零 API 费用本地体验。

---

## 系统架构

```mermaid
flowchart LR
    Client["AI Agents / OpenAI SDK / 通用工具调用方"] --> GW

    subgraph GW["进程 1: cmd/gateway (:8080 · 在线热路径与控制面)"]
        Auth["JWT & ag- API Key 鉴权"]
        RL["Redis+Lua RPM 令牌桶限流"]
        Cat["模型目录 (Cache Aside + 负缓存 + Singleflight + TTL 抖动)"]
        Quota["QuotaGate (Redis+Lua 双层原子预冻结)"]
        Proxy["OpenAI SSE 透明代理 & /api/v1/quota/{reserve,settle,release}"]
        Auth --> RL --> Cat --> Quota --> Proxy
    end

    Proxy --> Up["上游大模型 / cmd/mock-llm (:8090)"]
    Quota <-- "原子预冻结 / 快速退还 / ZSET 延时队列" --> Redis[("Redis 7")]
    Proxy -- "UsageSettledEvent (franz-go)" --> Kafka[("Kafka")]

    subgraph WK["进程 2: cmd/worker (:8081 · 异步结算与自愈面)"]
        Cons["幂等消费者 + 重试 + DLQ"]
        ZSET["ZSET 过期租约回收器"]
        Recon["Worldline 对账器 (Redis vs MySQL)"]
    end

    Kafka --> Cons
    ZSET <-- "安全抢占回收过期冻结" --> Redis
    Cons -- "单事务: usage_events(UNIQUE) + wallets + ledger_entries" --> MySQL[("MySQL 8 · 单一事实源")]
    Recon -. "账实偏差监测" .-> Redis
    Recon -. "账实偏差监测" .-> MySQL
```

---

## 技术栈

| 层次 | 技术选型 | 职责 |
|---|---|---|
| 语言与网关 | **Go 1.25** · **Gin** | 高吞吐网关、透明流式代理与控制面 |
| 单一事实源 | **MySQL 8**（`database/sql` + 手写 SQL + `golang-migrate`） | 钱包、API Key、`usage_events` 唯一索引精确一次防重、不可变双分录 `ledger_entries` |
| 热路径闸门与缓存 | **Redis 7**（`go-redis/v9` + Lua + ZSET + `x/sync/singleflight`） | 双层硬预算预冻结、RPM 令牌桶、完整缓存三兄弟、超时租约延时队列 |
| 异步削峰与容灾 | **Kafka (KRaft)** + **`franz-go`** | 异步用量结算、消费组、指数退避重试与 DLQ 回放 |
| 可观测与压测 | **Prometheus** · **Grafana** · **k6** | 诚实单机 V0（同步直连 MySQL）vs V2（Redis+Lua+Kafka）对比压测与故障演练 |
| 薄运维台 | **Vite + React + TypeScript + Tailwind**（`//go:embed`） | 零 Node 运行时依赖的极简运维与并发防超刷实弹演示台 |

---

## 4 周演进路线图

- [x] **M1 — 核心底座与 V0 同步基线**：6 表微美元 Schema、`auth`（注册自动建钱包 + SHA-256 硬预算 API Key）、`catalog`（完整缓存三兄弟：负缓存 + `singleflight` + TTL 抖动）、`ledger`（双分录充值与 V0 双层条件更新同步直扣）、`cmd/{gateway,mock-llm,seed}`、`k6/v0_direct_deduct.js`。
- [ ] **M2 — Redis+Lua 双层原子门与双模 Gateway（V1）**：`ratelimit.lua` / `reserve.lua` / `finalize.lua`、1000 并发 0 超刷单测、OpenAI SSE 透明代理（`max_tokens` 硬封顶）与通用 `Reserve/Settle/Release` API。
- [ ] **M3 — Kafka 异步账本、ZSET 超时回补与 Worldline 对账（V2）**：`cmd/worker`、`franz-go` 幂等消费 + DLQ 回放、多副本安全 `reclaim_expired.lua`、Redis vs MySQL 偏差对账与故障注入演练。
- [ ] **M4 — 嵌入式薄运维台、可观测与开源发布（V3）**：`//go:embed` 薄运维台（含辉光管风格 `OVERSPEND: 0.000000%` 读数与并发防超刷实验室）、Prometheus/Grafana 预置面板、GitHub Actions CI 与完整 V0→V2 压测报告。

---

## 快速开始

前置依赖：**Go 1.25** 与 **Docker / Docker Compose**。

```bash
# 1. 安装钉死版本的开发工具链（golangci-lint / goimports / migrate）
make tools

# 2. 准备本地配置（填写 MYSQL_ROOT_PASSWORD 与 ≥32 字节 JWT_SECRET）
cp -n deploy/.env.example deploy/.env

# 3. 启动 MySQL 8（宿主 :3307）与 Redis 7（宿主 :6379）
make up

# 4. 执行 6 表迁移并初始化演示账号（$10 钱包）、$5 硬预算 Agent Key 与 mock-gpt 模型
make migrate
make seed

# 5. 分别启动内置零费用模拟上游 (:8090) 与网关 (:8080)
make run-mock
make run-gateway
```

### 质量检查与 V0 同步直连压测

```bash
make lint
go test -race ./...
make build

# 运行 V0 同步直连 MySQL 双层硬预算压测基线
API_KEY=<DEMO_API_KEY> VUS=100 DURATION=15s k6 run k6/v0_direct_deduct.js
```

---

## 当前已上线接口（M1）

| 范围 | 端点 |
|---|---|
| 公开接口 | `GET /healthz`、`POST /api/v1/auth/register`、`POST /api/v1/auth/login`、`GET /api/v1/models`、`GET /api/v1/models/:model_key`、`GET /v1/models` |
| 控制面（`JWT`） | `POST/GET /api/v1/keys`、`DELETE /api/v1/keys/:id`、`POST /api/v1/models`、`GET /api/v1/wallet`、`POST /api/v1/wallet/topup`、`GET /api/v1/ledger/entries` |
| 流量面（`ag-` API Key） | `POST /api/v1/quota/direct-deduct`（V0 基线）；`/v1/chat/completions` 与 `/api/v1/quota/{reserve,settle,release}` 将在 M2 上线 |

---

## 文档导航

- [docs/PLAN.md](docs/PLAN.md) — 唯一权威架构蓝图与 4 周执行计划
- [docs/DECISIONS.md](docs/DECISIONS.md) — 架构决策记录（ADR）
- [docs/PROGRESS.md](docs/PROGRESS.md) — 实时里程碑进度与任务日志
- [harness_project.md](harness_project.md) — 工程规范与 AI 协作守则
