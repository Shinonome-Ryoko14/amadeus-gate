# AmadeusGate

> 面向 AI Agent 与大模型 API 的**高并发防超刷双层硬预算闸门与双分录异步计费账本引擎**（Go 1.25 + Gin + MySQL 8 + Redis 7 Lua/ZSET + Kafka `franz-go` + Prometheus/Grafana + k6）。
>
> *本项目由原 `Distributed-Seckill` 仓库原地架构升级而来（见 [ADR-0016](docs/DECISIONS.md)）；M4 开源发布前将正式完善中英双语 `README.md` / `README_CN.md` 并同步远端仓库改名。*

## 核心架构（2 进程冷热分离）

- **`cmd/gateway`（`:8080`）**：热路径与控制面——租户 JWT 鉴权、单 Agent 硬预算 API Key 鉴权、`X-Trace-Id` 透传、模型目录完整缓存三兄弟（Cache Aside + 负缓存 + `singleflight` + TTL 抖动）、Redis+Lua 双层预冻结/RPM 限流（M2）、OpenAI 兼容 SSE 流式代理与通用 `Reserve/Settle/Release` 接口（M2）、嵌入式薄运维台（M4）。
- **`cmd/worker`（`:8081`）**：异步结算面（M3）——Kafka `franz-go` 异步消费精确一次落 MySQL 双分录账本、重试与 DLQ、Redis ZSET 租约超时自动解冻回补、Worldline 账实对账器。
- **`cmd/mock-llm`（`:8090`）**：内置零费用 OpenAI 兼容模拟上游，支持 SSE 流式与故障/挂起注入。

## 当前进度（4 周路线图）

- [x] **M1 代码与单测落地（`feat/amadeus-gate-m1`）**：6 表微美元 Schema、`auth`（注册自动建钱包 + SHA-256 硬预算 API Key）、`catalog`（完整缓存三兄弟 + 纯整数微美元计价）、`ledger`（充值 + 双分录账本 + V0 双层硬预算同步直扣 `DeductDirectTx`）、`cmd/{gateway,mock-llm,seed}`、`k6/v0_direct_deduct.js`。
- [ ] **M2**：Redis+Lua 双层原子预冻结/限流/快速释放 + 1000 并发 0 超刷测试 + OpenAI SSE 透明代理（`max_tokens` 硬封顶）。
- [ ] **M3**：Kafka (`franz-go`) 异步落账 + DLQ + ZSET 租约超时回收 + Worldline 对账 + 故障注入演练。
- [ ] **M4**：`web/` 嵌入式薄运维台 + Prometheus/Grafana + CI + k6 V0→V2 对比报告 + 中英双语开源发布。

## 文档索引

| 文件 | 作用 |
|---|---|
| [`docs/PLAN.md`](docs/PLAN.md) | 唯一权威架构与 4 周执行计划 |
| [`harness_project.md`](harness_project.md) | AI 协作守则、二八分层模式与工程规范 |
| [`docs/PROGRESS.md`](docs/PROGRESS.md) | 当前里程碑、状态快照与任务日志 |
| [`docs/DECISIONS.md`](docs/DECISIONS.md) | 架构决策记录（ADR-0001~0016） |
| [`docs/DAILY_KICKOFF.md`](docs/DAILY_KICKOFF.md) | 新会话每日开工口令 |
| [`docs/GIT_GUIDE.md`](docs/GIT_GUIDE.md) | Git 日常操作与提交规范 |

## 本地快速启动（M1）

前置：Go 1.25（WSL2）、Docker / Docker Compose。

```bash
# 1. 安装钉死版本的工具链（golangci-lint / goimports / migrate）
make tools

# 2. 准备本地配置（deploy/.env 不入库，需填写 MYSQL_ROOT_PASSWORD 与 ≥32 字节 JWT_SECRET）
cp -n deploy/.env.example deploy/.env

# 3. 启动 MySQL 8（宿主 3307）与 Redis 7（宿主 6379）
make up

# 4. 执行 6 表微美元 Schema 迁移并初始化演示数据（记下控制台输出的一次性 DEMO_API_KEY）
make migrate
make seed

# 5. 启动模拟上游与网关（分别在两个终端运行）
make run-mock
make run-gateway
```

### 常用质量检查与 V0 基线压测

```bash
make lint                       # gofmt + goimports + go vet + golangci-lint
go test -race ./...             # 全仓竞态单测
make build                      # 编译全部 cmd 与内部包

# V0 同步直连 MySQL 双层硬预算压测基线
API_KEY=<DEMO_API_KEY> VUS=100 DURATION=15s k6 run k6/v0_direct_deduct.js
```

## 已上线核心接口（M1）

- **公开**：`GET /healthz`、`POST /api/v1/auth/register`、`POST /api/v1/auth/login`、`GET /api/v1/models`、`GET /api/v1/models/:model_key`、`GET /v1/models`
- **JWT 管理面**：`POST/GET /api/v1/keys`、`DELETE /api/v1/keys/:id`、`POST /api/v1/models`、`GET /api/v1/wallet`、`POST /api/v1/wallet/topup`、`GET /api/v1/ledger/entries`
- **API Key 流量面（V0 基线）**：`POST /api/v1/quota/direct-deduct`
