#!/usr/bin/env node
// Tạo quan hệ giao việc (agent links) giữa các bot Dương Sinh theo agent-links.json.
//
//   COS tổng (assistant) ──► cố vấn chiến lược
//                        └─► COS các phòng ──► nhân viên phòng
//
// Gọi WebSocket RPC `agents.links.create` của GoClaw (không có CLI/HTTP tương đương).
// An toàn chạy lại nhiều lần: link nào đã có thì bỏ qua, link bị tắt thì bật lại.
// Mặc định CHỈ CHẠY THỬ (in ra việc sẽ làm); thêm --apply để thực sự tạo.
//
// Yêu cầu: Node.js >= 22 (có sẵn WebSocket).
//
//   export GOCLAW_URL=https://goclaw.dsc.edu.vn
//   export GOCLAW_TOKEN=<gateway token>        # không ghi token vào file/lệnh lưu lịch sử
//   node scripts/duongsinh/agent-links.mjs            # chạy thử
//   node scripts/duongsinh/agent-links.mjs --apply    # tạo thật
//
// Tùy chọn: --config <file>  --user <user_id, mặc định "system">  --max-concurrent <n, mặc định 3>

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));

function parseArgs(argv) {
  const o = { apply: false, config: resolve(here, "agent-links.json"), user: process.env.GOCLAW_USER_ID || "system", maxConcurrent: 3 };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--apply") o.apply = true;
    else if (a === "--config") o.config = resolve(argv[++i]);
    else if (a === "--user") o.user = argv[++i];
    else if (a === "--max-concurrent") o.maxConcurrent = Number(argv[++i]);
    else if (a === "-h" || a === "--help") { o.help = true; }
    else { console.error(`Tham số không hợp lệ: ${a}`); process.exit(2); }
  }
  return o;
}

// Dựng danh sách link từ sơ đồ phòng ban.
export function buildLinks(cfg) {
  const links = [];
  const orch = cfg.orchestrator.key;
  if (cfg.advisor) links.push({ from: orch, to: cfg.advisor.key, description: cfg.advisor.description });
  for (const d of cfg.departments) {
    links.push({ from: orch, to: d.cos.key, description: d.cos.description, dept: d.name });
    for (const s of d.staff) links.push({ from: d.cos.key, to: s.key, description: s.description, dept: d.name });
  }
  return links;
}

class Rpc {
  constructor(url) {
    this.url = url;
    this.seq = 0;
    this.pending = new Map();
  }
  open() {
    return new Promise((resolveOpen, reject) => {
      const ws = new WebSocket(this.url);
      this.ws = ws;
      ws.addEventListener("open", () => resolveOpen());
      ws.addEventListener("error", () => reject(new Error(`Không kết nối được ${this.url}`)));
      ws.addEventListener("close", () => {
        for (const p of this.pending.values()) p.reject(new Error("Kết nối bị đóng"));
        this.pending.clear();
      });
      ws.addEventListener("message", (ev) => {
        let f;
        try { f = JSON.parse(typeof ev.data === "string" ? ev.data : Buffer.from(ev.data).toString()); } catch { return; }
        if (f.type !== "res") return; // bỏ qua event
        const p = this.pending.get(f.id);
        if (!p) return;
        this.pending.delete(f.id);
        if (f.ok) p.resolve(f.payload);
        else p.reject(new Error(`${f.error?.code ?? "ERROR"}: ${f.error?.message ?? "lỗi không rõ"}`));
      });
    });
  }
  call(method, params = {}) {
    const id = String(++this.seq);
    return new Promise((resolveCall, reject) => {
      const t = setTimeout(() => { this.pending.delete(id); reject(new Error(`Hết thời gian chờ ${method}`)); }, 30000);
      this.pending.set(id, {
        resolve: (v) => { clearTimeout(t); resolveCall(v); },
        reject: (e) => { clearTimeout(t); reject(e); },
      });
      this.ws.send(JSON.stringify({ type: "req", id, method, params }));
    });
  }
  close() { try { this.ws.close(); } catch { /* ignore */ } }
}

function toWsUrl(base) {
  const u = new URL(base);
  u.protocol = u.protocol === "http:" ? "ws:" : "wss:";
  u.pathname = "/ws";
  return u.toString();
}

async function main() {
  const opt = parseArgs(process.argv.slice(2));
  if (opt.help) {
    console.log("Xem hướng dẫn ở đầu file scripts/duongsinh/agent-links.mjs");
    return;
  }
  const base = process.env.GOCLAW_URL;
  const token = process.env.GOCLAW_TOKEN;
  if (!base || !token) {
    console.error("Thiếu GOCLAW_URL hoặc GOCLAW_TOKEN (đặt bằng biến môi trường).");
    process.exit(2);
  }
  if (!Number.isInteger(opt.maxConcurrent) || opt.maxConcurrent < 1) {
    console.error("--max-concurrent phải là số nguyên >= 1");
    process.exit(2);
  }

  const cfg = JSON.parse(readFileSync(opt.config, "utf8"));
  const wanted = buildLinks(cfg);

  const rpc = new Rpc(toWsUrl(base));
  await rpc.open();
  try {
    await rpc.call("connect", { token, user_id: opt.user });

    // 1. Mọi bot trong sơ đồ phải tồn tại.
    const { agents } = await rpc.call("agents.list");
    const have = new Map(agents.map((a) => [a.id, a]));
    const keys = [...new Set(wanted.flatMap((l) => [l.from, l.to]))];
    const missing = keys.filter((k) => !have.has(k));
    if (missing.length) {
      console.error(`Không thấy ${missing.length} bot trên gateway: ${missing.join(", ")}`);
      console.error("Kiểm tra lại key trong agent-links.json (hoặc bot đang không ở trạng thái active).");
      process.exit(1);
    }
    const notPredef = keys.filter((k) => have.get(k).agentType !== "predefined");
    if (notPredef.length) {
      console.error(`Bot nhận việc phải là loại predefined, nhưng đây không phải: ${notPredef.join(", ")}`);
      process.exit(1);
    }

    // 2. Link hiện có của từng bot giao việc.
    const existing = new Map(); // "from>to" -> link
    for (const from of new Set(wanted.map((l) => l.from))) {
      const { links } = await rpc.call("agents.links.list", { agentId: from, direction: "from" });
      for (const l of links ?? []) existing.set(`${l.source_agent_key}>${l.target_agent_key}`, l);
    }

    // 3. Tạo link còn thiếu.
    let created = 0, enabled = 0, skipped = 0, failed = 0;
    for (const l of wanted) {
      const tag = `${l.from} → ${l.to}`;
      const cur = existing.get(`${l.from}>${l.to}`);
      if (cur && cur.status === "active") { console.log(`  = giữ nguyên   ${tag}`); skipped++; continue; }
      if (cur) {
        if (!opt.apply) { console.log(`  ~ sẽ bật lại   ${tag}`); continue; }
        try {
          await rpc.call("agents.links.update", { linkId: cur.id, status: "active", description: l.description });
          console.log(`  ~ đã bật lại   ${tag}`); enabled++;
        } catch (e) { console.error(`  ! lỗi          ${tag}: ${e.message}`); failed++; }
        continue;
      }
      if (!opt.apply) { console.log(`  + sẽ tạo       ${tag}`); continue; }
      try {
        await rpc.call("agents.links.create", {
          sourceAgent: l.from,
          targetAgent: l.to,
          direction: "outbound",
          description: l.description,
          maxConcurrent: opt.maxConcurrent,
        });
        console.log(`  + đã tạo       ${tag}`); created++;
      } catch (e) { console.error(`  ! lỗi          ${tag}: ${e.message}`); failed++; }
    }

    console.log("");
    if (!opt.apply) {
      console.log(`CHẠY THỬ: ${wanted.length} link theo sơ đồ. Thêm --apply để tạo thật.`);
      return;
    }
    console.log(`Kết quả: tạo mới ${created}, bật lại ${enabled}, giữ nguyên ${skipped}, lỗi ${failed}.`);

    // 4. Kiểm tra lại từ gateway.
    let bad = 0;
    for (const from of new Set(wanted.map((l) => l.from))) {
      const { links } = await rpc.call("agents.links.list", { agentId: from, direction: "from" });
      const act = new Set((links ?? []).filter((x) => x.status === "active").map((x) => x.target_agent_key));
      for (const l of wanted.filter((x) => x.from === from)) if (!act.has(l.to)) { console.error(`  ✗ thiếu ${l.from} → ${l.to}`); bad++; }
    }
    console.log(bad === 0 ? `Kiểm tra lại: đủ ${wanted.length}/${wanted.length} link đang hoạt động.` : `Kiểm tra lại: còn thiếu ${bad} link.`);
    if (failed || bad) process.exit(1);
  } finally {
    rpc.close();
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((e) => { console.error(`Lỗi: ${e.message}`); process.exit(1); });
}
