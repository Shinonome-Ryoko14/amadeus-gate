// k6 V0 基线压测脚本：直连 MySQL 同步双层硬预算扣款（POST /api/v1/quota/direct-deduct）
// 用法：API_KEY=ag-xxx k6 run k6/v0_direct_deduct.js
import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';

const okCount = new Counter('deduct_ok');
const budgetExhausted = new Counter('deduct_budget_exhausted');
const serverErrors = new Counter('deduct_server_errors');

export const options = {
  scenarios: {
    burst: {
      executor: 'constant-vus',
      vus: Number(__ENV.VUS || 100),
      duration: __ENV.DURATION || '15s',
    },
  },
};

const BASE_URL = __ENV.BASE_URL || 'http://127.0.0.1:8080';
const API_KEY = __ENV.API_KEY || '';
const COST_MICROS = Number(__ENV.COST_MICROS || 10000); // $0.01 per request

export default function () {
  const payload = JSON.stringify({
    model_key: 'mock-gpt',
    prompt_tokens: 100,
    completion_tokens: 50,
    cost_micros: COST_MICROS,
  });

  const res = http.post(`${BASE_URL}/api/v1/quota/direct-deduct`, payload, {
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${API_KEY}`,
    },
  });

  if (res.status === 200) {
    okCount.add(1);
  } else if (res.status === 402) {
    budgetExhausted.add(1);
  } else if (res.status >= 500) {
    serverErrors.add(1);
  }

  check(res, {
    'status is 200 or 402': (r) => r.status === 200 || r.status === 402,
  });
}
