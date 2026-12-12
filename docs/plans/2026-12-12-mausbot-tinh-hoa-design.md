# Thiết kế: Bổ sung "tinh hoa" OpenMausBot vào goclaw

- **Ngày tạo**: 12/12/2026
- **Trạng thái**: Đã duyệt (12/12/2026)
- **Nguồn tham khảo**: https://github.com/milind-soni/OpenMausBot (nhánh `main`; đã đọc README, `DESIGN.md`, `docs/memory.md`, `docs/runtime-contract.md`, `docs/approval-levels.md`, `docs/routine-schedules.md`, `docs/proactive-routines.md`, `docs/decision-model.md`, `docs/team-sharing.md`, `docs/tool-selection.md`, `docs/custom-mcp-servers.md`, `server/workspace.ts`)
- **Kế hoạch triển khai đi kèm**: `docs/plans/2026-12-12-mausbot-tinh-hoa-plan.md`

---

## 1. Mục đích và lý do

goclaw là **trợ lý AI đa kênh cho Công ty CP Cờ vua Dương Sinh**, hỗ trợ nghiệp vụ cho các phòng ban (học vụ, tuyển sinh, kế toán, truyền thông…). Nhiều phòng ban dùng chung một gateway, nên những gì cần nhất là: **an toàn dữ liệu, kiểm soát được thao tác rủi ro, lịch tự động chạy chắc chắn, chi phí AI thấp, và kết nối được các app văn phòng**.

OpenMausBot (TypeScript, ~32k sao) là app chat một-người-dùng trên desktop, nhưng có nhiều cơ chế được thiết kế kỹ mà goclaw chưa có hoặc làm chưa tốt bằng. Mục tiêu: lấy **cơ chế** (không chép code, khác ngôn ngữ và khác mô hình triển khai) và chuyển thành bản phù hợp gateway đa tenant, Go, PostgreSQL + SQLite.

**Thành công nghĩa là:** sau khi xong, admin công ty có thể (a) yên tâm bot không ghi mật khẩu/khóa vào trí nhớ, (b) xem và hoàn tác mọi thay đổi trí nhớ, (c) bắt duyệt trước khi bot gửi tin ra ngoài / sửa file / gọi app bên ngoài, (d) tin rằng lịch tự động không chạy lặp, không treo, không đốt tiền khi không có gì mới, (e) nối Gmail/Sheets/Drive… qua Composio, (f) đặt nhiều bot phòng ban vào một nhóm chat và bot đúng tự trả lời, (g) truy vết và đánh giá chất lượng bot.

## 2. Đối chiếu hiện trạng (đã xác minh trên code)

| # | Năng lực (OpenMausBot) | goclaw hiện tại | Bằng chứng |
|---|---|---|---|
| 1 | Ẩn bí mật trước khi ghi trí nhớ | Chỉ channel memory có redactor; `MEMORY.md`, episodic summary **không** ẩn | `internal/channelmemory/redactor.go:26-74`; `internal/tools/scrub.go:174-201` (`ScrubCredentials`) chưa gọi ở `tools/memory*.go`, `consolidation/*.go` |
| 2 | Giới hạn trí nhớ khi ghi + chuyển lưu trữ | Cắt giữa khi đọc (giữ 70% đầu + 20% cuối), không lưu trữ | `internal/bootstrap/truncate.go:10-14,78-95` |
| 3 | Nhật ký thay đổi trí nhớ + hoàn tác | Không có | `internal/tools/memory_interceptor.go` ghi đè trực tiếp |
| 4 | Chèn phần "nhớ lại" vào tin nhắn người dùng để giữ cache prompt | Chèn vào **cuối system prompt**, đổi mỗi lượt | `internal/pipeline/context_stage.go:168-181` |
| 5 | Duyệt thao tác rủi ro theo mức | Chỉ cho lệnh shell (`exec`) | `internal/tools/exec_approval.go:12-100`; event `exec.approval.*` trong `pkg/protocol/events.go` |
| 6 | Lịch: sổ lượt chạy, giới hạn thời gian, gộp lượt bị lỡ, kiểm tra bằng code trước khi gọi AI, giới hạn số lượt AI/ngày | Đã chống chạy chồng (`claimDueJob` đặt `next_run_at=NULL`), reset job kẹt khi khởi động; **chưa** có giới hạn thời gian, gộp lượt lỡ, pre-check, trần lượt | `internal/store/pg/cron_scheduler.go:69-80,192,352-356`; `internal/store/pg/cron_exec.go:41-47` |
| 7 | Composio (500+ app qua OAuth) | Chưa có; nhưng đã có MCP client hỗ trợ OAuth, tool search BM25 | `internal/mcp/manager_connect.go`, `internal/mcp/mcp_tool_search.go` |
| 8 | Tự chọn bot trả lời trong nhóm khi không ai được @ | Chưa có; mỗi nhóm/topic gắn cứng một agent | `internal/channels/telegram/agent_binding.go:20-57` |
| 9 | Luồng sự kiện chuẩn hoá theo lượt chạy + bộ đánh giá (evals) | Có tracing LLM + run timeline; chưa có xuất NDJSON chuẩn hoá, chưa có evals | `internal/tracing/`, `internal/mcp/crud_run_timeline.go` |
| 10 | CLI headless trả JSON | `agent chat` một lượt nhưng **không** có `--json` | `cmd/agent_chat.go:24-39` |

goclaw **đã có và không cần học thêm**: model phụ cho việc nền (`internal/providerresolve/background_provider.go`), webhook vào (`internal/http/webhooks_*.go`), nén ngữ cảnh (`internal/pipeline/prune_stage.go`), xuất/nhập agent dạng tar với cron nhập vào ở trạng thái tắt (`internal/http/agents_export_archive.go`, `agents_import_sections.go:155,177`), truy xuất trí nhớ vector + KG (mạnh hơn OpenMausBot vốn chỉ khớp từ khóa).

## 3. Mục tiêu / Không làm / Điều cấm

**Mục tiêu (8 giai đoạn, mỗi giai đoạn 1 PR độc lập vào `dev`):**

1. **Trí nhớ an toàn:** ẩn bí mật trên mọi đường ghi trí nhớ; giới hạn dung lượng `MEMORY.md` lúc ghi, phần tràn chuyển sang lưu trữ thay vì bị cắt mất.
2. **Nhật ký trí nhớ + hoàn tác** (và việc dọn trí nhớ hằng đêm).
3. **Ổn định cache prompt:** chuyển khối "Memory Context" khỏi system prompt.
4. **Cơ chế duyệt tổng quát:** mở rộng từ shell sang sửa file, gửi tin ra ngoài, tool MCP/Composio có tác dụng phụ.
5. **Lịch tự động bền vững:** sổ lượt chạy, giới hạn thời gian, gộp lượt lỡ, kiểm tra trước bằng code, trần lượt AI + lùi thời gian khi lỗi.
6. **Composio** qua MCP, khóa theo tenant, kết nối OAuth theo người dùng.
7. **Tự chọn bot trả lời trong nhóm chat** bằng model nhỏ, có ngưỡng, lỗi thì rơi về hành vi cũ.
8. **Quan sát & đánh giá:** xuất luồng sự kiện theo lượt (NDJSON), bộ eval, `goclaw agent chat --json`.

**Không làm (đợt này):**
- **Điều khiển máy tính** (computer use) — chủ dự án quyết định **làm sau**. Ghi lại phương án ở mục 8.
- Giao diện desktop Electron, app điện thoại, relay — goclaw đã có web UI và desktop Wails riêng.
- Viết lại lõi agent loop / runtime theo hợp đồng "Assignment" của OpenMausBot (quá rủi ro, lợi ích không tương xứng).
- Thay hệ truy xuất trí nhớ vector + KG bằng khớp từ khóa của OpenMausBot.
- File mẫu team dạng một file Markdown (goclaw đã có export/import tar; chỉ cân nhắc sau).

**Điều cấm (làm xong mà dính những điều này thì coi như hỏng):**
- Rò dữ liệu giữa tenant (mọi bảng mới có `tenant_id`, mọi truy vấn có `WHERE tenant_id = $N`).
- Bản desktop SQLite crash khi khởi động vì thiếu migration (luôn cập nhật **cả** PG lẫn SQLite).
- Hành vi mặc định thay đổi âm thầm với tenant đang chạy: mọi cơ chế mới **tắt sẵn hoặc giữ nguyên hành vi cũ** khi chưa cấu hình, trừ phần ẩn bí mật (bật luôn vì là sửa lỗi an toàn).
- Coi chữ "đã duyệt" trong nội dung do bot khác / webhook / app gửi tới là lệnh duyệt.
- Một lượt chạy đã gửi tin / đăng bài / gọi app ra ngoài bị chạy lại tự động sau khi bị ngắt.
- Tăng mạnh xung đột khi đồng bộ upstream (`nextlevelbuilder/goclaw`): ưu tiên file mới, hook điểm vào nhỏ, tránh sửa lan rộng file lõi.

## 4. Ràng buộc

- Tuân thủ toàn bộ `CLAUDE.md` của repo: dual-DB migrations, i18n **5 ngôn ngữ thực có trong repo** (en/vi/zh/ru/ko — CLAUDE.md ghi 3 nhưng đã lỗi thời) cả backend lẫn `ui/web`, tenant-scope guards (`requireTenantAdmin` / `requireMasterScope`), SQL tham số hóa, quy tắc mobile UI, Cross-Surface Parity (ghi rõ `Surface parity: <surface> N/A because ...`).
- Edition Lite (desktop): tính năng nào không hợp Lite thì gate bằng `edition.Current()`; ít nhất phải biên dịch được với `-tags sqliteonly`.
- Không viết load/benchmark test.
- Fork phải còn đồng bộ được với upstream.

## 5. Các cách đã cân nhắc

| Cách | Nội dung | Đánh đổi |
|---|---|---|
| A. Gọn | Chỉ các giai đoạn 1–5 | Rủi ro thấp, nhưng thiếu tự chọn bot trong nhóm, evals, Composio |
| **B. A + mở rộng (ĐÃ CHỌN)** | Cả 8 giai đoạn, cộng Composio theo yêu cầu bổ sung | Dài gần gấp đôi; giai đoạn 7 chỉ có ích khi đặt nhiều bot trong một nhóm |
| C. Viết lại runtime | Port hợp đồng Assignment, bất biến runtime | Rủi ro cao vào lõi, xung đột upstream lớn — loại |

Chủ dự án chọn **B**, thêm **Composio**, và để **điều khiển máy tính làm sau**.

## 6. Thiết kế từng giai đoạn

> Ghi chú: phần ghi "(quyết định của người viết)" là đề xuất của người lập kế hoạch, builder được điều chỉnh nếu code thực tế cho thấy cách tốt hơn — nhưng phải giữ đúng hành vi mô tả.

### GĐ1 — Trí nhớ an toàn (ẩn bí mật + giới hạn khi ghi)
- **Phạm vi "bí mật" (chủ dự án chốt):** **chỉ thông tin đăng nhập** — mật khẩu, API key, token, private key, chuỗi kết nối có mật khẩu. **Không** ẩn SĐT, email, tên phụ huynh/học viên, CCCD, số tài khoản (nghiệp vụ tuyển sinh/học vụ/kế toán cần nhớ).
- **Dữ liệu cũ:** chỉ áp dụng cho lần ghi mới; thêm lệnh một lần `goclaw memory scrub --tenant <id> [--dry-run]` để quét dữ liệu đã có, admin tự chạy. (quyết định của người viết)
- **Ẩn bí mật:** gom một hàm chung (tái dùng `channelmemory` redactor và/hoặc `tools.ScrubCredentials`, không viết bộ regex thứ ba) và gọi ở **mọi** đường ghi: `memory_interceptor` (ghi `MEMORY.md`, `memory/*.md`), episodic summary (`consolidation/episodic_worker.go`), dreaming, KG extraction nếu có lưu văn bản thô. Log `slog.Warn("security.memory_redacted", count, type)` — không log giá trị.
- **Giới hạn khi ghi (học `makeRoom` của OpenMausBot):** khi một lần ghi khiến `MEMORY.md` vượt ngân sách, chuyển mục cũ sang `memory/archive.md` **trước khi** ghi file chính. Thứ tự đẩy ra: mục đã bị gạch/thay thế → mục hết hạn → mục cũ nhất. Mục vừa ghi không bao giờ bị đẩy. Ngân sách mặc định khớp hằng số đang dùng khi đọc (20.000 ký tự/file) để hành vi đọc không đổi.
- **Quy ước "thay thế, không xóa":** mục bị đính chính được đánh dấu (ví dụ `~~…~~ (superseded YYYY-MM-DD)`) thay vì xóa, để lịch sử còn thấy. (quyết định của người viết: định dạng cụ thể)
- `archive.md` không tự nạp vào prompt; vẫn tìm được qua `memory_search`.
- Cắt-giữa trong `truncate.go` vẫn giữ làm lưới an toàn cho file do người dùng tự sửa quá dài.

### GĐ2 — Nhật ký trí nhớ + hoàn tác + dọn hằng đêm
- **Bảng mới** `memory_revisions` (PG + SQLite): `id, tenant_id, agent_id, user_id (nullable), path, op (create|update|delete|archive|undo), before_hash, after_hash, before_content, after_content (đã ẩn bí mật), actor (agent|user|system|consolidation), actor_ref, run_id, created_at`. Index `(tenant_id, agent_id, path, created_at DESC)`.
- Ghi revision trong **cùng transaction** với lần ghi tài liệu trí nhớ. Agent **không** có tool đọc/sửa bảng này (nhật ký nằm ngoài tầm tay bot, như OpenMausBot để journal ngoài workspace).
- **Hoàn tác:** API/WS `memory.revisions.list`, `memory.revisions.undo` (tạo revision mới op=`undo`, không xóa lịch sử). Gate bằng `requireTenantAdmin`; user thường chỉ xem/hoàn tác trí nhớ per-user của chính mình. (quyết định của người viết)
- **Web UI:** tab "Lịch sử" trong trang trí nhớ agent: danh sách thay đổi, diff, nút hoàn tác. i18n 3 ngôn ngữ.
- **Phạm vi hoàn tác:** chỉ tài liệu trí nhớ (`MEMORY.md`, `memory/*.md`, `archive.md`) và context file per-user (USER.md). Sau hoàn tác, chạy lại đường lập chỉ mục (chunk + vector) như một lần ghi bình thường. Facts KG đã trích từ bản bị hoàn tác **không** bị xóa theo dây chuyền — ghi rõ giới hạn này trên UI. (quyết định của người viết)
- **Giữ lại:** mặc định 90 ngày, cấu hình được theo tenant; job dọn chạy cùng lịch prune hiện có.
- **Dọn trí nhớ hằng đêm (tùy chọn, mặc định tắt):** job theo múi giờ tenant (mặc định 03:00) dùng **model phụ** (`background_provider`) gộp trùng, gạch mục lỗi thời, đẩy mục cũ sang archive — mọi thay đổi đi qua đường ghi có nhật ký nên hoàn tác được.

### GĐ3 — Ổn định cache prompt
- Chuyển khối "## Memory Context" khỏi system prompt (`context_stage.go:172-181`) sang **đầu tin nhắn người dùng hiện tại** (bọc trong thẻ rõ ràng, ví dụ `<memory_context>…</memory_context>`), để phần system prompt + tool schemas giữ nguyên giữa các lượt và trúng cache.
- Bộ nhớ lịch sử: khối này **chỉ gắn vào lượt hiện tại**, không lưu vào session history (tránh phình lịch sử và lặp lại ngữ cảnh cũ). Cần xác minh `final_request_guard.go:261-276` vẫn cắt được khối này khi thiếu ngân sách.
- Cờ cấu hình `memory.recall_placement: "system" | "user"`; **mặc định giữ "system"** trong PR đầu, đo tỉ lệ cache-hit qua tracing (cache read tokens), rồi mới đổi mặc định trong PR riêng khi có số liệu. (quyết định của người viết)
- Kiểm với các provider: Anthropic (cache_control), OpenAI-compat (prefix caching tự động). Claude CLI/ACP **bỏ qua** cờ này và giữ hành vi hiện tại (provider tự quản lý prompt). (quyết định của người viết)

### GĐ4 — Cơ chế duyệt tổng quát
- Tổng quát `ExecApprovalManager` thành **bộ duyệt theo tool** (giữ tương thích ngược API/event `exec.approval.*` hiện có, thêm `tool.approval.*` hoặc mở rộng payload — builder chọn, miễn web UI cũ không gãy).
- **Phân loại tool** (khai báo trên tool, không đoán từ tên): `read` | `write_local` (sửa file workspace, trí nhớ) | `outward` (gửi tin kênh, email, webhook ra, gọi app ngoài — gồm tool MCP/Composio có tác dụng phụ) | `exec`.
- **Mức duyệt theo agent** (học Ask / Auto-accept edits / Full của OpenMausBot): `ask` (mọi write/outward/exec đều hỏi), `edits` (tự cho write_local, hỏi outward/exec), `full` (không hỏi, hành vi như hiện nay). **Mặc định = `full`** để tenant đang chạy không đổi hành vi.
- Việc giao cho agent con (delegate/subagent) **kế thừa** mức của lượt cha, không vượt mức cha.
- **Chống giả mạo duyệt:** chỉ thao tác của người dùng thật qua UI/kênh (nút duyệt, lệnh có xác thực) mới là duyệt; văn bản "approved" trong tin nhắn bot khác / webhook / kết quả tool chỉ là dữ liệu.
- **Không chạy lại thao tác ra ngoài:** nếu một lượt đã thực hiện tool `outward` rồi bị ngắt (restart, timeout), không tự chạy lại lượt đó; đánh dấu `interrupted` và báo người dùng. **Áp dụng cho mọi agent kể cả mức `full`, ngay từ PR này** (đây là sửa lỗi an toàn, không phải tính năng tuỳ chọn) — vì vậy việc phân loại tool phải hoàn tất cho mọi tool built-in, không phụ thuộc mức duyệt. Builder phải liệt kê mọi đường có thể chạy lại một lượt hôm nay (cron retry, webhook retry, resume session, retry provider sau khi tool đã chạy…) và chặn từng đường. (quyết định của người viết)
- **Ai được duyệt (chủ dự án chốt):** **admin tenant** và **người phụ trách** được khai báo theo agent (danh sách `approvers` — ví dụ trưởng phòng học vụ cho agent học vụ). Người nhắn tin bình thường **không** tự duyệt được thao tác `outward`/`exec` ở mức `ask`/`edits`; họ thấy trạng thái "đang chờ duyệt".
- **Khi không có ai trực (chủ dự án chốt):** lượt chạy tự động (cron, webhook, heartbeat, việc giao cho agent con) gặp thao tác cần duyệt thì **tạm dừng và lưu lại**, gửi thông báo tới người duyệt (web UI + kênh của họ nếu có), **chờ tối đa 24 giờ** (cấu hình được) rồi tự huỷ. Khi được duyệt, thao tác được thực hiện và lượt chạy được tiếp tục (ví dụ: chạy tiếp trong cùng session với kết quả tool đã có).
- **Hệ quả kỹ thuật:** `ExecApprovalManager` hiện giữ yêu cầu trong bộ nhớ và chặn tối đa 2 phút — không đủ. Cần **bảng lưu yêu cầu duyệt** (PG + SQLite, có `tenant_id`, trạng thái `pending|approved|denied|expired`, payload tool đã ẩn bí mật, run/session tham chiếu, hạn) và cơ chế **tiếp tục lượt chạy** sau duyệt, sống qua restart. Với lượt chat có người đang chờ, vẫn có thể chặn đồng bộ trong thời gian ngắn rồi chuyển sang chờ bất đồng bộ.
- **Thẻ duyệt trên kênh:** web UI có sẵn; thêm thẻ duyệt có nút ở Telegram (inline keyboard) và Lark/Feishu (interactive card) nếu kênh hỗ trợ — nút chỉ có hiệu lực khi người bấm nằm trong danh sách người duyệt (đối chiếu danh tính người bấm, không tin nội dung tin). Kênh không hỗ trợ nút → link sang web UI.
- "Luôn cho phép" chỉ cấp cho cặp (agent, tool, cấu hình server MCP); đổi cấu hình server thì mất quyền đã cấp.

### GĐ5 — Lịch tự động bền vững
- **Sổ lượt chạy:** bảng `cron_occurrences` (PG + SQLite) khóa duy nhất `(job_id, scheduled_for)`; trạng thái `queued|running|ran|failed|missed|skipped`. Mỗi lượt theo lịch chỉ bắt đầu **một lần** kể cả khi restart/đổi giờ. Tận dụng `CronRunLogEntry` hiện có nếu phù hợp (`internal/cron/types.go:82`) thay vì tạo bảng trùng — builder xác minh.
- **Giới hạn thời gian chạy** theo job (mặc định 3 giờ, cấu hình được); quá hạn → hủy, ghi `failed(timeout)`.
- **Gộp lượt bị lỡ:** sau thời gian server tắt, chỉ chạy bù lượt mới nhất nếu trễ ≤ 12 giờ; các lượt cũ hơn gộp thành **một** dòng `missed` kèm số đếm. Khi khởi động, các job đến hạn được rải ra (không bắn cùng lúc).
- **Dạng pre-check:** tập **kiểu kiểm tra dựng sẵn** chọn trên UI (mail mới, sự kiện lịch trong N giờ, HTTP GET trả bản ghi mới theo JSONPath, truy vấn tool MCP/Composio chỉ đọc) — không cho admin viết script tự do. Trần lượt AI: theo job (mặc định 24/ngày) + trần tổng theo tenant tuỳ chọn để kiểm soát chi phí. (quyết định của người viết)
- **Kiểm tra trước bằng code (pre-check):** job có thể khai báo `precheck` (ví dụ: có mail mới / có sự kiện lịch trong 36 giờ tới / có bản ghi mới qua tool Composio hoặc truy vấn HTTP). Không có gì mới → `skipped`, **không gọi AI**. Con trỏ (cursor) chỉ tiến khi lượt AI xử lý thành công; đọc lỗi không được coi là "không có gì mới".
- **Trả lời "im lặng" có cấu trúc:** job theo dõi có thể kết thúc bằng `{"quiet": true}` → không gửi tin ra kênh.
- **Trần lượt AI + lùi thời gian:** mặc định tối đa 24 lượt AI / job / 24 giờ; lỗi liên tiếp → chờ 15 phút, nhân đôi tới 4 giờ, có jitter.
- Web UI: cột trạng thái lượt chạy, dòng "bị lỡ N lần", cấu hình giới hạn.

### GĐ6 — Composio
- **Cách tích hợp:** Composio như một **MCP server** dùng hạ tầng `internal/mcp` sẵn có (không viết SDK riêng cho từng app). Builder phải xác minh endpoint và cơ chế xác thực MCP hiện hành của Composio bằng tài liệu chính thức trước khi viết (quy tắc #7 trong CLAUDE.md).
- **Khóa API:** theo tenant, lưu mã hóa (AES-256-GCM như `llm_providers`), nhập qua UI admin tenant; không bao giờ trả lại giá trị khóa.
- **Tài khoản kết nối:** mỗi người dùng (nhân viên) tự kết nối Gmail/Sheets/Drive… qua luồng OAuth của Composio; tool chạy dưới danh tính người đang chat (`store.WithUserID(ctx)`) — không dùng chung tài khoản của người khác. Tài khoản dùng chung cấp phòng ban: cho phép admin tạo và gán cho agent. (quyết định của người viết)
- **Kết nối từ kênh chat:** khi tool cần tài khoản chưa kết nối, bot gửi **link OAuth ngay trong chat** (link dùng một lần, có hạn); nhân viên chỉ dùng Telegram/Zalo vẫn kết nối được, không bắt buộc đăng nhập web UI. Danh tính Composio gắn với user ID của goclaw; nếu goclaw đã có cơ chế gộp danh tính đa kênh (contacts/pairing) thì dùng lại để một lần kết nối dùng được ở mọi kênh — builder xác minh; nếu chưa có thì gắn theo từng danh tính kênh và **không** xây hệ gộp danh tính trong đợt này. (quyết định của người viết)
- **Chọn tool:** danh sách cho phép theo agent dạng `mcp:composio:<toolkit>_<action>`, có wildcard; loại trừ thắng cho phép; tên không tồn tại thì không chọn gì (không rơi về "tất cả").
- **Giới hạn kết quả:** cắt kết quả tool MCP theo ngân sách ký tự (mặc định 8.000, cấu hình được) — áp dụng cho mọi MCP, không chỉ Composio. Server > 40 tool → dùng tool search BM25 sẵn có.
- **Phân loại duyệt:** tool Composio mặc định `outward` trừ khi được đánh dấu chỉ đọc → tự đi qua GĐ4. Vì vậy **GĐ6 làm sau GĐ4**.
- Edition Lite: cho phép nếu MCP có trong Lite; nếu không → gate.

### GĐ7 — Tự chọn bot trả lời trong nhóm chat
- **Mô hình (chủ dự án chốt): nhiều tài khoản bot riêng** — mỗi phòng ban một bot riêng (ví dụ `@HocVuBot`, `@KeToanBot`), tức mỗi bot là **một channel instance riêng** trong goclaw, cùng ở trong một nhóm. Mỗi instance đều nhận cùng một tin nhắn → cần **phối hợp giữa các instance**:
  - **Nhóm phối hợp ("phòng"):** cấu hình cấp tenant liệt kê các channel instance cùng ở một nhóm chat (theo platform + chat_id), kèm agent dự phòng. Chỉ instance thuộc cùng tenant mới phối hợp với nhau.
  - **Khóa quyết định một lần mỗi tin:** khóa `(tenant_id, platform, chat_id, message_id)` — Telegram dùng chung `message_id` trong một chat; kênh không có ID chung thì dùng hash `(sender, nội dung, khung thời gian ngắn)`. Instance đầu tiên giành được khóa (insert-on-conflict trong DB; SQLite thì khóa trong tiến trình) gọi bộ chọn **một lần** và lưu quyết định; các instance khác đọc quyết định (chờ ngắn, ví dụ ≤ 2 giây) rồi trả lời hoặc im lặng.
  - **Chống vòng lặp:** bot không phản ứng với tin do bot khác trong phòng gửi, trừ khi tin đó @ trực tiếp bot.
  - **Yêu cầu vận hành:** Telegram phải tắt privacy mode cho mọi bot trong phòng (ghi vào tài liệu hướng dẫn + cảnh báo trên UI khi phát hiện bot không nhận được tin không @).
- **Cấu hình theo nhóm/topic:** chế độ `fixed` (như hiện tại, mặc định) | `auto` với danh sách agent ứng viên + agent trả lời dự phòng.
- **Khi có @ hoặc trả lời vào tin của một bot** → bot đó trả lời, không gọi bộ chọn.
- **Khi không @ và chế độ `auto`:** gọi model phụ (`background_provider` hoặc model riêng cấu hình) với mô tả ngắn từng agent + tin nhắn; nhận xác suất cho từng agent. Agent có xác suất ≥ 0.6 trả lời; nếu nhiều agent ≥ 0.6 → trả lời lần lượt (giới hạn tối đa, ví dụ 2); nếu không ai đạt → agent dự phòng hoặc im lặng (cấu hình).
- **Lỗi thì rơi về hành vi cũ:** timeout (mặc định 1.500 ms), lỗi, câu trả lời sai định dạng → như chế độ `fixed`.
- **Nhật ký quyết định** không chứa nội dung tin nhắn (chỉ hash, agent được chọn, xác suất, độ trễ).
- **Eval:** bộ ~50 tin nhắn mẫu tiếng Việt có nhãn theo các phòng ban của Dương Sinh, chạy offline khi bật biến môi trường.
- Làm trước cho Telegram (đã có `agent_binding`), sau đó các kênh khác theo cùng giao diện chung trong `internal/channels`. Builder xác minh kênh nào thực sự có nhiều agent cùng nhóm.

### GĐ8 — Quan sát & đánh giá
- **Luồng sự kiện chuẩn hóa:** định nghĩa một kiểu sự kiện chung theo lượt chạy (`run.start`, `llm.request`, `llm.response`, `tool.call`, `tool.result`, `approval.*`, `run.end`, kèm `tenant_id, agent_id, session_key, run_id, ts`), dựng từ tracing + run timeline sẵn có. Xuất NDJSON qua API/CLI (`goclaw traces export --run <id> --ndjson`). Không lưu thêm bản sao dữ liệu nếu có thể dựng lại từ tracing. (quyết định của người viết)
- **Bộ eval:** thư mục `tests/evals/` với kịch bản dùng provider giả (fake provider) kiểm các bất biến: lượt bị ngắt sau `outward` không chạy lại; duyệt không bị giả mạo; trí nhớ đã ẩn bí mật; cron không chạy hai lần. Kịch bản gọi model thật chỉ chạy khi đặt biến môi trường.
- **CLI:** `goclaw agent chat -m "..." --json` trả `{ "reply", "run_id", "usage", "tool_calls", "error" }`, mã thoát khác 0 khi lỗi.

## 7. Thứ tự và phụ thuộc

```
GĐ1 → GĐ2 (dùng chung đường ghi trí nhớ)
GĐ3 (độc lập)
GĐ4 → GĐ6 (Composio cần phân loại outward)
GĐ5 (độc lập; pre-check dùng Composio thì cần GĐ6 — phần đó làm sau GĐ6)
GĐ7 (độc lập)
GĐ8 (cuối cùng; eval kiểm các bất biến của GĐ1/2/4/5)
```
Thứ tự đề xuất: GĐ1 → GĐ2 → GĐ3 → GĐ4 → GĐ5 → GĐ6 → GĐ7 → GĐ8. Mỗi GĐ: PR riêng vào `dev`, chỉ bắt đầu khi GĐ trước đã merge + test xanh.

## 8. Để làm sau: Điều khiển máy tính

Đã cân nhắc 3 phương án, chủ dự án quyết định hoãn:
1. **Máy ảo Linux trên VPS** — container có màn hình ảo (Xvfb + noVNC) dựng trên `internal/sandbox`, bot thao tác, nhân viên xem qua web. An toàn, cách ly tenant; không chạm phần mềm trên máy Windows.
2. **Máy Windows của nhân viên** — agent nhỏ cài trên máy, ghép cặp, mọi thao tác qua GĐ4. Dùng được phần mềm nội bộ; rủi ro bảo mật cao hơn.
3. Cả hai (1 trước, 2 sau).
GĐ4 (duyệt) là điều kiện tiên quyết cho cả ba.

## 9. Để lại cho người triển khai

- Tên bảng/cột/endpoint cụ thể, miễn đúng quy ước repo và giữ hành vi mô tả.
- Cách chia file, cách viết test (unit + integration; không benchmark).
- Định dạng đánh dấu "superseded" trong `MEMORY.md`.
- Có tái dùng `CronRunLogEntry` cho sổ lượt chạy hay không.
- Kênh nào hỗ trợ thẻ duyệt có nút ở GĐ4 và tự chọn bot ở GĐ7 ngoài Telegram.
