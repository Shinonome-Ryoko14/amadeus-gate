-- 0001_init.down.sql
-- 按外键依赖逆序清理全部基础表。

DROP TABLE IF EXISTS ledger_entries;
DROP TABLE IF EXISTS usage_events;
DROP TABLE IF EXISTS models;
DROP TABLE IF EXISTS api_keys;
DROP TABLE IF EXISTS wallets;
DROP TABLE IF EXISTS users;
