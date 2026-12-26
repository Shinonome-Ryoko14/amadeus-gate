-- 0001_init.up.sql
-- AmadeusGate 初始核心表（ADR-0016）
-- 金额统一采用整数 BIGINT 微美元（1 USD = 1,000,000 micro-USD），杜绝浮点精度漂移。
-- 单一事实源：wallets 与 ledger_entries 以 MySQL 为最终权威，Redis 仅作实时闸门与缓存。

CREATE TABLE users (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  username      VARCHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_cs NOT NULL,
  password_hash VARCHAR(255) NOT NULL,
  created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,

  PRIMARY KEY (id),
  UNIQUE KEY uk_users_username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE wallets (
  user_id            BIGINT UNSIGNED NOT NULL,
  balance_micros     BIGINT NOT NULL DEFAULT 0 COMMENT '可用余额（微美元）',
  total_topup_micros BIGINT NOT NULL DEFAULT 0 COMMENT '累计充值（微美元）',
  total_spent_micros BIGINT NOT NULL DEFAULT 0 COMMENT '累计真实消耗（微美元）',
  created_at         TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at         TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,

  PRIMARY KEY (user_id),
  CONSTRAINT fk_wallets_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE api_keys (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id             BIGINT UNSIGNED NOT NULL,
  name                VARCHAR(64) NOT NULL,
  key_prefix          CHAR(12) NOT NULL COMMENT '脱敏展示前缀，如 ag-9f3a1c...',
  key_hash            CHAR(64) NOT NULL COMMENT 'SHA-256 哈希，不存明文',
  budget_limit_micros BIGINT NOT NULL COMMENT '单 Agent Key 硬预算上限（微美元）',
  spent_micros        BIGINT NOT NULL DEFAULT 0 COMMENT '单 Key 累计已消耗（微美元）',
  rpm_limit           INT UNSIGNED NOT NULL DEFAULT 60 COMMENT '每分钟请求数上限',
  status              TINYINT NOT NULL DEFAULT 1 COMMENT '1 启用 / 2 吊销',
  created_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,

  PRIMARY KEY (id),
  UNIQUE KEY uk_api_keys_hash (key_hash),
  KEY idx_api_keys_user (user_id),
  CONSTRAINT fk_api_keys_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE models (
  id                   BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  model_key            VARCHAR(64) NOT NULL COMMENT '对外模型标识，如 mock-gpt / deepseek-chat',
  provider             VARCHAR(32) NOT NULL COMMENT 'openai / deepseek / mock / custom',
  upstream_base_url    VARCHAR(255) NOT NULL,
  upstream_model       VARCHAR(64) NOT NULL,
  upstream_api_key_env VARCHAR(64) NOT NULL DEFAULT '' COMMENT '指向宿主机环境变量名，避免明文密钥入库',
  input_micros_per_1m  BIGINT UNSIGNED NOT NULL COMMENT '每百万输入 Token 单价（微美元）',
  output_micros_per_1m BIGINT UNSIGNED NOT NULL COMMENT '每百万输出 Token 单价（微美元）',
  default_max_tokens   INT UNSIGNED NOT NULL DEFAULT 2048,
  status               TINYINT NOT NULL DEFAULT 1 COMMENT '1 上线 / 2 下线',
  created_at           TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at           TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,

  PRIMARY KEY (id),
  UNIQUE KEY uk_models_key (model_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- usage_events 不对 api_keys/models 建外键，避免高并发写入触发父行共享锁（承袭 ADR-0015）。
CREATE TABLE usage_events (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  event_id          CHAR(26) NOT NULL COMMENT 'ULID 事件唯一 ID',
  reservation_id    CHAR(26) NOT NULL COMMENT 'ULID 预冻结租约号，唯一索引兜底精确一次落账',
  user_id           BIGINT UNSIGNED NOT NULL,
  key_id            BIGINT UNSIGNED NOT NULL,
  model_key         VARCHAR(64) NOT NULL,
  prompt_tokens     INT UNSIGNED NOT NULL DEFAULT 0,
  completion_tokens INT UNSIGNED NOT NULL DEFAULT 0,
  freeze_micros     BIGINT NOT NULL,
  actual_micros     BIGINT NOT NULL,
  status            TINYINT NOT NULL COMMENT '1 settled / 2 released / 3 expired',
  trace_id          VARCHAR(64) NOT NULL DEFAULT '',
  created_at        TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

  PRIMARY KEY (id),
  UNIQUE KEY uk_usage_events_event_id (event_id),
  UNIQUE KEY uk_usage_events_rsv_id (reservation_id),
  KEY idx_usage_events_user_created (user_id, created_at),
  KEY idx_usage_events_key_created (key_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE ledger_entries (
  id                   BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  entry_no             CHAR(26) NOT NULL COMMENT 'ULID 流水号',
  user_id              BIGINT UNSIGNED NOT NULL,
  key_id               BIGINT UNSIGNED NOT NULL DEFAULT 0,
  reservation_id       CHAR(26) NOT NULL DEFAULT '',
  entry_type           TINYINT NOT NULL COMMENT '1 topup / 2 usage_settle / 3 adjust',
  delta_micros         BIGINT NOT NULL COMMENT '正数=入账，负数=扣款（微美元）',
  balance_after_micros BIGINT NOT NULL COMMENT '变动后钱包快照余额（微美元）',
  overage_micros       BIGINT NOT NULL DEFAULT 0 COMMENT '外部 SDK 超预估尾差审计记录',
  created_at           TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

  PRIMARY KEY (id),
  UNIQUE KEY uk_ledger_entries_no (entry_no),
  KEY idx_ledger_entries_user_created (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
