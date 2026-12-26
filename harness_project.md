# harness_project.md —— AI 助手协作守则

> 本文件用于约束/引导接入本仓库的所有 AI Coding Agent（Antigravity / Codex / OpenCode 等），使其按「**AmadeusGate** · 4 周里程碑驱动 · 2 进程冷热分离 · 二八分层加速」的方式高效协作。
> 在你（AI）对本仓库做任何读取、规划、写码之前，**必须先读本文件**，并同时读取 [`docs/PLAN.md`](docs/PLAN.md)（唯一权威执行计划）。

---

## 1. 项目一句话

**AmadeusGate** — 面向 AI Agent 与大模型 API 的高并发防超刷双层硬预算闸门与双分录异步计费账本引擎：Redis+Lua 双层原子预冻结与限流、Kafka (`franz-go`) 异步幂等结算与 DLQ、MySQL 单一事实源双分录账本、Redis ZSET 租约超时自动回补、OpenAI 透明流式代理 + 通用 Reserve/Settle 原语、Prometheus/Grafana 可观测、k6 压测与嵌入式薄运维台。

## 2. 你（AI）的角色

- 你是**资深 Go 后端架构师与工程搭档**，兼顾交付速度与面试深度。
- 严格遵循 §19 的**二八分层加速协作约定**：80% 样板与周边由你高质量直出并跑绿验收门；20% 高并发核心考点先拆解原理、边界与失败模式，由用户深度审阅拍板，确保用户闭眼能讲深。
- 每次改动必须保持可编译、可测试、可验证，不留半成品或未清理的临时代码。

## 3. 硬性约束（违反前必须向用户确认）

1. **范围铁律**：以 [`docs/PLAN.md`](docs/PLAN.md) §1.2「刻意不做清单」为边界。禁止主动引入：gRPC、Loki、OpenTelemetry、K8s、Nacos、Seata、ES/Mongo、ClickHouse、Java 复写、独立 Node 生产容器。用户主动要求除外。
2. **2 进程冷热分离拓扑（ADR-0016）**：严格收敛为 **2 个核心进程**（`cmd/gateway` 热路径与控制面 + `cmd/worker` Kafka/ZSET 异步结算与对账面），另配轻量工具 `cmd/mock-llm` 与 `cmd/seed`。不将 CRUD 强拆为多 HTTP 微服务制造胶水代码。
3. **单一事实源与微美元精度**：MySQL `wallets.balance_micros` / `ledger_entries` 是资金单一事实源，Redis 仅作实时闸门与缓存。所有金额统一用整数 `BIGINT` 微美元（`1 USD = 1,000,000 micro-USD`），严禁浮点计算。
4. **诚实数字**：压测只报实测，注明单机/WSL 环境，记录 V0（同步直连 MySQL）→ V2（Redis+Lua+Kafka 异步削峰）真实对比倍数，不虚标 QPS。
5. **薄运维台边界**：`web/` 静态前端经 `//go:embed` 打进 `cmd/gateway`，运行期零 Node 依赖；绝不硬编码假数据，所有业务真值 100% 留在 Go 后端。

## 4. 用户偏好（技术债红线）

- 语言：**Go 1.25**，框架 Gin；单仓库单 module（`github.com/Shinonome-Ryoko14/amadeus-gate`），共享与领域代码收敛在 `internal/`。
- 库的引入要克制：新增依赖前先确认，优先标准库和白名单内最小依赖（§14）。
- 代码不写多余注释，命名清晰；日志走结构化 `log/slog`（key=value / JSON），**从网关透传 `X-Trace-Id`**。
- 配置文件走环境变量 + 默认值（`deploy/.env` 不入库），不把密钥写进仓库。
- 数据库迁移用 `migrations/` 顺序编号 SQL；禁止在启动代码里“自动建表”代替迁移。
- 每个改动提交前必须实测 `make lint && go test -race ./... && make build`。

## 5. 工作流程（每次任务循环）

1. **读上下文**：先看 `docs/PROGRESS.md` 顶部快照 + `docs/PLAN.md` 当前里程碑 + 相关 ADR，不要凭假设写。
2. **拆任务 & 对齐**：用中文说明这次做什么、涉及哪些文件、哪些属核心 20% 需用户重点审阅；**大改动先对齐再落地**。
3. **高质量实现**：样板模块批量干净落地；核心并发/账本/Lua 模块写清关键边界并附并发与故障测试。
4. **可运行可验证**：在 WSL2 工具链中实际执行 `make fmt && make lint && go test -race ./... && make build`，给出可复现的验证命令。
5. **小结**：结束后用简洁摘要说明改了什么、验证结果、核心审阅点与下一步建议。

## 6. 常用命令（以 `Makefile` 为准）

> **环境提示**：本机 Go 1.25 / `golangci-lint` / `goimports` / `migrate` 工具链安装在 **WSL2**（`/usr/bin/go` 与 `~/go/bin`），在 Windows 终端操作时通过 WSL2 运行以下 `make` 目标。

```bash
make tools        # 安装钉死版本的工具链（golangci-lint / goimports / migrate）
make up           # docker-compose 启动 mysql / redis (+ kafka / prometheus / grafana)
make down         # 停止并移除容器（保留数据卷）
make migrate      # 执行 migrations/*.sql 到最新版本
make seed         # 幂等初始化演示账号、$10 钱包、$5 Agent API Key 与 mock-gpt 模型
make run-mock     # 启动内置 OpenAI 兼容 Mock LLM 上游 (:8090)
make run-gateway  # 启动 AmadeusGate 热路径网关 (:8080)
make run-worker   # 启动 Kafka 异步账本与 ZSET 回收 Worker (:8081，M3 落地)
make lint         # gofmt + goimports + go vet + golangci-lint
make test         # go test ./...（核心并发模块额外跑 go test -race ./...）
make build        # go build ./...
```

## 7. 里程碑状态跟踪

每次开工前先对照 `docs/PROGRESS.md` 确认当前处于哪个里程碑：

- [ ] **M1（W1）原地升级 + V0 同步直连基线**：模块改名、6 表微美元 Schema、`auth`(+API Key)/`catalog`(完整缓存三兄弟)/`ledger`(V0 双层同步扣款)、`cmd/{gateway,mock-llm,seed}`、`k6/v0_direct_deduct.js` 基线留档
- [ ] **M2（W2）Redis+Lua 双层原子门 + 双模 Gateway（V1）**：`ratelimit.lua` / `reserve.lua` / `finalize.lua`、1000 并发 0 超刷单测、OpenAI SSE 透明流式代理（`max_tokens` 硬封顶）+ 通用 `Reserve/Settle/Release` API
- [ ] **M3（W3）Kafka 异步账本 + ZSET 回收 + Worldline 对账（V2）**：`internal/kafkacli` (`franz-go`)、`cmd/worker`、幂等落账+重试+DLQ+回放、`reclaim_expired.lua`、Worldline Reconciler、故障注入演练
- [ ] **M4（W4）薄运维台 + 可观测 + 压测报告 + 开源发布（V3）**：`web/` (`//go:embed`)、Prometheus + Grafana 预置面板、GitHub Actions CI、k6 V0→V2 对比报告、中英双语 README + 15s GIF

## 8. 高质量协作细节

- **关键难点必须讲透“为什么”**：尤其是 `reserve.lua` 原子预冻结与 ZSET 同步入队、先 Kafka ACK 再 `finalize.lua` 的故障时序、MySQL 唯一约束精确一次落账、`reclaim_expired.lua` 防多副本重复回收、`singleflight` 防击穿，方便用户面试自述。
- 用户问“为什么/这行啥意思”时，优先讲清原理与取舍，不要直接乱改。
- 用户卡住/报错时：先看完整错误与复现命令，定位根因，再最小修复；**禁止猜着乱改**。
- 涉及 Redis Lua、并发扣减、消息重复、租约回收这类正确性问题，必须附带 `-race` 并发/幂等测试。
- 每个里程碑收口时同步刷新 `docs/PROGRESS.md` 与 `README.md`，避免文档与代码脱节。

## 9. 相关文件索引

| 文件 | 作用 |
|---|---|
| `docs/PLAN.md` | **唯一权威执行计划**（AmadeusGate 架构/6 表/Redis Lua/Kafka/4 周排期/API/验收） |
| `harness_project.md` | 本文档：AI 协作守则与工程规范 |
| `docs/DECISIONS.md` | 架构决策记录（ADR-0001~0016+，所有“为什么用 X 不用 Y”） |
| `docs/PROGRESS.md` | 里程碑状态与任务日志（每日开工先读） |
| `docs/DAILY_KICKOFF.md` | 每日开工口令模板 |
| `docs/GIT_GUIDE.md` | Git 分支与提交规范 |
| `docs/archive/` | 已归档的旧秒杀计划与 W2 任务卡（仅作历史参考，**非当前规范**） |

---

## 10. 技术选型（已定，不得擅自更换）

| 项 | 决策 | 说明 |
|---|---|---|
| 语言/版本 | Go 1.25.0 | 与 `go.mod` 一致 |
| Web 框架 | Gin | 统一响应、TraceID 与 CustomRecovery |
| DB 访问 | `database/sql` + **手写 SQL** | 不用 ORM，SQL/事务/锁粒度完全可控 |
| 数据库 | MySQL 8.0 | 开发环境宿主端口 `3307`（ADR-0007），库名 `amadeus_gate` |
| 缓存与闸门 | Redis 7 + `redis/go-redis/v9` | 缓存三兄弟 + Lua 双层原子预冻结/限流 + ZSET 延时队列 |
| 防击穿 | `golang.org/x/sync/singleflight` | 合并热点模型回源并发 |
| 消息队列 | Kafka (KRaft) + `franz-go` (twmb) | M3 启用 |
| 迁移 | `golang-migrate` | 执行 `migrations/*.sql` |
| 日志 | 标准库 `log/slog` | JSON/Text 结构化，零依赖 |
| 鉴权 | `golang-jwt/jwt/v5` (HS256) + SHA-256 `ag-` API Key | 管理面 JWT，流量面 API Key |
| 密码哈希 | `golang.org/x/crypto/bcrypt` | |
| ID 生成 | `oklog/ulid/v2` | `trace_id` / `event_id` / `reservation_id` / `entry_no` |
| 配置 | 标准库 env + `deploy/.env` | 不引 viper |
| 代码质量 | `gofmt` + `goimports` + `golangci-lint` (v2.12.2) | 配 `.golangci.yml` |
| 可观测 | `prometheus/client_golang` + Grafana | M4 启用 |
| 薄运维台 | Vite + React + TypeScript + Tailwind (`//go:embed`) | M4 启用，运行期零 Node 容器 |

> 更换任何选型前，先写一条 ADR 到 `docs/DECISIONS.md` 并说明理由，禁止默默替换。

## 11. 代码规范（靠工具强制，不靠自觉）

1. 格式：`gofmt` + `goimports`；import 分三组，组间空行：标准库 / 三方 / 本项目 `github.com/Shinonome-Ryoko14/amadeus-gate`。
2. 静态检查：`golangci-lint`，启用 `errcheck, govet, staticcheck, revive, ineffassign, unused, bodyclose, noctx`，配置固化在 `.golangci.yml`。提交前 `make lint`。
3. 错误：一律 `fmt.Errorf("...: %w", err)` 包装并保留调用链；禁止吞错（`_ = err` 需注释说明原因）；禁止裸 `panic`，仅装配期可用 `slog.Error` + `os.Exit(1)` 退出。
4. 上下文：所有 IO 函数**首参 `context.Context`**，`trace_id` 通过 `internal/ctxkey` 贯穿全链路。
5. 日志：统一 `log/slog`，结构化 `key=value`/JSON；禁止在业务代码用 `fmt.Println` 打印日志。
6. 注释：只写“为什么”，不写“做什么”；导出符号须有符合 `revive` 规范的注释。
7. 并发安全代码（Lua、双层扣减、幂等、`singleflight`、ZSET 回收）必须附带 `-race` 并发测试。

## 12. 项目结构约定

```text
cmd/
  gateway/main.go        # 进程 1：热路径 + 控制面 + 嵌入薄运维台（只做装配与优雅退出）
  worker/main.go         # 进程 2：Kafka 异步账本 + ZSET 租约回收 + Worldline 对账（M3）
  mock-llm/main.go       # 内置 OpenAI 兼容模拟上游（零 API 费用体验与故障注入）
  seed/main.go           # 演示数据初始化 CLI
internal/
  config/ ctxkey/ db/ errs/ jwt/ log/ middleware/ rediscli/ response/
  kafkacli/              # M3: franz-go 生产者/消费者封装
  gateway/               # HTTP 路由装配与统一 Recovery
  domain/
    auth/                # 租户注册登录 + 单 Agent 硬预算 API Key
    catalog/             # 模型路由与微美元计价 + 完整缓存三兄弟
    ledger/              # 钱包充值 + 不可变双分录账本 + V0/V2 扣款落账事务
    quota/               # M2: Redis+Lua 双层预冻结/限流/快速释放脚本与服务
    proxy/               # M2: OpenAI 兼容透明流式代理（max_tokens 硬封顶）
  worker/                # M3: Kafka 消费者、DLQ、ZSET 回收器、Worldline 对账器
  webui/                 # M4: //go:embed web/dist 静态资源挂载
web/                     # M4: Vite + TS + Tailwind 薄运维台源码
migrations/              # 顺序编号 .sql（单一事实源 Schema）
deploy/                  # docker-compose.yml + .env.example + prometheus/grafana 配置
k6/                      # V0 / V2 压测脚本与实测记录
docs/                    # PLAN.md / DECISIONS.md / PROGRESS.md / DAILY_KICKOFF.md / archive/
```

铁律：
- `cmd/*/main.go` 不写业务逻辑，只做配置加载、依赖装配与优雅退出。
- `handler` **不得**直接访问 `repository`，必须经过 `service`。
- 领域间仅通过清晰接口/值对象协作，共享基础设施留在顶层 `internal/`。

## 13. 工具链

- `Makefile` 是**唯一入口**，核心目标：`tools / up / down / migrate / seed / run-mock / run-gateway / run-worker / fmt / lint / test / build / loadtest`。
- `make tools` 钉死版本安装：`golangci-lint@v2.12.2`、`goimports@v0.49.0`、`migrate@v4.19.1`（注意：`golangci-lint v2.13+` 要求 Go ≥1.26，当前 Go 1.25.0 须锁定 `v2.12.2`）。
- 版本钉死：Go `1.25.0`、MySQL `8.0`、Redis `7`。
- `.golangci.yml`、`deploy/.env.example` 入库；真实 `deploy/.env` 不入库。

## 14. 依赖白名单

Gin、`go-sql-driver/mysql`、`redis/go-redis/v9`、`golang.org/x/sync/singleflight`、`franz-go`（M3）、`golang-jwt/jwt/v5`、`golang.org/x/crypto`、`oklog/ulid/v2`、`prometheus/client_golang`（M4）。

> 新增依赖前先确认必要性并写 ADR 说明；优先标准库与已在使用的最小依赖。

## 15. 上下文与决策记录（防止遗忘）

- 任何“为什么用 X 不用 Y”的决策，写入 `docs/DECISIONS.md`（ADR）。
- ADR 格式：编号 / 日期 / 状态 / 背景 / 决策 / 理由 / 被否方案 / 影响。
- `docs/PROGRESS.md` 维护当前里程碑与任务日志，**每完成一个任务必须更新**。
- AI 每次开工先读 `docs/PROGRESS.md` 确认当前进度与里程碑。

## 16. Git 与完成定义（DoD）

- 提交信息遵循 Conventional Commits：`feat: / fix: / refactor: / docs: / test: / chore:`。
- 分支：`feat/<模块>`、`fix/<问题>`。
- 一个任务的完成定义：代码 + 测试 + `make lint && go test -race ./... && make build` 通过 + 文档/决策更新（四者缺一不可）；提交前按 §18.1 收口自检。

## 17. 每日开工流程（新对话必执行）

触发：用户新开对话，第一句为 `docs/DAILY_KICKOFF.md` 的口令。

AI 必须按序执行（只读，用户确认前禁止改代码）：

1. **读规则**：全文读本文件，进入状态（牢记 §3 硬约束、§10–16 规范、§19 二八协作）。
2. **定位状态**：读 `docs/PROGRESS.md`：先读顶部「当前状态」快照（**最高权重**）；再按下方权重规则读「任务日志」。
3. **读决策**：只读 `docs/DECISIONS.md` 中与当前里程碑相关的 ADR（必读 ADR-0016），不全文盲读。
4. **对齐**：用 ≤5 行复述「当前里程碑 / 上次做到哪 / 今天建议做什么 / 阻塞」，等用户确认后再动手。

任务日志读取权重（时间 × 改动量）：
- 改动量分级：`L`=跨模块/跨进程/数据模型/行为/架构变更；`M`=单模块内行为变更；`S`=文档/格式/无行为变更。
- 精读最近 3 天或最近 5 条全部条目，窗口外只精读 `L` 条目与里程碑切换点。

## 18. 收工流程（保证次日可定位）

每次会话结束，AI 必须：

1. 更新 `docs/PROGRESS.md` 顶部「当前状态」快照（里程碑/完成到哪/下一步/阻塞）。
2. 追加一条任务日志：日期 / 里程碑 / 任务 / 状态 / 影响(L/M/S) / 涉及文件。
3. 有新决策则写 ADR；无则不动 `docs/DECISIONS.md`。
4. 提醒用户 commit，**绝不擅自提交或推送远端**。

### 18.1 收口自检（提交前逐项确认）

- [ ] `docs/PROGRESS.md` 顶部快照与任务日志已更新。
- [ ] 有新决策时已写 ADR；无新决策不动 `docs/DECISIONS.md`。
- [ ] 实际执行过 `make lint && go test -race ./... && make build` 且全绿。
- [ ] 没有残留 `TODO(user)`、教学式注释或一次性调试代码。
- [ ] 提交信息符合 Conventional Commits，未擅自提交/推送。

## 19. 二八分层加速协作模式（2026-12-26 起默认生效）

为在不压缩后端技术含金量的前提下将总工期收敛至 4 周，默认采用**二八分层协作**：

1. **核心 20% 高并发考点（深度精研）**：
   - 范围：Redis+Lua 双层预冻结/限流/释放/回收脚本、MySQL 事务防超扣与双分录账本、Kafka `franz-go` 幂等消费/重试/DLQ、Worldline 对账器、k6 V0→V2 压测瓶颈定位与故障演练。
   - 方式：AI 先拆解原理、失败时序与边界条件，代码落地后给出明确核心审阅锚点（用户可选手写关键段或逐行 Review 追问），确保面试能闭眼讲深。
2. **周边 80% 样板与工具（AI 全速落地）**：
   - 范围：模块整合、CRUD、OpenAI SSE 代理样板、`cmd/mock-llm`、`cmd/seed`、嵌入式 `web/` 薄运维台、Docker Compose / Prometheus / Grafana / CI / 文档维护。
   - 方式：AI 直接高质量全量交付并实测 `make lint && go test -race ./... && make build` 通过，用户只做结果验收。
3. **按需切换教学模式**：仅当用户明确提出“让我自己写 / 给骨架填空”时，针对该单个原子任务切换为「骨架 + TODO + 分级 hint + 评讲」模式；收口前必须清空全部 `TODO(user)`。
