# Hướng dẫn vận hành các tính năng OpenMausBot → GoClaw (GĐ1–GĐ8)

Tài liệu này tóm tắt cách cấu hình và vận hành các tính năng bảo mật, trí nhớ, điều phối, lịch tự động, Composio, định tuyến phòng nhóm và quan sát (observability) đã triển khai qua GĐ1–GĐ8.

---

## GĐ1 — Ẩn bí mật & Ngân sách `MEMORY.md`

- **Ẩn bí mật tự động (`internal/memoryguard`)**: Mọi thao tác ghi tài liệu trí nhớ (`PutDocument`, `EpisodicStore.Create`) tự động che các chuỗi nhạy cảm (API key `sk-...`, bearer token, private key, mật khẩu gán biến) thành `[REDACTED:<loại>]`.
- **Ngân sách `MEMORY.md`**: Khi `MEMORY.md` vượt `memory.max_chars`, các mục cũ nhất/hết hạn được đẩy sang `memory/archive.md` trước khi ghi bản mới.
- **Quét lại dữ liệu cũ bằng CLI**:
  ```bash
  goclaw memory scrub --dry-run   # Kiểm tra trước không ghi đè
  goclaw memory scrub             # Che bí mật trong tài liệu và episodic hiện có
  ```

## GĐ2 — Nhật ký phiên bản trí nhớ & Hoàn tác

- Bảng `memory_revisions` lưu lại bản trước/sau mỗi lần sửa/xóa tài liệu trí nhớ (mặc định giữ 90 ngày qua `memory.revision_retention_days`).
- Trên Web UI: mở trang chi tiết Agent → tab **Memory** → tab **Lịch sử** để xem diff và nhấn **Hoàn tác** (chỉ admin tenant hoặc chủ sở hữu revision).

## GĐ3 — `recall_placement` & Prompt Caching

- Trong cấu hình memory của Agent (`memory_config.recall_placement`), có thể chọn:
  - `system` (mặc định): chèn `<memory_context>` vào system prompt.
  - `user`: gắn `<memory_context>` vào bản sao tin nhắn user hiện tại trước khi gửi provider (không lưu vào history), giữ system prompt + tool schema ổn định giữa các lượt để tăng tỷ lệ hit prompt cache (`cache_read_input_tokens`). (Tự động bỏ qua cho Claude CLI/ACP.)

## GĐ4 — Phân loại Tool, Phê duyệt bền vững & Chống chạy lại

- **Phân loại tác động (`internal/tools`)**: Mỗi tool có mức `read`, `write_local`, `dispatch`, `outward`, hoặc `exec`. Tool ngoài MCP mặc định là `outward` (có thể đánh dấu an toàn trong `tool_hints.read_only_tools`).
- **Chính sách duyệt (`other_config.approval`)**: `full` (mặc định), `edits`, hoặc `ask`.
  - Phiên tương tác: chờ người duyệt tối đa 2 phút.
  - Phiên nền (cron/heartbeat/webhook): lưu yêu cầu vào `approval_requests`, gửi thẻ duyệt kèm nút bấm qua **Telegram** / **Lark** (hoặc DM link `/approvals` cho approver). Sau khi duyệt, hệ thống tự chạy lại lượt tiếp nối với grant dùng một lần.
  - **CLI**:
    ```bash
    goclaw approvals list
    goclaw approvals approve <id>
    goclaw approvals deny <id>
    ```
- **Chống chạy lại `outward` (`run_outward_effects`)**: Webhook async, heartbeat sau restart, và team-task re-dispatch (`task:<id>:<dispatch_count>`) đều kiểm tra sổ cái trước khi chạy lại để không gửi trùng tin nhắn/email ra ngoài.

## GĐ5 — Lịch tự động bền vững (`Cron Hardening`)

- Bảng `cron_occurrences` theo dõi từng lượt chạy theo `(job_id, scheduled_for)` để đảm bảo chỉ 1 worker nhận chạy (`ON CONFLICT DO NOTHING`).
- **Gộp lượt lỡ khi khởi động**: Lịch lỡ ≤ 12 giờ chạy bù 1 lượt (rải 15s giữa các job); cũ hơn 12 giờ gộp thành 1 dòng `missed`.
- **Giới hạn & Backoff**: Hỗ trợ `max_run_duration_seconds` (mặc định 3h), `max_daily_runs` (mặc định 24/24h), backoff mũ `15m → 4h` khi lỗi liên tiếp.
- **Precheck rẻ trước khi gọi LLM**: Hỗ trợ `http_json` (có kiểm tra SSRF), `mcp_readonly_tool`, `calendar_window`, `new_mail`. Nếu agent trả `{"quiet": true}` thì không gửi ra kênh.
- **CLI**: `goclaw cron runs <job-id>`.

## GĐ6 — Composio qua MCP

- Quản trị viên cấu hình khóa API Composio (mã hóa AES-256-GCM theo tenant) và danh sách toolkit cho phép tại mục **MCP → Composio**.
- Người dùng cuối tự nối tài khoản OAuth qua `/v1/composio/connect` (không dùng chung token giữa các user trừ tài khoản shared do admin cấu hình).
- Kết quả mọi MCP tool được cắt an toàn ở `8000` ký tự trước khi đưa vào context LLM.

## GĐ7 — Tự chọn bot trả lời trong nhóm (`Phòng nhóm`)

- Mở mục **Phòng nhóm** trên thanh điều hướng (Admin) để khai báo phòng Telegram (`chat_id`, `topic_id`), chế độ `auto` / `fixed`, `max_responders`, `silent_if_none`, và danh sách bot thành viên kèm mô tả vai trò.
- Khi có tin nhắn nhóm không `@mention` trực tiếp bot nào, `internal/roomrouter` điều phối qua DB (`ClaimDecision`) để chỉ 1 instance gọi model phụ chấm điểm, tránh trả lời trùng và chống vòng lặp bot–bot.
- Nếu Telegram bot chưa tắt Privacy Mode (`can_read_all_group_messages=false`), màn hình **Phòng nhóm** sẽ hiện cảnh báo để admin tắt `/setprivacy -> Disable` trong `@BotFather`.

## GĐ8 — Quan sát, Đánh giá & CLI JSON

- **Xuất NDJSON cho 1 lượt chạy**:
  - HTTP: `GET /v1/runs/{runID}/events.ndjson`
  - CLI: `goclaw traces export --run <run-id> --ndjson`
  - Web UI: nút **Tải NDJSON** trong hộp thoại chi tiết Trace.
- **CLI JSON one-shot**:
  ```bash
  goclaw agent chat -n default -m "Tóm tắt hôm nay" --json
  # Kết quả: {"reply":"...","run_id":"...","usage":{...},"tool_calls":[...]}
  ```
- **Bộ test bất biến offline**: `make test-evals`
