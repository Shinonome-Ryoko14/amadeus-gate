# AmadeusGate

<p align="center">
  <strong>Anti-Runaway Budget Firewall & Double-Entry Metering Engine for AI Agents and LLM APIs</strong><br/>
  <em>Hard-cap every AI Agent with Redis+Lua atomic pre-freeze, Kafka async ledger settlement, and ZSET lease-timeout reclaim — targeting <code>0.000000%</code> overspend under burst concurrency.</em>
</p>

<p align="center">
  <a href="README_CN.md">简体中文</a> ·
  <a href="docs/PLAN.md">Architecture Plan</a> ·
  <a href="docs/DECISIONS.md">ADRs</a> ·
  <a href="#quickstart">Quickstart</a>
</p>

---

## Why AmadeusGate?

Multi-agent workflows (coding agents, recursive sub-agents, autonomous tool loops) can burn through an entire API wallet in minutes when an agent enters a runaway loop or fires hundreds of concurrent requests. Traditional LLM gateways deduct credits asynchronously *after* completion — leaving a race window where concurrent bursts blow right past budget limits.

**AmadeusGate** solves this with a focused, battle-tested Go backend architecture:

- **Dual-Tier Hard Budget Firewall**: Enforce both **Master Wallet balance** and **Per-API-Key (Per-Agent) hard budget + RPM** in pure integer **micro-USD (`1 USD = 1,000,000 micro-USD`)** — zero floating-point drift.
- **Two-Phase Quota Semantics (Reserve → Settle / Release)**: Pre-freeze an upper bound atomically before forwarding; settle exact token usage asynchronously via Kafka and immediately refund unused deposit.
- **Zero-Orphan Lease Reclaim**: Pre-freeze and ZSET lease registration execute inside one atomic Lua script, so crashed gateways or dropped SSE streams are automatically refunded on timeout.
- **Dual-Mode Delivery**: Drop-in **OpenAI-compatible streaming proxy** (`/v1/chat/completions`, clamping `max_tokens` to remaining budget) + generic **`/api/v1/quota/{reserve,settle,release}`** API for MCP tools, sandboxes, and arbitrary pay-per-use APIs.
- **2-Process Hot/Cold Separation**: Cleanly split into `cmd/gateway` (hot path + control plane + embedded thin Ops Console) and `cmd/worker` (Kafka `franz-go` idempotent ledger + DLQ + ZSET reclaimer + Worldline reconciler), plus a built-in `cmd/mock-llm` for `$0` local testing.

---

## Architecture

```mermaid
flowchart LR
    Client["AI Agents / OpenAI SDK / Tool Callers"] --> GW

    subgraph GW["Process 1: cmd/gateway (:8080 · Hot Path & Control Plane)"]
        Auth["JWT & ag- API Key Auth"]
        RL["Redis+Lua RPM Token Bucket"]
        Cat["Model Catalog (Cache Aside + Null + Singleflight + Jitter)"]
        Quota["QuotaGate (Redis+Lua Dual-Tier Pre-Freeze)"]
        Proxy["OpenAI SSE Proxy & /api/v1/quota/{reserve,settle,release}"]
        Auth --> RL --> Cat --> Quota --> Proxy
    end

    Proxy --> Up["Upstream LLM / cmd/mock-llm (:8090)"]
    Quota <-- "Atomic Pre-Freeze / Refund / ZSET Delay" --> Redis[("Redis 7")]
    Proxy -- "UsageSettledEvent (franz-go)" --> Kafka[("Kafka")]

    subgraph WK["Process 2: cmd/worker (:8081 · Async Ledger & Reclaim)"]
        Cons["Idempotent Consumer + Retry + DLQ"]
        ZSET["ZSET Lease-Timeout Reclaimer"]
        Recon["Worldline Reconciler (Redis vs MySQL)"]
    end

    Kafka --> Cons
    ZSET <-- "Reclaim Expired Leases" --> Redis
    Cons -- "Tx: usage_events(UNIQUE) + wallets + ledger_entries" --> MySQL[("MySQL 8 · Single Source of Truth")]
    Recon -. "Audit Drift" .-> Redis
    Recon -. "Audit Drift" .-> MySQL
```

---

## Tech Stack

| Layer | Technology | Role |
|---|---|---|
| Language & HTTP | **Go 1.25** · **Gin** | High-throughput gateway, proxy, and control plane |
| Source of Truth | **MySQL 8** (`database/sql` + hand-written SQL + `golang-migrate`) | Wallets, API keys, unique idempotency (`usage_events`), immutable double-entry `ledger_entries` |
| Hot Gate & Cache | **Redis 7** (`go-redis/v9` + Lua + ZSET + `x/sync/singleflight`) | Dual-tier pre-freeze, RPM token bucket, Cache Aside + negative cache + anti-breakdown/avalanche, lease timeout queue |
| Async Pipeline | **Kafka (KRaft)** + **`franz-go`** | Peak-shaving usage settlement, consumer group, bounded retry & DLQ replay |
| Observability & Bench | **Prometheus** · **Grafana** · **k6** | Honest V0 (sync MySQL) vs V2 (Redis+Lua+Kafka) latency/RPS benchmarks & fault drills |
| Ops Console | **Vite + React + TypeScript + Tailwind** (`//go:embed`) | Zero-Node-runtime thin ops & live burst-testing console |

---

## Roadmap

- [x] **M1 — Core Foundation & V0 Sync Baseline**: 6-table micro-USD schema, `auth` (auto-wallet + SHA-256 hard-budget API keys), `catalog` (full cache protection: negative cache + `singleflight` + TTL jitter), `ledger` (double-entry top-up & V0 dual-tier transactional sync deduction), `cmd/{gateway,mock-llm,seed}`, `k6/v0_direct_deduct.js`.
- [ ] **M2 — Redis+Lua Atomic Gate & Dual-Mode Gateway (V1)**: `ratelimit.lua`, `reserve.lua`, `finalize.lua`, 1,000-concurrency zero-overspend test suite, OpenAI-compatible SSE proxy with hard `max_tokens` cap, and generic `Reserve/Settle/Release` APIs.
- [ ] **M3 — Kafka Async Ledger, ZSET Reclaim & Worldline Reconciler (V2)**: `cmd/worker`, `franz-go` idempotent settlement + DLQ replay, multi-replica safe `reclaim_expired.lua`, Redis-vs-MySQL divergence reconciler, and fault-injection drills.
- [ ] **M4 — Embedded Ops Console, Observability & Benchmarks (V3)**: `//go:embed` thin console with Divergence Meter (`OVERSPEND: 0.000000%`) & Runaway Burst Lab, Prometheus/Grafana dashboards, GitHub Actions CI, and full V0→V2 k6 report.

---

## Quickstart

Prerequisites: **Go 1.25** and **Docker / Docker Compose**.

```bash
# 1. Install pinned dev tools (golangci-lint, goimports, migrate)
make tools

# 2. Configure local environment (set MYSQL_ROOT_PASSWORD and >=32-byte JWT_SECRET)
cp -n deploy/.env.example deploy/.env

# 3. Start MySQL 8 (host :3307) and Redis 7 (host :6379)
make up

# 4. Run database migrations and seed demo user ($10 wallet), $5 Agent API Key, and mock-gpt
make migrate
make seed

# 5. Start the built-in zero-cost Mock LLM upstream (:8090) and Gateway (:8080)
make run-mock
make run-gateway
```

### Verify & Run V0 Sync Baseline

```bash
make lint
go test -race ./...
make build

# Run V0 synchronous MySQL dual-tier deduction baseline benchmark
API_KEY=<DEMO_API_KEY> VUS=100 DURATION=15s k6 run k6/v0_direct_deduct.js
```

---

## Live APIs (M1)

| Scope | Endpoints |
|---|---|
| Public | `GET /healthz`, `POST /api/v1/auth/register`, `POST /api/v1/auth/login`, `GET /api/v1/models`, `GET /api/v1/models/:model_key`, `GET /v1/models` |
| Control Plane (`JWT`) | `POST/GET /api/v1/keys`, `DELETE /api/v1/keys/:id`, `POST /api/v1/models`, `GET /api/v1/wallet`, `POST /api/v1/wallet/topup`, `GET /api/v1/ledger/entries` |
| Data Plane (`ag-` API Key) | `POST /api/v1/quota/direct-deduct` (V0 baseline); `/v1/chat/completions` & `/api/v1/quota/{reserve,settle,release}` arriving in M2 |

---

## Documentation

- [docs/PLAN.md](docs/PLAN.md) — Authoritative architecture blueprint & 4-week roadmap
- [docs/DECISIONS.md](docs/DECISIONS.md) — Architecture Decision Records (ADRs)
- [docs/PROGRESS.md](docs/PROGRESS.md) — Live milestone tracker & engineering log
- [harness_project.md](harness_project.md) — Engineering standards & AI collaboration guide
