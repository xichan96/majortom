#!/usr/bin/env node
// chat-concurrency-test.mjs — 实测 majortom 的对话并发能力。
//
// 原理：起一个假的 OpenAI 兼容 LLM（SSE 流式，可控延迟），再拉起真实的 `majortom serve`，
// 用 N 条 WebSocket（N 个会话）发 chat，量墙钟时间、加速比与服务端 RSS。
//
// 测试项：
//   1. 串行基线：N 个会话依次对话（每次只有一个请求在飞）
//   2. 跨会话并发：N 个会话同时对话（应 ≈ 串行/N，LLM 峰值并发 = N）
//   3. 同会话串行：一条 WS 连发两条 chat，验证同会话 turn 串行（LLM 峰值并发 = 1）
//   4. 中断：慢请求进行中发 interrupt，确认该 turn 被取消
//
// 用法：
//   node scripts/chat-concurrency-test.mjs [--sessions 8] [--delay 600] [--rounds 3]
//                                          [--port 58787] [--bin ./bin/majortom]
//                                          [--json out.json]
//                                          [--skip-serial] [--skip-same-session] [--skip-interrupt]
//
// 注意：默认隔离 MAJORTOM_HOME 到临时目录，端口限制在 58787-58799（见 AGENTS.md），
// 不会碰真实 ~/.majortom，也不会占用 8787。

import http from 'node:http';
import { spawn, execSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, rmSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

// ---------- args ----------
const argv = process.argv.slice(2);
const arg = (name, def) => {
  const i = argv.indexOf('--' + name);
  return i >= 0 && argv[i + 1] && !argv[i + 1].startsWith('--') ? argv[i + 1] : def;
};
const flag = (name) => argv.includes('--' + name);
const N = parseInt(arg('sessions', '8'), 10);
const DELAY = parseInt(arg('delay', '600'), 10);
const ROUNDS = parseInt(arg('rounds', '1'), 10);
const PORT = parseInt(arg('port', '58787'), 10);
const BIN = resolve(arg('bin', './bin/majortom'));
const JSON_OUT = arg('json', '');
const SKIP_SERIAL = flag('skip-serial');
const SKIP_SAME = flag('skip-same-session');
const SKIP_INTERRUPT = flag('skip-interrupt');

if (!(PORT >= 58787 && PORT <= 58799)) {
  console.error('端口必须在 58787-58799（见 AGENTS.md：避免占用 8787 与真实 ~/.majortom）');
  process.exit(2);
}
if (!existsSync(BIN)) {
  console.error(`找不到二进制 ${BIN}，先 go build -o bin/majortom ./cmd/majortom`);
  process.exit(2);
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const median = (a) => {
  const s = [...a].sort((x, y) => x - y);
  return s.length ? s[Math.floor(s.length / 2)] : 0;
};

// ---------- fake LLM ----------
// 每个 POST 记一条时间线，用来算「同时在飞的请求峰值」；GET /models 回一个模型列表。
const llm = { inFlight: 0, maxInFlight: 0, total: 0, timelines: [] };
const llmServer = http.createServer((req, res) => {
  if (req.method === 'GET' && req.url.endsWith('/models')) {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ data: [{ id: 'm' }] }));
    return;
  }
  if (req.method !== 'POST') {
    res.writeHead(404);
    res.end();
    return;
  }
  req.resume();
  req.on('end', () => {
    llm.inFlight++;
    llm.total++;
    llm.maxInFlight = Math.max(llm.maxInFlight, llm.inFlight);
    const rec = { start: Date.now(), end: 0 };
    llm.timelines.push(rec);
    const finish = () => {
      if (rec.end) return;
      llm.inFlight--;
      rec.end = Date.now();
    };
    res.on('close', finish);

    const send = (obj) => res.write('data: ' + JSON.stringify(obj) + '\n\n');
    // 立即返回 200 并开流（像真实模型一样先建连再思考），\n    // DELAY 模拟思考时间，之后分 4 个小 chunk 输出。
    res.writeHead(200, {
      'Content-Type': 'text/event-stream',
      'Cache-Control': 'no-cache',
      Connection: 'keep-alive',
    });
    res.flushHeaders?.();
    const pieces = ['pong', '-', 'from', '-fake'];
    let i = 0;
    const tick = () => {
      if (res.writableEnded || res.destroyed) return finish();
      send({ id: 'c1', model: 'm', choices: [{ index: 0, delta: { content: pieces[i] }, finish_reason: null }] });
      i++;
      if (i < pieces.length) {
        setTimeout(tick, Math.max(1, Math.floor(DELAY / 16)));
      } else {
        send({ id: 'c1', model: 'm', choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] });
        res.write('data: [DONE]\n\n');
        res.end();
        finish();
      }
    };
    setTimeout(tick, DELAY);
  });
});
await new Promise((r) => llmServer.listen(0, '127.0.0.1', r));
const llmPort = llmServer.address().port;

// ---------- isolated home ----------
const home = mkdtempSync(join(tmpdir(), 'mjt-conc-'));
const cfgPath = join(home, 'config.toml');
writeFileSync(
  cfgPath,
  `provider = "openai"
base_url = "http://127.0.0.1:${llmPort}/v1"
model = "m"
api_key = "test-key"
max_steps = 5
approval_mode = "manual"
memory_window = 50
telemetry = "off"
data_dir = "${home}"
`,
);

// ---------- start server ----------
const srv = spawn(BIN, ['serve', '--listen', `127.0.0.1:${PORT}`, '--config', cfgPath], {
  env: { ...process.env, MAJORTOM_HOME: home, MAJORTOM_CONFIG: cfgPath, NO_COLOR: '1' },
  stdio: ['ignore', 'pipe', 'pipe'],
});
let srvLog = '';
srv.stdout.on('data', (d) => (srvLog += d));
srv.stderr.on('data', (d) => (srvLog += d));

const base = `http://127.0.0.1:${PORT}`;
const wsBase = `ws://127.0.0.1:${PORT}/api/v1/ws`;

async function waitHealth(ms = 20000) {
  const until = Date.now() + ms;
  while (Date.now() < until) {
    if (srv.exitCode !== null) throw new Error('server exited early:\n' + srvLog);
    try {
      const r = await fetch(base + '/healthz');
      if (r.ok) return;
    } catch {}
    await sleep(100);
  }
  throw new Error('server did not become healthy:\n' + srvLog);
}

const rssMB = () => {
  try {
    const out = execSync(`ps -o rss= -p ${srv.pid}`).toString().trim();
    return Math.round(parseInt(out, 10) / 1024);
  } catch {
    return -1;
  }
};

// ---------- HTTP / WS helpers ----------
async function newSession() {
  const r = await fetch(base + '/api/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: '{}',
  });
  if (!r.ok) throw new Error('create session: ' + r.status);
  return (await r.json()).id;
}

function openWS(id) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(`${wsBase}?session_id=${id}`);
    // pending: 已发出、还没收到 done 的 chat（同会话串行，done 按发送顺序返回）
    // 流式增量走 assistant_delta，收尾还有一个 assistant 事件带完整正文（两者会重叠）。
    const state = {
      ws, id, ready: false, pending: [], deltas: '', final: '',
      doneCount: 0, last: null, systemNotices: [],
    };
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      state.last = m;
      if (m.type === 'ready' && !state.ready) {
        state.ready = true;
        resolve(state);
      }
      if (m.type === 'message' && m.role === 'system' && typeof m.content === 'string') {
        state.systemNotices.push(m.content);
      }
      if (m.type === 'event' && typeof m.content === 'string') {
        if (m.kind === 'assistant_delta') state.deltas += m.content;
        if (m.kind === 'assistant') state.final = m.content;
      }
      if (m.type === 'done') {
        state.doneCount++;
        const p = state.pending.shift();
        const reply = state.final || state.deltas;
        state.deltas = '';
        state.final = '';
        if (p) p.resolve({ ms: Date.now() - p.t0, reply, err: m.error || '' });
      }
    };
    ws.onerror = (e) => reject(new Error('ws error: ' + (e.message || e.type)));
    ws.onclose = () => {
      state.closed = true;
      while (state.pending.length) state.pending.shift().reject(new Error('ws closed'));
    };
  });
}

// 发一条 chat，等到它对应的 done；返回 {ms, reply, err}
function chat(state, text, timeoutMs = 60000) {
  return new Promise((resolve, reject) => {
    const entry = { t0: Date.now(), resolve, reject };
    const timer = setTimeout(() => {
      state.pending = state.pending.filter((p) => p !== entry);
      reject(new Error('chat timeout: ' + text));
    }, timeoutMs);
    const done = entry.resolve;
    entry.resolve = (v) => {
      clearTimeout(timer);
      done(v);
    };
    state.pending.push(entry);
    state.ws.send(JSON.stringify({ type: 'chat', text }));
  });
}

// ---------- report plumbing ----------
const report = { config: { sessions: N, delay_ms: DELAY, rounds: ROUNDS, port: PORT }, checks: {}, results: {}, errors: [] };
const say = (s = '') => console.log(s);
const check = (name, ok, detail) => {
  report.checks[name] = { ok, detail };
  say(`  ${ok ? '✔' : '✘'} ${name}: ${detail}`);
};

say(`# majortom 对话并发实测`);
say(`sessions=${N} llm_delay=${DELAY}ms rounds=${ROUNDS} port=${PORT} bin=${BIN}`);
say(`隔离 home=${home}`);
say('');

let exitCode = 0;
try {
  await waitHealth();
  const rssStart = rssMB();
  report.results.rss_start_mb = rssStart;

  // 建 N 个会话，每个会话一条常驻 WS（串行/并发共用同一批会话，口径一致）
  const states = [];
  const tSetup = Date.now();
  for (let i = 0; i < N; i++) states.push(await openWS(await newSession()));
  say(`建立 ${N} 个会话 + WS（含 ready 握手）耗时 ${Date.now() - tSetup}ms`);
  say('');

  // ---------- 1. 串行基线 ----------
  let serial = null;
  if (!SKIP_SERIAL) {
    const t0 = Date.now();
    const per = [];
    for (const st of states) {
      const r = await chat(st, 'ping serial');
      per.push(r.ms);
      if (r.err || r.reply.trim() === '') throw new Error(`serial ${st.id}: err=${r.err} reply=${r.reply}`);
    }
    serial = { wall_ms: Date.now() - t0, per_ms: per, median_ms: median(per) };
    report.results.serial = serial;
    say(`[1] 串行基线: ${N} 个会话依次对话`);
    say(`    墙钟 ${serial.wall_ms}ms，单会话中位 ${serial.median_ms}ms，LLM 峰值并发 ${llm.maxInFlight}`);
    check('串行时 LLM 峰值并发=1', llm.maxInFlight === 1, `peak=${llm.maxInFlight}`);
    llm.maxInFlight = 0;
    say('');
  }

  // ---------- 2. 跨会话并发 ----------
  const parallelRuns = [];
  for (let round = 0; round < ROUNDS; round++) {
    llm.maxInFlight = 0;
    const t0 = Date.now();
    const outcomes = await Promise.all(states.map((st) => chat(st, `ping parallel r${round}`)));
    const wall = Date.now() - t0;
    const per = outcomes.map((o) => o.ms);
    const bad = outcomes.filter((o) => o.err || o.reply.trim() === '');
    parallelRuns.push({ wall_ms: wall, per_ms: per, median_ms: median(per), peak: llm.maxInFlight, failed: bad.length });
    if (bad.length) throw new Error('parallel failures: ' + JSON.stringify(bad.slice(0, 3)));
  }
  const par = {
    runs: parallelRuns,
    wall_ms: median(parallelRuns.map((r) => r.wall_ms)),
    peak_inflight: Math.max(...parallelRuns.map((r) => r.peak)),
    failed: parallelRuns.reduce((a, r) => a + r.failed, 0),
  };
  report.results.parallel = par;
  say(`[2] 跨会话并发: ${N} 个会话同时对话（${ROUNDS} 轮，取墙钟中位数）`);
  say(`    墙钟中位 ${par.wall_ms}ms（${parallelRuns.map((r) => r.wall_ms).join('/')}），单会话中位 ${median(parallelRuns[0].per_ms)}ms`);
  say(`    LLM 峰值并发 ${par.peak_inflight}，失败 ${par.failed}`);
  if (serial) {
    const speedup = serial.wall_ms / par.wall_ms;
    report.results.speedup = speedup;
    say(`    加速比 = ${speedup.toFixed(2)}x（理想 ${N}x）`);
    check(`加速比 ≥ ${(N * 0.8).toFixed(1)}x`, speedup >= N * 0.8, `${speedup.toFixed(2)}x`);
  }
  check(`并发时 LLM 峰值并发=${N}`, par.peak_inflight === N, `peak=${par.peak_inflight}`);
  say('');

  // ---------- 3. 同会话串行 ----------
  if (!SKIP_SAME) {
    const st = states[0];
    llm.maxInFlight = 0;
    const one = await chat(st, 'same-session warmup');
    const single = one.ms;
    llm.maxInFlight = 0;
    const t0 = Date.now();
    const both = await Promise.all([chat(st, 'same-session A'), chat(st, 'same-session B')]);
    const wall = Date.now() - t0;
    report.results.same_session = { single_ms: single, two_chats_wall_ms: wall, peak: llm.maxInFlight };
    say(`[3] 同会话串行: 同一条 WS 连发两条 chat`);
    say(`    单条 ${single}ms；两条合计墙钟 ${wall}ms（≈2×），LLM 峰值并发 ${llm.maxInFlight}`);
    check('同会话内不并行（峰值并发=1）', llm.maxInFlight === 1, `peak=${llm.maxInFlight}`);
    check('两条 chat 没有丢（都有回复）', both.every((r) => r.reply.trim() !== ''), JSON.stringify(both.map((r) => r.reply)));
    check('墙钟 ≥ 1.6×单条', wall >= single * 1.6, `${wall}ms vs single ${single}ms`);
    llm.maxInFlight = 0;
    say('');
  }

  // ---------- 4. 中断 ----------
  if (!SKIP_INTERRUPT) {
    const st = states[0];
    st.systemNotices.length = 0;
    const slow = chat(st, 'slow request');
    await sleep(150);
    st.ws.send(JSON.stringify({ type: 'interrupt' }));
    const r = await slow;
    // 判据：turn 在远小于「完整模型延迟」的时间里结束，且带取消错误（context canceled），
    // 而不是等模型自己吐完（≈ DELAY），也不是把中断误报成模型错误。
    const fast = r.ms < DELAY * 0.6;
    const canceled = /context canceled|cancelled/i.test(r.err);
    const interruptedNotice = st.systemNotices.some((s) => /Interrupted this turn/i.test(s));
    report.results.interrupt = { ms: r.ms, error: r.err, fast, canceled, interruptedNotice };
    say(`[4] 中断: 慢请求发出 150ms 后发 interrupt`);
    say(`    turn 在 ${r.ms}ms 结束（完整模型延迟 ≈${DELAY}ms），done.error = ${JSON.stringify(r.err)}`);
    say(`    用户看到的系统消息 = ${JSON.stringify(st.systemNotices.filter((s) => /Interrupted/i.test(s)))}`);
    check('interrupt 提前终止了 turn', fast, `${r.ms}ms < ${Math.round(DELAY * 0.6)}ms`);
    check('被中断的 turn 报取消而非模型错误', canceled, `error=${JSON.stringify(r.err)}`);
    check('用户看到 "Interrupted this turn." 提示', interruptedNotice, `notices=${st.systemNotices.length}`);
    say('');
  }

  for (const st of states) st.ws.close();
  await sleep(200);
  report.results.rss_end_mb = rssMB();
  report.results.total_llm_requests = llm.total;
} catch (e) {
  exitCode = 1;
  report.errors.push(String(e && e.message ? e.message : e));
  console.error('FAILED:', e.message);
  console.error('--- server log (tail) ---');
  console.error(srvLog.split('\n').slice(-40).join('\n'));
} finally {
  srv.kill('SIGTERM');
  llmServer.close();
  await sleep(200);
  try {
    rmSync(home, { recursive: true, force: true });
  } catch {}
}

if (JSON_OUT) {
  writeFileSync(JSON_OUT, JSON.stringify(report, null, 2));
  console.log(`结果 JSON: ${JSON_OUT}`);
}
process.exit(exitCode);
