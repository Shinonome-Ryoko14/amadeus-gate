# 项目进度

> 规则：每完成一个任务必须更新本文件。AI 每次开工**先读本页顶部「当前状态」**，再按 `harness_project.md` §17 的权重规则读「任务日志」。

## 当前状态（最高读取权重 · 开工锚点）

- **当前里程碑**: **M1 — AmadeusGate 原地升级 + V0 同步直连基线**（代码与单测已全绿，待本地拉起 MySQL/Redis 跑 `migrate + seed` 与 V0 基线压测后进入 M2）
- **当前任务**: M1 核心 20% 审阅与 V0 基线实测留档（6 表微美元设计 + `DeductDirectTx` 双层硬预算同步事务 + `k6/v0_direct_deduct.js`）
- **上次会话结束点**: 2026-12-26 在 `feat/amadeus-gate-m1` 分支完成 Phase 0 + M1 全量代码迁移与新模块落地，`make lint`（0 issues）、`go test -race ./...`（9/9 包全绿）、`make build` 全通
- **下一步**: 用户审阅 M1 核心代码并提交分支 → 本地 `make up && make migrate && make seed` 跑 V0 基线 → 启动 **M2（Redis+Lua 双层原子预冻结/限流闸门 + OpenAI SSE 透明代理）**
- **阻塞**: 无（注意：WSL2 内 `go` 工具链需按 `GOPROXY` 或本地 mod cache 离线使用，已在 `go.mod` 锁定 `golang.org/x/sync v0.22.0`）

## 影响分级图例

| 级别 | 含义 |
|---|---|
| `L` 大 | 跨模块/跨服务、数据模型或行为变更、架构调整 |
| `M` 中 | 单模块内行为变更 |
| `S` 小 | 文档/格式/无行为变更 |

## 里程碑（AmadeusGate 4 周路线图）

- [ ] **M1（W1）：原地升级 + V0 同步直连基线** — 代码/迁移/单测/V0 脚本已全绿；待本地 MySQL/Redis 实跑迁移与 V0 基线压测留档后收口
- [ ] **M2（W2）：Redis+Lua 双层原子闸门 + 双模 Gateway（V1）** — `ratelimit.lua`、`reserve.lua`、`finalize.lua`、1000 并发 0 超刷单测、OpenAI SSE 透明流式代理（`max_tokens` 硬封顶）+ 通用 `Reserve/Settle/Release` API
- [ ] **M3（W3）：Kafka 异步账本 + ZSET 超时回补 + Worldline 对账（V2）** — `internal/kafkacli` (`franz-go`)、`cmd/worker`、幂等落账+重试+DLQ、`reclaim_expired.lua`、Worldline Reconciler、故障注入演练
- [ ] **M4（W4）：薄运维台 + 可观测 + 压测报告 + 开源发布（V3）** — `web/` (`//go:embed`)、Prometheus + Grafana 预置面板、GitHub Actions CI、k6 V0→V2 对比报告、中英双语 README + 15s GIF

## 任务日志

| 日期 | 里程碑 | 任务 | 状态 | 影响 | 涉及文件 |
|---|---|---|---|---|---|
| 2026-09-13 ~ 2026-12-10 | 归档（秒杀 W1–W2-3） | 完成 `internal/*` 底座、`user` 鉴权、`product` 缓存、`order` 同步防超卖事务（详见 Git 历史 `main` 分支） | 已归档复用 | L | `internal/**`、`services/**` |
| 2026-12-26 | M1 | Phase 0 + M1：升级至 AmadeusGate（ADR-0016），模块改名、6 表微美元 Schema、`auth`/`catalog`(补 `singleflight`+TTL 抖动)/`ledger`(V0 双层同步扣款)、`internal/gateway`、`cmd/{gateway,mock-llm,seed}`、`k6/v0_direct_deduct.js`，`make lint && go test -race ./... && make build` 全绿 | 代码完成（待本地实测与提交） | L | `go.mod`、`migrations/0001_init.*`、`internal/**`、`cmd/**`、`k6/v0_direct_deduct.js`、`docs/*`、`harness_project.md` |
| 2026-12-26 | M1 | 补齐仓内 AI 与人工文档：`docs/PLAN.md` 落盘、彻底清理 `harness_project.md` 旧秒杀残留、更新 `README.md` 为 M1 现状版、归档旧计划与 W2 任务卡至 `docs/archive/` | 完成 | S | `docs/PLAN.md`、`harness_project.md`、`README.md`、`docs/PROGRESS.md`、`docs/archive/*` |
