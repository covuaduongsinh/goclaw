# Bàn giao: kế hoạch "Tinh hoa OpenMausBot → goclaw"

Cập nhật: 2026-12-12. Nguồn sự thật: `2026-12-12-mausbot-tinh-hoa-design.md` (mục "chủ dự án chốt" bất biến) và `2026-12-12-mausbot-tinh-hoa-plan.md` (bảng "Nhật ký triển khai" ở cuối).

## Quy ước làm việc (giữ nguyên)
- Mỗi giai đoạn một nhánh `feat/mausbot-gdN-<slug>` từ `dev` mới nhất, một PR vào `dev` (`gh pr create --repo covuaduongsinh/goclaw`, không có `--repo` sẽ trỏ nhầm upstream).
- TDD, không viết benchmark/load test. Logic mới ở file/package mới, chỉ móc nhỏ vào file lõi.
- Đổi schema phải làm CẢ HAI: PG (`migrations/` + `RequiredSchemaVersion` trong `internal/upgrade/version.go`) và SQLite (`schema.sql` + map `migrations` trong `schema.go` + `SchemaVersion`). Hiện: PG 103, SQLite 64.
- i18n đủ 5 ngôn ngữ (en, vi, zh, ru, ko) cho backend (`internal/i18n`) và web (`ui/web/src/i18n/locales`); thêm key TRƯỚC handler.
- Cơ chế mới mặc định tắt/giữ hành vi cũ (trừ ẩn bí mật và chặn chạy lại outward).
- Sau mỗi giai đoạn: `go build ./...`, `go build -tags sqliteonly ./...`, `go vet`, test các package liên quan, `cd ui/web && pnpm build` nếu đụng UI, rồi review độc lập (agent `oh-my-claudecode:code-reviewer`) và sửa lỗi thật. PR ghi "Surface parity" (Gateway/API/Web UI/CLI). Cập nhật bảng nhật ký. Merge khi check `go` và `web` xanh (`claude-review` luôn lỗi, bỏ qua) — chủ dự án đã cho phép tự merge.
- Trả lời người dùng bằng tiếng Việt; commit tiếng Anh Conventional Commits, kết bằng `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`; thân PR kết bằng `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- Lỗi test có sẵn trên Windows, KHÔNG phải của mình: agent media/path, tools sandbox mount, store skill_paths, sqlitestore skills, cmd (shell deny/subagent path), vet `tests/integration/git_adapter_ssh_test.go`.

## Đã merge
GĐ1 #4, GĐ2 #5, GĐ3 #6, GĐ4a #7 (phân loại tool + `runguard`), GĐ4b-1 #8 (duyệt lưu bền).
GĐ4c (sổ cái `run_outward_effects`): xem PR mới nhất trên nhánh `feat/mausbot-gd4c-run-ledger` — chưa qua review độc lập, nên đọc diff kỹ trước khi tin.

## Việc còn lại, theo thứ tự đề xuất
1. **Hoàn thiện GĐ4 (an toàn, làm trước):**
   - Chặn chạy lại cho team-task re-dispatch: `internal/tools/team_tool_dispatch.go` (`dispatchTaskToAgent`, vòng recover, `team_tasks retry`). Dùng `runguard.NewDurableTracker` với logical id `task:<id>:<dispatch_count>` ở chỗ consumer chạy lượt thành viên (`cmd/gateway_consumer_teammate*.go`); trước khi re-dispatch, đọc `PriorOutward`.
   - Thẻ duyệt kênh: Telegram inline keyboard (callback phải đối chiếu người bấm với `approvers`/admin, qua `approval.Service.Decide`), Lark interactive card; kênh khác gửi link web UI. DM cho approver (cần ánh xạ user ID → chat).
   - CLI `goclaw approvals list|approve|deny`.
   - Resume cho tool call của subagent (hiện hash không khớp vì lời gọi nằm trong lịch sử subagent, không phải cha); chạy nhiều replica (waiter đang trong-process: cần poll DB hoặc broadcast).
   - Lite edition: kiểm chỉ admin duy nhất là người duyệt, build `sqliteonly` chạy được (đã build OK nhưng chưa thử chạy).
   - `exec` có credential (gh, git push) chưa bị coi là outward — hạn chế đã chấp nhận theo thiết kế, cân nhắc hỏi chủ dự án.
2. **GĐ5 — Lịch tự động bền vững** (plan mục GĐ5; PG 104, SQLite 65 sau khi dịch số): đọc `internal/cron/types.go`, `internal/store/cron_store.go` (`CronRunLogEntry`), `cmd/gateway_cron.go`. Quyết định thêm cột vào run log hay bảng `cron_occurrences`, ghi lý do vào PR. Pre-check Composio để sau GĐ6.
3. **GĐ6 — Composio:** BẮT BUỘC tra tài liệu chính thức và trích URL trong PR (`docs-seeker`/web-fetch).
4. **GĐ7 — chọn bot trả lời trong nhóm nhiều bot; GĐ8 — quan sát, eval, CLI JSON.**
5. Việc hoãn: dọn memory ban đêm và retention theo tenant (GĐ2); mặc định `recall_placement` toàn cục/tenant (GĐ3); form UI desktop cho các trường mới.
- Không làm "Điều khiển máy tính".

## Lệnh khởi động phiên mới (dán nguyên văn)
```
Bạn đang làm việc trong repo goclaw (D:\code\goclaw). Đọc docs/plans/2026-12-12-mausbot-handoff.md rồi tiếp tục triển khai kế hoạch "Tinh hoa OpenMausBot → goclaw" đúng thứ tự mục "Việc còn lại": trước hết hoàn thiện GĐ4 (team-task re-dispatch, thẻ duyệt Telegram/Lark, CLI approvals), sau đó GĐ5 → GĐ8. Tuân thủ mọi quy ước trong file bàn giao và trong design/plan. Chủ dự án đã cho phép tự merge PR khi check `go` và `web` xanh rồi làm tiếp giai đoạn sau. Nếu gặp câu hỏi nghiệp vụ mà thiết kế không trả lời, dùng AskUserQuestion; việc kỹ thuật thì tự quyết và ghi vào PR. Bắt đầu bằng `git checkout dev && git pull` và kiểm tra `git status`.
```
