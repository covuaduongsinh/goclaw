#!/usr/bin/env node
// Tạo quan hệ giao việc (agent links) giữa các bot Dương Sinh theo agent-links.json.
//
//   Thầy Tường ─► COS tổng ◄─► COS 5 phòng ◄─► nhân viên phòng
//                     ◄─► cố vấn chiến lược      (COS ◄─► COS: giao nhau; Dev ─► QA, Ops ─► QA)
//
// Gọi WebSocket RPC `agents.links.*` của GoClaw (không có CLI/HTTP tương đương).
// Mỗi link là một chiều; mô tả link là vai trò của bot đích (được chèn vào prompt bot nguồn).
// An toàn chạy lại nhiều lần: link đã có thì bỏ qua, link bị tắt thì bật lại.
// Mặc định CHỈ CHẠY THỬ (in ra việc sẽ làm); thêm --apply để thực sự tạo.
//
// Yêu cầu: Node.js >= 22 (có sẵn WebSocket).
//
//   export GOCLAW_URL=https://goclaw.dsc.edu.vn
//   export GOCLAW_TOKEN=<gateway token>        # không ghi token vào file/lệnh lưu lịch sử
//   node scripts/duongsinh/agent-links.mjs            # chạy thử
//   node scripts/duongsinh/agent-links.mjs --apply    # tạo thật
//
// Tùy chọn:
//   --config <file>           file sơ đồ (mặc định agent-links.json cạnh script)
//   --orchestrator <key>      key bot COS tổng (mặc định: tự dò theo tên hiển thị, xem nameMatch)
//   --user <user_id>          mặc định "system"
//   --max-concurrent <n>      mặc định 3
//   --sync-descriptions       cập nhật mô tả của link đã có nếu khác file cấu hình

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));

function parseArgs(argv) {
  const o = {
    apply: false,
    syncDescriptions: false,
    config: resolve(here, "agent-links.json"),
    user: process.env.GOCLAW_USER_ID || "system",
    maxConcurrent: 3,
    orchestrator: process.env.GOCLAW_ORCHESTRATOR || "",
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--apply") o.apply = true;
    else if (a === "--sync-descriptions") o.syncDescriptions = true;
    else if (a === "--config") o.config = resolve(argv[++i]);
    else if (a === "--user") o.user = argv[++i];
    else if (a === "--orchestrator") o.orchestrator = argv[++i];
    else if (a === "--max-concurrent") o.maxConcurrent = Number(argv[++i]);
    else if (a === "-h" || a === "--help") o.help = true;
    else { console.error(`Tham số không hợp lệ: ${a}`); process.exit(2); }
  }
  return o;
}

// Dựng danh sách link một chiều từ sơ đồ. `orch` là key COS tổng.
export function buildLinks(cfg, orch) {
  const t = { down: true, up: true, lateral: true, peers: true, assistant: true, ...(cfg.tiers ?? {}) };
  const role = (k) => (k === orch ? cfg.roles.$orchestrator : cfg.roles[k]);
  const out = [];
  const seen = new Set();
  const add = (tier, from, to) => {
    if (from === to || seen.has(`${from}>${to}`)) return;
    const description = role(to);
    if (!description) throw new Error(`Thiếu mô tả vai trò (roles) cho bot "${to}"`);
    seen.add(`${from}>${to}`);
    out.push({ tier, from, to, description });
  };
  const cosKeys = cfg.departments.map((d) => d.cos);

  if (t.down) {
    if (cfg.advisor) add("down", orch, cfg.advisor);
    for (const d of cfg.departments) {
      add("down", orch, d.cos);
      for (const s of d.staff) add("down", d.cos, s);
    }
  }
  if (t.up) {
    if (cfg.advisor) add("up", cfg.advisor, orch);
    for (const d of cfg.departments) {
      add("up", d.cos, orch);
      for (const s of d.staff) add("up", s, d.cos);
    }
  }
  if (t.lateral) {
    for (const a of cosKeys) for (const b of cosKeys) add("lateral", a, b);
  }
  if (t.peers) {
    for (const p of cfg.peers ?? []) add("peers", p.from, p.to);
  }
  if (t.assistant && cfg.assistant) {
    add("assistant", cfg.assistant, orch);
    for (const c of cosKeys) add("assistant", cfg.assistant, c);
  }
  return out;
}

// Tìm key COS tổng: ưu tiên --orchestrator, rồi cfg.orchestrator.key, rồi dò theo tên hiển thị.
export function resolveOrchestrator(cfg, agents, override) {
  const byKey = new Map(agents.map((a) => [a.id, a]));
  const explicit = override || cfg.orchestrator?.key;
  if (explicit) {
    if (!byKey.has(explicit)) throw new Error(`Không thấy bot COS tổng với key "${explicit}" trên gateway.`);
    return explicit;
  }
  const re = new RegExp(cfg.orchestrator?.nameMatch ?? "COS tổng", "i");
  const hits = agents.filter((a) => re.test(a.name ?? ""));
  if (hits.length === 1) return hits[0].id;
  const list = (hits.length ? hits : agents).map((a) => `  - ${a.id}  (${a.name ?? "?"})`).join("\n");
  throw new Error(
    hits.length === 0
      ? `Không tự dò được COS tổng (không bot nào có tên khớp "${re.source}"). Chạy lại với --orchestrator <key>. Các bot hiện có:\n${list}`
      : `Có ${hits.length} bot khớp tên COS tổng, hãy chọn một bằng --orchestrator <key>:\n${list}`,
  );
}

// Link `l` (đã có trên gateway) có cho phép `from` giao việc cho `to` không?
function covers(l, from, to) {
  if (l.status !== "active") return false;
  const d = l.direction;
  if (l.source_agent_key === from && l.target_agent_key === to) return d === "outbound" || d === "bidirectional";
  if (l.source_agent_key === to && l.target_agent_key === from) return d === "inbound" || d === "bidirectional";
  return false;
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

async function loadLinks(rpc, sources) {
  const all = new Map(); // id -> link
  for (const k of sources) {
    const { links } = await rpc.call("agents.links.list", { agentId: k, direction: "all" });
    for (const l of links ?? []) all.set(l.id, l);
  }
  return [...all.values()];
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

  const rpc = new Rpc(toWsUrl(base));
  await rpc.open();
  try {
    await rpc.call("connect", { token, user_id: opt.user });

    // 1. Xác định bot COS tổng và kiểm tra mọi bot trong sơ đồ đều tồn tại.
    const { agents } = await rpc.call("agents.list");
    const orch = resolveOrchestrator(cfg, agents, opt.orchestrator);
    const orchAgent = agents.find((a) => a.id === orch);
    console.log(`COS tổng: ${orch} (${orchAgent?.name ?? "?"})\n`);

    const wanted = buildLinks(cfg, orch);
    const have = new Map(agents.map((a) => [a.id, a]));
    const keys = [...new Set(wanted.flatMap((l) => [l.from, l.to]))];
    const missing = keys.filter((k) => !have.has(k));
    if (missing.length) {
      console.error(`Không thấy ${missing.length} bot trên gateway: ${missing.join(", ")}`);
      console.error("Kiểm tra lại key trong agent-links.json (hoặc bot đang không ở trạng thái active).");
      process.exit(1);
    }
    const notPredef = [...new Set(wanted.map((l) => l.to))].filter((k) => have.get(k).agentType !== "predefined");
    if (notPredef.length) {
      console.error(`Bot nhận việc phải là loại predefined, nhưng đây không phải: ${notPredef.join(", ")}`);
      process.exit(1);
    }

    // 2. Link hiện có.
    const sources = [...new Set(wanted.map((l) => l.from))];
    const existing = await loadLinks(rpc, sources);

    // 3. Tạo link còn thiếu.
    const stat = { created: 0, enabled: 0, synced: 0, kept: 0, failed: 0 };
    let tier = "";
    for (const l of wanted) {
      if (l.tier !== tier) { tier = l.tier; console.log(`[${tier}]`); }
      const tag = `${l.from} → ${l.to}`;
      const direct = existing.find((x) => x.source_agent_key === l.from && x.target_agent_key === l.to);
      const cover = existing.find((x) => covers(x, l.from, l.to));

      if (cover) {
        const wantSync = opt.syncDescriptions && direct && direct.id === cover.id && (cover.description ?? "") !== l.description;
        if (!wantSync) { console.log(`  = giữ nguyên   ${tag}`); stat.kept++; continue; }
        if (!opt.apply) { console.log(`  ~ sẽ sửa mô tả ${tag}`); continue; }
        try {
          await rpc.call("agents.links.update", { linkId: cover.id, description: l.description });
          console.log(`  ~ đã sửa mô tả ${tag}`); stat.synced++;
        } catch (e) { console.error(`  ! lỗi          ${tag}: ${e.message}`); stat.failed++; }
        continue;
      }
      if (direct) { // có link cùng cặp nhưng đang tắt hoặc sai chiều -> sửa lại, giữ nguyên chiều ngược đang có
        const keepsReverse = direct.status === "active" && direct.direction === "inbound";
        const direction = keepsReverse ? "bidirectional" : "outbound";
        if (!opt.apply) { console.log(`  ~ sẽ bật lại   ${tag}`); continue; }
        try {
          await rpc.call("agents.links.update", { linkId: direct.id, status: "active", direction, description: l.description });
          direct.status = "active"; direct.direction = direction; // cập nhật bản sao cục bộ
          console.log(`  ~ đã bật lại   ${tag}${keepsReverse ? " (hai chiều)" : ""}`); stat.enabled++;
        } catch (e) { console.error(`  ! lỗi          ${tag}: ${e.message}`); stat.failed++; }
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
        console.log(`  + đã tạo       ${tag}`); stat.created++;
      } catch (e) { console.error(`  ! lỗi          ${tag}: ${e.message}`); stat.failed++; }
    }

    console.log("");
    if (!opt.apply) {
      console.log(`CHẠY THỬ: ${wanted.length} link theo sơ đồ. Thêm --apply để tạo thật.`);
      return;
    }
    console.log(`Kết quả: tạo mới ${stat.created}, bật lại ${stat.enabled}, sửa mô tả ${stat.synced}, giữ nguyên ${stat.kept}, lỗi ${stat.failed}.`);

    // 4. Kiểm tra lại từ gateway.
    const after = await loadLinks(rpc, sources);
    const bad = wanted.filter((l) => !after.some((x) => covers(x, l.from, l.to)));
    for (const l of bad) console.error(`  ✗ thiếu ${l.from} → ${l.to}`);
    console.log(bad.length === 0
      ? `Kiểm tra lại: đủ ${wanted.length}/${wanted.length} link đang hoạt động.`
      : `Kiểm tra lại: còn thiếu ${bad.length} link.`);
    if (stat.failed || bad.length) process.exit(1);
  } finally {
    rpc.close();
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((e) => { console.error(`Lỗi: ${e.message}`); process.exit(1); });
}
