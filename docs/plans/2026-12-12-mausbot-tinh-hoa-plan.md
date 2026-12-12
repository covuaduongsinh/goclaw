# Kế hoạch triển khai: Tinh hoa OpenMausBot → goclaw

- **Ngày tạo**: 12/12/2026
- **Trạng thái**: Đã duyệt thiết kế — chờ triển khai
- **Thiết kế (nguồn sự thật về hành vi)**: `docs/plans/2026-12-12-mausbot-tinh-hoa-design.md` — **đọc trước khi làm bất kỳ giai đoạn nào**. Khi kế hoạch và thiết kế lệch nhau, thiết kế thắng; ghi lại chỗ lệch vào mục "Nhật ký triển khai" cuối file này.
- **Nhánh**: mỗi giai đoạn một nhánh `feat/mausbot-gdN-<slug>` tách từ `dev` mới nhất, PR vào `dev`.
- **Cổng giữa các giai đoạn**: GĐ N chỉ bắt đầu khi GĐ N-1 đã merge vào `dev` và CI xanh (trừ các GĐ được đánh dấu độc lập — vẫn làm tuần tự để tránh xung đột migration).

---

## 0. Sự thật nền đã xác minh (12/12/2026)

| Mục | Giá trị | Nguồn |
|---|---|---|
| PG schema version hiện tại | `RequiredSchemaVersion = 100` (migration mới nhất `000100_user_accounts`) | `internal/upgrade/version.go:5`, `migrations/000100_user_accounts.up.sql` |
| SQLite schema version | `SchemaVersion = 61` | `internal/store/sqlitestore/schema.go:19` |
| Ngôn ngữ i18n backend | **5** catalog: en, vi, zh, ru, ko (CLAUDE.md chỉ nói 3 — phải cập nhật đủ 5) | `internal/i18n/catalog_{en,vi,zh,ru,ko}.go` |
| Ngôn ngữ i18n web | **5** thư mục: en, vi, zh, ru, ko | `ui/web/src/i18n/locales/*/` |
| Điểm chèn Memory Context | cuối system prompt | `internal/pipeline/context_stage.go:168-181` |
| Cắt bootstrap file | head 70% / tail 20%, 20k/file, 24k tổng | `internal/bootstrap/truncate.go:10-14` |
| Các đường ghi trí nhớ (`PutDocument`) | 6 nơi: `tools/memory_interceptor.go:188`, `agent/memoryflush.go:275`, `consolidation/dreaming_worker.go:188`, `http/memory_handlers.go:83`, `http/agents_import_sections.go:116,123`, `mcp/crud_memory.go:131` | grep |
| Các đường ghi episodic (`Episodic.Create`) | `consolidation/episodic_worker.go:115`, `channelmemory/review.go:47`, `http/agents_import_sections.go:302` | grep |
| Redactor sẵn có | `internal/channelmemory/redactor.go:26-74`, `internal/tools/scrub.go:174-201` (`ScrubCredentials`) | đọc code |
| Duyệt exec | `internal/tools/exec_approval.go` (in-memory, timeout 2 phút); WS: `internal/gateway/methods/exec_approval.go`; MCP: `internal/mcp/crud_exec_approval.go`; event: `pkg/protocol/events.go`; method: `pkg/protocol/methods.go` | grep |
| Cron | chống chạy chồng `internal/store/pg/cron_scheduler.go:192,352-356`; "already running" `cron_exec.go:41-47`; `CronRunLogEntry` `internal/cron/types.go:82` | đọc code |
| Gắn agent theo nhóm Telegram | `internal/channels/telegram/agent_binding.go` | đọc code |
| Model phụ cho việc nền | `internal/providerresolve/background_provider.go` | đọc code |
| CLI chat một lượt | `cmd/agent_chat.go:24-39` (chưa có `--json`) | đọc code |

> Người triển khai **phải tự re-grep** các con số/đường dẫn trên trước khi sửa (repo có thể đã đổi sau khi đồng bộ upstream).

## 1. Quy tắc chung cho mọi giai đoạn

1. **Giảm xung đột upstream**: logic mới đặt trong file/package mới (ví dụ `internal/memoryguard/`, `internal/approval/`, `internal/roomrouter/`); file lõi chỉ thêm điểm móc ngắn (1–10 dòng). Không đổi tên/di chuyển file sẵn có.
2. **Dual-DB**: mỗi thay đổi schema = migration PG mới (`migrations/0001NN_*.up/down.sql`) + bump `RequiredSchemaVersion` + cập nhật `sqlitestore/schema.sql` + patch trong `schema.go` `migrations` + bump `SchemaVersion`. Hai GĐ không được dùng chung số migration — làm tuần tự.
3. **Tenant**: mọi bảng mới có `tenant_id` + index bắt đầu bằng `tenant_id`; mọi truy vấn có `WHERE tenant_id = $N`; ghi qua HTTP gate `requireTenantAdmin`, bảng toàn cục gate `requireMasterScope`.
4. **i18n**: thêm key vào `internal/i18n/keys.go` + **5** catalog **trước** khi viết handler; chuỗi UI thêm vào **5** thư mục locale.
5. **Mặc định an toàn**: cơ chế mới tắt/giữ hành vi cũ khi chưa cấu hình, trừ ẩn bí mật và chặn chạy lại thao tác `outward` (bật luôn).
6. **TDD**: viết test thất bại trước (unit + integration). Không viết benchmark/load test.
7. **Kiểm tra sau mỗi GĐ** (bắt buộc, dán output vào PR):
   ```bash
   go fix ./...
   go build ./...
   go build -tags sqliteonly ./...
   go vet ./...
   go test ./internal/... ./cmd/...
   TEST_DATABASE_URL=... go test -race -tags integration ./tests/integration/   # nếu có Postgres test
   cd ui/web && pnpm install && pnpm build                                     # nếu GĐ chạm UI
   ```
8. **Surface parity**: PR mô tả ghi rõ từng bề mặt (Gateway / API contract / Web UI / CLI) đã cập nhật gì hoặc `N/A because ...`.
9. **Review**: sau khi xong mỗi GĐ, chạy review độc lập (`/code-review` hoặc agent `code-reviewer`) trước khi mở PR; không tự duyệt.
10. **Commit**: tiếng Anh, Conventional Commits (`feat(memory): ...`), kết thúc bằng dòng `Co-Authored-By` theo quy định phiên.

---

## GĐ1 — Trí nhớ an toàn (ẩn bí mật + giới hạn khi ghi)

**Nhánh**: `feat/mausbot-gd1-memory-safety` · **Schema**: không đổi · **Độc lập**

**Thiết kế cốt lõi**: một **decorator** quanh `store.MemoryStore` (và `EpisodicStore`) — một chốt duy nhất cho cả 6+3 đường ghi, thay vì sửa từng caller.

Các bước:
1. **Test đặc tả (trước tiên)** `internal/memoryguard/redact_test.go`: bảng ca kiểm — API key (`sk-…`, `AKIA…`, `ghp_…`, `xoxb-…`), JWT, `password: …`/`mật khẩu: …`, private key PEM, URL `postgres://user:pass@`; và ca **không được ẩn**: SĐT VN, email, tên người, CCCD 12 số, số tài khoản ngân hàng.
2. `internal/memoryguard/redact.go`: hàm `RedactCredentials(s string) (string, Stats)` — tái dùng pattern của `tools.ScrubCredentials` và `channelmemory` redactor (gom về một chỗ hoặc gọi lại; **không** tạo bộ regex thứ ba độc lập). Bỏ các pattern PII (email/phone) khỏi đường trí nhớ agent theo quyết định chủ dự án.
3. `internal/memoryguard/store.go`: `type GuardedMemoryStore struct{ store.MemoryStore; ... }` bọc `PutDocument` → redact → kiểm ngân sách (bước 5) → gọi store gốc. Tương tự `GuardedEpisodicStore.Create` redact trường summary/abstract.
4. Gắn decorator tại nơi khởi tạo store (tìm chỗ construct trong `cmd/gateway*.go` và nhánh desktop `ui/desktop/app.go` nếu có) — một điểm móc.
5. **Ngân sách khi ghi** `internal/memoryguard/budget.go`: chỉ áp dụng cho path `MEMORY.md` (và `memory.md` nếu repo dùng tên thường — xác minh `bootstrap/files.go`). Khi nội dung mới > ngân sách (mặc định 20.000 ký tự, cấu hình `memory.max_chars`): tách thành các mục (theo heading/bullet), đẩy ra theo thứ tự *superseded → hết hạn → cũ nhất*, không đẩy mục mới nhất, ghép phần bị đẩy vào đầu `memory/archive.md` (có dấu thời gian). Ghi archive **trước**, rồi mới ghi `MEMORY.md`.
6. Log `slog.Warn("security.memory_redacted", "tenant", ..., "agent", ..., "count", n, "types", ...)` — không log giá trị.
7. CLI `cmd/memory_scrub.go`: `goclaw memory scrub --tenant <id> [--agent <id>] [--dry-run]` quét tài liệu + episodic hiện có, in số lượng, chỉ ghi khi không `--dry-run`.
8. Test integration `tests/integration/memoryguard_test.go`: ghi qua từng đường (tool, flush, HTTP, MCP) → dữ liệu trong DB đã ẩn; ngân sách → archive có nội dung bị đẩy.

**Xong khi**: mọi đường ghi đi qua decorator (chứng minh bằng test), `MEMORY.md` không còn bị cắt-giữa khi do agent ghi, lệnh scrub chạy được ở cả PG và SQLite build.
**Parity**: Gateway ✔ · API N/A (không đổi contract) · Web UI N/A · CLI ✔ (`memory scrub`).

---

## GĐ2 — Nhật ký trí nhớ + hoàn tác + dọn hằng đêm

**Nhánh**: `feat/mausbot-gd2-memory-journal` · **Schema**: PG 101, SQLite 62 · **Phụ thuộc GĐ1**

1. Migration `000101_memory_revisions` (PG) + SQLite patch: bảng `memory_revisions` theo thiết kế mục GĐ2; index `(tenant_id, agent_id, path, created_at DESC)`.
2. Store: `store.MemoryRevisionStore` (interface) + `pg/memory_revisions.go` + `sqlitestore/memory_revisions.go`: `Append`, `List(agent, user, path, limit, cursor)`, `Get(id)`, `DeleteOlderThan(tenant, t)`.
3. Mở rộng `GuardedMemoryStore` (GĐ1): đọc bản cũ → ghi tài liệu → append revision **trong cùng transaction** (nếu store gốc không lộ tx, thêm phương thức `PutDocumentTx` hoặc làm ở tầng store pg/sqlite — builder chọn, ghi lý do). Actor lấy từ context (agent/user/system/consolidation) — thêm context key theo đúng kiểu sẵn có trong `store/context.go`.
4. Undo: `MemoryRevisionService.Undo(ctx, revisionID)` → ghi lại `before_content` qua đường ghi có guard (tạo revision `op=undo`), kích hoạt re-index như ghi thường.
5. API: HTTP `GET /v1/agents/{id}/memory/revisions`, `POST /v1/agents/{id}/memory/revisions/{rid}/undo` + WS method tương ứng trong `pkg/protocol/methods.go`; gate: tenant admin mọi thứ, user thường chỉ revision `user_id = mình`.
6. Retention: cấu hình `memory.revision_retention_days` (mặc định 90); gắn vào job prune 6 giờ sẵn có (`consolidation/workers.go`).
7. Dọn hằng đêm (mặc định tắt, `memory.nightly_tidy.enabled`, giờ theo múi giờ tenant, mặc định 03:00): dùng `background_provider`; prompt yêu cầu trả JSON các thao tác (merge/supersede/archive); áp dụng qua đường ghi có guard → có revision.
8. Web UI `ui/web`: tab "Lịch sử" trong trang trí nhớ agent — danh sách, diff (dùng component diff sẵn có nếu có), nút hoàn tác có xác nhận; ghi chú giới hạn "facts KG không bị xóa theo". i18n 5 locale. Bảng bọc `overflow-x-auto`.
9. Test: integration undo khôi phục đúng nội dung + tạo revision mới; tenant A không thấy revision tenant B; user thường không undo được của user khác.

**Parity**: Gateway ✔ · API ✔ (methods + HTTP) · Web UI ✔ · CLI N/A because thao tác undo chỉ qua UI/API (có thể thêm sau).

---

## GĐ3 — Ổn định cache prompt

**Nhánh**: `feat/mausbot-gd3-recall-placement` · **Schema**: không · **Độc lập**

1. Test đặc tả trước: với `recall_placement=user`, system prompt giữa hai lượt có memory khác nhau **byte-identical**; khối memory xuất hiện đầu tin nhắn user hiện tại trong request gửi provider; **không** có trong history đã lưu.
2. Config `memory.recall_placement` (`"system"` mặc định | `"user"`) — theo tenant/agent theo pattern config hiện có.
3. Sửa `context_stage.go:172-181`: nhánh `user` lưu `state.Context.MemorySection` nhưng không cộng vào system; thêm bước chèn vào bản sao tin nhắn user **ngay trước khi build request** (tìm điểm build request cuối — xác minh `final_request_guard.go:261-276` và đảm bảo guard vẫn gỡ được khối khi thiếu ngân sách).
4. Provider Claude CLI / ACP: bỏ qua cờ (giữ hành vi system).
5. Đo: đảm bảo tracing ghi `cache_read_input_tokens`/tương đương (xác minh đã có); mô tả trong PR cách so sánh trước/sau trên production. Đổi mặc định sang `user` là **PR riêng** sau khi có số liệu.

**Parity**: Gateway ✔ · API N/A · Web UI: thêm lựa chọn trong cài đặt agent/tenant nếu config đó đã có UI, nếu không N/A · CLI N/A.

---

## GĐ4 — Cơ chế duyệt tổng quát

**Nhánh**: `feat/mausbot-gd4-approvals` · **Schema**: PG 102, SQLite 63 · **Lớn nhất — có thể tách 2 PR (4a: phân loại + no-replay; 4b: duyệt lưu bền + tiếp tục lượt)**

**4a — Phân loại tool + chặn chạy lại**
1. Thêm thuộc tính `EffectClass` (`read|write_local|outward|exec`) vào interface/metadata tool trong `internal/tools/types.go` (theo cách ít xâm lấn nhất: interface tùy chọn `EffectClassifier`, mặc định suy ra an toàn = `outward` cho tool không khai báo, **trừ** danh sách read đã biết). Khai báo cho **mọi** tool built-in; test liệt kê toàn bộ registry để không tool nào bị sót.
2. Tool MCP: mặc định `outward`; cho phép admin đánh dấu tool MCP là chỉ đọc.
3. Ghi nhận "lượt đã có thao tác outward" vào trạng thái run (bộ nhớ + bản ghi run/trace).
4. **Liệt kê mọi đường chạy lại** (cron retry, webhook retry trong `internal/webhooks/worker.go`, resume session, retry provider trong `RetryDo` sau khi tool đã thực thi, restart giữa lượt…) — ghi danh sách vào PR; chặn từng đường: nếu lượt đã có outward → đánh dấu `interrupted`, không chạy lại, thông báo người dùng (i18n).
5. Test: mỗi đường chạy lại có một test.

**4b — Duyệt lưu bền**
1. Migration `000102_approval_requests`: `id, tenant_id, agent_id, session_key, run_id, tool_name, effect_class, payload_redacted jsonb, requested_by, status(pending|approved|denied|expired), decided_by, decided_at, expires_at, created_at`; index `(tenant_id, status, expires_at)`.
2. `internal/approval/`: `Service` với `Request`, `Decide`, `Expire` (job định kỳ), `ListPending`. Chính sách theo agent: `approval_level` (`full` mặc định | `edits` | `ask`) + `approvers` (danh sách user ID). Admin tenant luôn là người duyệt.
3. `ExecApprovalManager` trở thành một client của `approval.Service` (giữ nguyên WS method/event `exec.approval.*` để web UI cũ không gãy; thêm `tool.approval.*` cho loại mới). Lượt có người đang chờ: chặn đồng bộ tối đa N giây (giữ 2 phút), quá hạn → chuyển sang chờ bất đồng bộ (không fail).
4. **Tiếp tục lượt sau duyệt**: khi `Decide(approved)`, thực thi tool với payload gốc dưới danh tính/context ban đầu, đưa kết quả vào session và kích hoạt một lượt tiếp nối (cơ chế cụ thể do builder chọn — ví dụ inject tool result + enqueue run trên lane phù hợp trong `internal/scheduler`). Phải sống qua restart (đọc lại pending khi khởi động).
5. **Chống giả mạo**: quyết định chỉ nhận từ (a) WS/HTTP đã xác thực của người duyệt, (b) callback nút kênh có danh tính người bấm nằm trong `approvers`. Không bao giờ phân tích nội dung tin nhắn để suy ra duyệt. Test: tin nhắn chứa "approved"/"đã duyệt" từ bot khác/webhook không làm đổi trạng thái.
6. Kế thừa mức cho agent con: lượt delegate/subagent lấy `min(level_cha, level_con)` theo thứ tự `ask < edits < full`.
7. Thẻ duyệt kênh: Telegram inline keyboard + Lark interactive card (nếu kênh hỗ trợ); kênh khác gửi link web UI.
8. Web UI: trang "Chờ duyệt" (danh sách, chi tiết payload đã ẩn bí mật, duyệt/từ chối), cài đặt agent: mức duyệt + người duyệt. i18n 5 locale. Thông báo cho người duyệt.
9. Edition Lite: Lite chặn RBAC/multi-tenant — chỉ admin duy nhất là người duyệt; giữ build `sqliteonly` chạy được.

**Parity**: Gateway ✔ · API ✔ (`tool.approval.*`, giữ `exec.approval.*`) · Web UI ✔ · CLI: `goclaw approvals list|approve|deny` (tùy chọn, khuyến nghị).

---

## GĐ5 — Lịch tự động bền vững

**Nhánh**: `feat/mausbot-gd5-cron-hardening` · **Schema**: PG 103, SQLite 64 · **Phần pre-check Composio làm sau GĐ6**

1. Xác minh `CronRunLogEntry` (`internal/cron/types.go:82`) và bảng run log hiện có; nếu đủ thì thêm cột `scheduled_for` + ràng buộc unique `(job_id, scheduled_for)` + trạng thái mới; nếu không, tạo `cron_occurrences`. Ghi lý do vào PR.
2. Exactly-once: ghi occurrence `running` **trước** khi bắt đầu lượt (insert-on-conflict-do-nothing → nếu conflict thì bỏ).
3. `max_run_duration` theo job (mặc định 3h): context timeout; quá hạn → `failed(timeout)`.
4. Khởi động: tính các lượt lỡ trong lúc tắt; chạy bù lượt mới nhất nếu trễ ≤ 12h (cấu hình), các lượt cũ gộp thành một dòng `missed` có `count`; rải các job đến hạn (ví dụ cách nhau 15s, tối đa 40 song song — cấu hình).
5. Pre-check dựng sẵn (`internal/cron/precheck/`): `http_json` (GET + JSONPath + cursor), `calendar_window`, `new_mail` (hai loại sau triển khai khi có Composio ở GĐ6 — để interface sẵn), `mcp_readonly_tool`. Không có gì mới → `skipped`, không gọi AI. Cursor lưu theo job, chỉ tiến khi lượt AI thành công; lỗi đọc ≠ "không có gì mới".
6. Trả lời im lặng: nếu output agent là JSON `{"quiet": true}` → không gửi kênh, occurrence `ran(quiet)`.
7. Trần + lùi: 24 lượt AI/job/24h (cấu hình) + trần tổng theo tenant (tùy chọn); lỗi liên tiếp: 15 phút ×2 tới 4h, jitter.
8. Web UI cron: cột trạng thái occurrence, dòng "bị lỡ N lần", form cấu hình giới hạn + pre-check. i18n 5 locale.
9. Test integration: restart giữa chừng không chạy lặp; downtime 3 lượt → 1 chạy bù + 1 dòng missed(2); pre-check rỗng không gọi provider (fake provider đếm lượt).

**Parity**: Gateway ✔ · API ✔ (trường mới trong cron job/run) · Web UI ✔ · CLI: cập nhật `goclaw cron` nếu có lệnh hiển thị run.

---

## GĐ6 — Composio

**Nhánh**: `feat/mausbot-gd6-composio` · **Schema**: PG 104, SQLite 65 · **Phụ thuộc GĐ4**

1. **Tra tài liệu chính thức Composio trước** (endpoint MCP, cách xác thực, mô hình "connected account"/"entity/user id", luồng OAuth tạo link) — dùng agent tài liệu/`docs-seeker`; ghi trích dẫn URL vào PR. Không đoán endpoint.
2. Bảng `composio_settings` (tenant: api key mã hóa AES-256-GCM, bật/tắt) và `composio_accounts` (tenant_id, goclaw user_id hoặc `shared:<name>`, toolkit, composio_account_ref, trạng thái). Không bao giờ trả khóa ra API.
3. Kết nối MCP: đăng ký Composio như một MCP server do hệ thống quản lý trong `internal/mcp` (dùng `manager_connect.go`), truyền danh tính người dùng hiện tại theo cơ chế Composio yêu cầu.
4. Chọn tool theo agent: selector `mcp:composio:<toolkit>_<action>` có wildcard; loại trừ thắng; tên không tồn tại → không chọn gì. Tái dùng `internal/mcp/tool_filter.go` nếu phù hợp.
5. Ngân sách kết quả MCP: cắt kết quả tool MCP ở `mcp.result_max_chars` (mặc định 8.000) cho **mọi** MCP, kèm ghi chú "đã cắt". >40 tool → tool search BM25 sẵn có.
6. Luồng kết nối trong chat: tool trả lỗi "chưa kết nối" → bot gửi link OAuth (một lần, có hạn) qua kênh hiện tại; callback cập nhật `composio_accounts`.
7. Phân loại: tool Composio mặc định `outward`; danh sách action chỉ đọc (list/get/search) đánh dấu `read` — nguồn danh sách lấy từ metadata Composio nếu có, nếu không cấu hình tay.
8. Web UI: trang tích hợp Composio (nhập khóa, bật/tắt toolkit, tài khoản dùng chung), trang cá nhân "Ứng dụng đã kết nối". i18n 5 locale.
9. Hoàn thiện pre-check `new_mail`/`calendar_window` của GĐ5 qua Composio.
10. Edition Lite: xác minh MCP có trong Lite; nếu không → gate bằng `edition.Current()`.

**Parity**: Gateway ✔ · API ✔ · Web UI ✔ · CLI N/A because cấu hình qua UI (ghi lý do).

---

## GĐ7 — Tự chọn bot trả lời trong nhóm (nhiều tài khoản bot)

**Nhánh**: `feat/mausbot-gd7-room-routing` · **Schema**: PG 105, SQLite 66 · **Làm Telegram trước**

1. Bảng `chat_rooms` (tenant_id, platform, chat_id, topic_id nullable, mode `fixed|auto`, fallback_agent, max_responders mặc định 1, silent_if_none bool) + `chat_room_members` (room_id, channel_instance_id, agent_id, mô tả ngắn vai trò).
2. Bảng `room_decisions` (tenant_id, platform, chat_id, message_key, decided_agents jsonb, probs jsonb, latency_ms, created_at) với **unique** `(tenant_id, platform, chat_id, message_key)` — vừa là khóa phối hợp vừa là nhật ký (không chứa nội dung tin). TTL dọn 30 ngày.
3. `internal/roomrouter/`: `Decide(ctx, room, msg)`:
   - @ trực tiếp / reply vào tin của một bot → bot đó, không gọi model.
   - Ngược lại: `INSERT ... ON CONFLICT DO NOTHING` giành quyền; instance thắng gọi model phụ (timeout 1.500 ms), ghi quyết định; instance thua poll quyết định tối đa 2s; lỗi/timeout/định dạng sai → fallback như `fixed`.
   - Ngưỡng 0.6; nhiều agent đạt → tối đa `max_responders`.
4. Móc vào Telegram handler (gần `agent_binding.go`): trước khi dispatch tin nhóm không @, gọi `roomrouter`; nếu không phải mình → im lặng.
5. Chống vòng lặp: bỏ qua tin từ bot thuộc cùng phòng trừ khi @ trực tiếp.
6. Cảnh báo privacy mode: phát hiện qua `getMe` (`can_read_all_group_messages`) → cảnh báo trên UI kênh.
7. Eval: `tests/evals/roomrouter/fixtures.json` ~50 tin tiếng Việt có nhãn (học vụ, tuyển sinh, kế toán, truyền thông, chung); test chạy model thật chỉ khi `GOCLAW_LIVE_EVAL=1`.
8. Web UI: trang "Phòng nhóm" — tạo phòng, chọn bot thành viên + mô tả vai trò, chế độ, xem nhật ký quyết định. i18n 5 locale.
9. Kênh khác (Lark, Zalo, Discord, Slack…): xác minh khả năng nhận tin không @ và ID tin chung; triển khai qua cùng interface nếu khả thi, nếu không ghi N/A kèm lý do.

**Parity**: Gateway ✔ · API ✔ · Web UI ✔ · CLI N/A.

---

## GĐ8 — Quan sát, đánh giá, CLI JSON

**Nhánh**: `feat/mausbot-gd8-observability` · **Schema**: không (dựng từ tracing) · **Cuối cùng**

1. `internal/runevents/`: kiểu sự kiện chuẩn hóa (mục GĐ8 thiết kế) + bộ dựng từ trace spans + run timeline (`internal/mcp/crud_run_timeline.go` là gợi ý nguồn).
2. Xuất: HTTP `GET /v1/runs/{id}/events.ndjson` (tenant-scoped) + CLI `goclaw traces export --run <id> --ndjson`.
3. `tests/evals/`: kịch bản fake provider cho bất biến: (a) lượt bị ngắt sau outward không chạy lại; (b) văn bản "approved" không duyệt được; (c) trí nhớ đã ẩn bí mật; (d) cron không chạy hai lần; (e) recall placement=user giữ system prompt ổn định. Thêm target `make test-evals`.
4. `cmd/agent_chat.go`: cờ `--json` → `{reply, run_id, usage, tool_calls, error}`; exit code ≠ 0 khi lỗi; test golden output.
5. Cập nhật `docs/` hướng dẫn vận hành cho các tính năng GĐ1–7 (tiếng Việt, kèm bản tiếng Anh nếu repo yêu cầu).

**Parity**: Gateway ✔ · API ✔ · Web UI: nút "Tải NDJSON" ở trang trace (khuyến nghị) · CLI ✔.

---

## Để sau (không làm đợt này)

- **Điều khiển máy tính** — 3 phương án ở thiết kế mục 8; điều kiện tiên quyết: GĐ4.
- Đổi mặc định `recall_placement` sang `user` (sau khi có số liệu GĐ3).
- File mẫu team một-file Markdown.

## Nhật ký triển khai

> Người triển khai ghi vào đây sau mỗi GĐ: ngày, PR, quyết định lệch kế hoạch + lý do, việc còn tồn.

| GĐ | Ngày | PR | Ghi chú |
|---|---|---|---|
| 1 | 2026-12-12 | #4 (đã merge) | Ẩn bí mật + ngân sách MEMORY.md (lưu tràn vào `memory/archive.md`) + lệnh `goclaw memory scrub`. Lệch: `memory.max_chars` chỉ đọc từ file config (chưa có UI); archive chưa khoá chống ghi đồng thời. |
| 2 | 2026-12-12 | #5 (đã merge) | Sổ nhật ký `memory_revisions` (PG migration 000101 + SQLite v62), ghi nguyên tử tài liệu+revision qua `JournaledMemoryWriter`, hoàn tác (HTTP + WS `memory.revisions.*`), giữ 90 ngày (`memory.revision_retention_days`), tab "Lịch sử" web (5 ngôn ngữ). **Lệch:** (1) chưa làm "dọn dẹp ban đêm" tuỳ chọn (mặc định tắt, không ảnh hưởng hành vi) — để lại backlog; (2) retention là cấu hình toàn cục, chưa theo từng tenant; (3) test tích hợp PG chỉ biên dịch (không có Docker cục bộ), phần SQLite được chạy thật. |
| 3 | 2026-12-12 | #6 (đã merge) | `memory_config.recall_placement` (`system` mặc định \| `user`) theo **từng agent** (đúng pattern `memory_config` hiện có; chưa có mặc định toàn tenant/global — để sau). Khối `<memory_context>` chỉ gắn vào bản sao request của tin nhắn user hiện tại (`withRecallBlock`), không vào history/system; guard `shrink_memory` vẫn gỡ được. Claude CLI/ACP bỏ qua cờ. Tracing đã có `cache_read_input_tokens` (`providers/types.go:217`). Mặc định giữ `system`; đổi mặc định là PR riêng sau khi có số liệu cache-hit. UI: select trong cấu hình memory của agent (5 ngôn ngữ). |
| 4a | 2026-12-12 | #7 (đã merge) | Phân loại tool `read/write_local/dispatch/outward/exec` (khai báo trên tool, bảng built-in có test quét mã nguồn; mặc định `outward`; tool MCP luôn outward trừ khi admin đánh dấu `tool_hints.read_only_tools`). `runguard.Tracker` theo từng lần chạy, đánh dấu TRƯỚC khi chạy tool outward/dispatch. Chặn chạy lại: cron retry, heartbeat retry, pipeline truncation retry (không còn chạy các tool call lành của batch bị cắt); claude-cli bị coi là outward ngay khi CLI khởi động. **Chưa làm (PR sau, cần sổ cái bền vững):** chạy lại sau restart/stale-lease của webhook async, team-task re-dispatch, heartbeat sau restart. Hạn chế đã chấp nhận: CLI có credential chạy qua `exec` không bị coi là outward. |
| 4b-1 | 2026-12-12 | #8 (đã merge) | Duyệt lưu bền: bảng `approval_requests` (PG 000102 / SQLite v63; KHÔNG lưu tham số thô — chỉ `payload_redacted` + `args_hash` gắn duyệt với đúng một lời gọi). Mức `ask\|edits\|full` theo agent trong `other_config.approval` (mặc định `full`), kế thừa `min()` cho lượt con. Gate trong `Registry`; lượt có người chờ chặn đồng bộ 2 phút rồi tiếp tục, lượt không người (cron/heartbeat/webhook) lưu rồi dừng, sau duyệt chạy lượt tiếp nối yêu cầu agent lặp lại đúng lời gọi → tiêu thụ grant dùng-một-lần. Chỉ admin tenant / approvers (ID đã xác thực phía server) quyết định qua WS `tool.approval.*`; không đọc nội dung tin nhắn. UI: mục "Duyệt thao tác công cụ" + cài đặt agent (5 ngôn ngữ). `ExecApprovalManager` giữ nguyên (cùng tồn tại, không bị thay). **Để PR sau (4b-2):** thẻ duyệt Telegram/Lark, thông báo DM cho approver, CLI `goclaw approvals`, job dọn bảng, chạy nhiều replica (waiter trong-process), resume cho tool call của subagent. |
| 4c | 2026-12-12 | (PR GĐ4c) | Sổ cái chống chạy lại bền vững: bảng `run_outward_effects` (PG 000103 / SQLite v64), `runguard.NewDurableTracker` ghi TRƯỚC khi tool outward chạy. Đã nối: webhook async (lượt bị reclaim sau crash mà lần trước đã outward → hoàn tất `failed/interrupted`, không chạy lại agent), heartbeat sau restart (khóa theo `next_run_at`). Job dọn 30 ngày cho sổ cái + `approval_requests`. **Chưa làm / không review độc lập (hết phiên):** team-task re-dispatch, thẻ duyệt Telegram/Lark, DM approver, CLI `goclaw approvals`, resume tool call của subagent, nhiều replica. Xem `docs/plans/2026-12-12-mausbot-handoff.md`. |
| 4 | 2026-12-12 | (PR GĐ4 hoàn thiện) | Hoàn thiện GĐ4: sửa review GĐ4c (log lỗi `PriorOutward` heartbeat, timeout 5s cho `runguard.Record`), chặn chạy lại team-task re-dispatch (`task:<id>:<dispatch_count>` ở `dispatchTaskToAgent`, `team_tasks retry`, `handleTeammateMessage`), DB polling trong `approval.Service.waitOn` cho nhiều replica/CLI, truyền `PayloadRedacted` vào prompt `resume` cho subagent, thẻ duyệt Telegram inline keyboard + Lark interactive card + DM approver qua `ContactStore`/`TenantStore` (kênh khác gửi link `/approvals`), và CLI `goclaw approvals list|approve|deny`. |
| 5 | 2026-12-12 | (PR GĐ5) | Lịch tự động bền vững: bảng `cron_occurrences` (PG 000104 + SQLite v65, `UNIQUE(job_id, scheduled_for)`) tách riêng khỏi `cron_run_logs` để lưu trạng thái `queued\|running\|ran\|failed\|missed\|skipped` + `missed_count`; exactly-once claim (`ON CONFLICT DO NOTHING`); gộp lượt lỡ khi khởi động (`≤12h` chạy bù 1 lượt + rải 15s, cũ hơn gộp thành 1 dòng `missed`); `max_run_duration_seconds` (mặc định 3h); `max_daily_runs` (mặc định 24/24h); `consecutive_errors` + backoff mũ 15m→4h có jitter; `internal/cron/precheck` (`http_json` có `security.Validate` SSRF, `mcp_readonly_tool`, stub `calendar_window`/`new_mail` chờ GĐ6 Composio); trả lời `{"quiet": true}` không gửi kênh; Web UI (5 ngôn ngữ) + CLI `goclaw cron runs`. |
| 6 | 2026-12-12 | (PR GĐ6) | Composio qua MCP (PG 000105 + SQLite v66): tra cứu tài liệu chính thức `docs.composio.dev` (`POST /api/v3.1/tool_router/session`, `POST /api/v3/connected_accounts/link`, header `x-api-key`). `internal/composio` (client, service mã hóa AES-256-GCM khóa API theo tenant, selector `mcp:composio:<toolkit>_<action>` có wildcard + exclude thắng + xử lý prefix `mcp_composio__`, phân loại `read`/`outward` để đi qua GĐ4), cắt kết quả mọi MCP tool ở `8000` ký tự (`mcp.TruncateResult`), hoàn thiện cron precheck `calendar_window` và `new_mail`, HTTP `/v1/composio/*` (không trả khóa thô, không tin `connectedAccountId` từ query callback), và Web UI `ComposioPanel` (5 ngôn ngữ). |
| 7 | 2026-12-12 | (PR GĐ7) | Tự chọn bot trả lời trong nhóm (`chat_rooms`, `chat_room_members`, `room_decisions`; PG 000106 + SQLite v67): `internal/roomrouter` điều phối qua `ClaimDecision` (chỉ 1 instance gọi `ResolveBackgroundProvider`, instance khác poll tối đa 2s), chống vòng lặp bot-bot (`PeerBotLoop`, kể cả khi bỏ trống `botUsername`), fallback về chế độ `fixed` khi timeout/lỗi/JSON hỏng; tích hợp Telegram `handlers.go` (chỉ chạy sau pairing gate và khi không `@mention` trực tiếp bot khác, ghi `GroupHistory` khi im lặng) + cảnh báo `can_read_all_group_messages=false`; HTTP `/v1/rooms*` (lọc warning theo tenant) + job dọn `room_decisions` >30 ngày; Web UI `Phòng nhóm` (5 ngôn ngữ); 50 fixture eval tiếng Việt. |
| 8 | 2026-12-12 | (PR GĐ8) | Quan sát, đánh giá, CLI JSON: `internal/runevents` chuẩn hóa timeline + spans ra NDJSON, `GET /v1/runs/{runID}/events.ndjson` (lọc theo user/admin, sanitize `Content-Disposition`), CLI `goclaw traces export --run <id> --ndjson`, nút "Tải NDJSON" trên Web UI `TraceDetailDialog` (5 ngôn ngữ); `goclaw agent chat --json` (`{reply, run_id, usage, tool_calls, error}`, exit ≠ 0 khi lỗi/cancelled) + golden test; bộ eval bất biến offline `tests/evals/invariants_eval_test.go` + `make test-evals`; tài liệu hướng dẫn vận hành tiếng Việt `docs/guides/mausbot-features-vi.md`. |
