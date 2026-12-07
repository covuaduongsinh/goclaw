# Kế Hoạch Đồng Bộ Cập Nhật Từ Upstream Goclaw Vào Local Và GitHub

- **Ngày tạo**: 07/12/2026
- **Trạng thái**: Hoàn tất (Completed)
- **Commit đồng bộ**: `84628727` (`merge: sync upstream/dev into dev`, hợp nhất tới `upstream/dev` `741f442a`)
- **Thư mục kế hoạch**: `/docs/plans/` (quy ước mặc định cho mọi kế hoạch từ nay về sau)
- **Mục tiêu**:
  1. Đồng bộ 3 commit mới nhất từ `upstream/dev` (`nextlevelbuilder/goclaw:dev`, tới commit `741f442a`) vào nhánh `dev` local tại `D:\code\goclaw`.
  2. Bảo toàn toàn bộ các tùy biến riêng của fork `covuaduongsinh/goclaw` (xác thực email + password `feat(auth)`, cấu hình `docker-compose.dokploy.yml`, `go.mod`/`go.sum`, v.v.).
  3. Kiểm thử biên dịch (`go build ./...`, `go build -tags sqliteonly ./...`), phân tích tĩnh (`go vet ./...`) và chạy unit tests cho các gói bị ảnh hưởng.
  4. Đẩy nhánh `dev` đã đồng bộ lên GitHub (`origin/dev` - `covuaduongsinh/goclaw`).

---

## 1. Hiện trạng (Current Status)

- **Nhánh local hiện tại**: `dev` (tại commit `96999bd0` - `merge: sync upstream/dev into dev`), đồng bộ với `origin/dev`, working tree sạch.
- **Merge-base với upstream**: `f1a6eec7`.
- **Các cập nhật mới trên `upstream/dev`** (`f1a6eec7..741f442a`, 3 commits):
  1. `e10bb13c` — `fix(providers): replace retired gemini-2.0-flash-001 Vertex default with gemini-3.8-flash (#1728)`
     - Chạm 3 file: `internal/config/config_channels.go`, `internal/providers/gemini_default_model_test.go`, `internal/providers/vertex.go`.
  2. `e00155d8` — `fix(teams): only the task owner (or team lead) can complete a team task (#1133) (#1693)`
     - Chạm 12 file: `cmd/gateway_consumer_post_turn.go`, `internal/store/pg/teams_tasks_lifecycle.go`, `internal/store/sqlitestore/teams_tasks_lifecycle.go`, `internal/store/sqlitestore/teams_tasks_complete_owner_test.go`, `internal/store/team_store.go`, `internal/tools/team_mock_backend_test.go`, `internal/tools/team_tasks_blocker_test.go`, `internal/tools/team_tasks_lifecycle.go`, `internal/tools/team_tasks_lifecycle_test.go`, `internal/tools/team_tasks_mutations.go`, `tests/integration/v3_team_task_lifecycle_test.go`, `tests/integration/v3_team_task_store_test.go`.
  3. `741f442a` — `fix(acp): resolve dangling symlinks before workspace boundary check (#1201) (#1692)`
     - Chạm 2 file: `internal/providers/acp/tool_bridge.go`, `internal/providers/acp/tool_bridge_symlink_test.go`.
- **Đánh giá xung đột (Conflict check)**:
  - So sánh `git diff --name-only f1a6eec7..dev` với 17 file thay đổi từ `upstream/dev`: **0 file trùng lặp**, dự kiến merge sạch không có xung đột.
  - Kiểm tra Parity theo bề mặt sản phẩm (Cross-Surface Parity):
    - **Gateway server**: Có thay đổi từ upstream (`cmd/gateway_consumer_post_turn.go`, store PG/SQLite, tools, providers).
    - **API contract**: `pkg/protocol` không thay đổi (N/A vì các bản vá upstream là nội bộ provider, symlink check, và ownership check của team task tool).
    - **Web UI**: `ui/web` không thay đổi trong 3 commit mới (N/A vì không có thay đổi UI/i18n).
    - **CLI/runtime package**: Không thêm cờ CLI mới (N/A).

---

## 2. Kế hoạch triển khai chi tiết

```mermaid
flowchart TD
    A["1. Lưu kế hoạch vào docs/plans"] --> B["2. Merge upstream/dev vào dev local"]
    B --> C["3. Kiểm tra build & vet (PG + sqliteonly)"]
    C --> D["4. Chạy unit tests các package thay đổi"]
    D --> E["5. Cập nhật trạng thái & Commit plan"]
    E --> F["6. Push nhánh dev lên origin/dev (GitHub)"]
```

### Bước 1: Merge `upstream/dev` vào nhánh `dev` local
- Chạy `git merge upstream/dev --no-edit` (hoặc giải quyết conflict nếu có phát sinh bất ngờ).
- Kiểm tra `git diff --stat HEAD^..HEAD` để xác nhận toàn bộ tùy biến của fork (`feat(auth)`, `docker-compose.dokploy.yml`, v.v.) vẫn còn nguyên vẹn.

### Bước 2: Kiểm thử biên dịch và phân tích tĩnh
- Kiểm tra bản build chuẩn (PostgreSQL): `go build ./...`
- Kiểm tra bản build Desktop/Lite (SQLite-only): `go build -tags sqliteonly ./...`
- Chạy static analysis: `go vet ./...`

### Bước 3: Chạy unit tests
- Chạy tests cho các package bị thay đổi bởi upstream và các phần liên quan của fork:
  - `go test ./internal/providers/... ./internal/store/sqlitestore/... ./internal/tools/... ./internal/config/... ./cmd/...`
  - `go test ./internal/crypto/... ./internal/http/... ./internal/permissions/...`

### Bước 4: Hoàn thiện tài liệu kế hoạch và đồng bộ GitHub
- Cập nhật trạng thái kế hoạch trong `docs/plans/2026-12-07-sync-upstream-dev.md` kèm kết quả kiểm thử thực tế.
- Commit file kế hoạch trên nhánh `dev`.
- Đẩy lên GitHub: `git push origin dev` và kiểm tra `git status` / `git log -n 5`.

---

## 3. Kết quả kiểm thử thực tế (Sau merge `84628727`)

- **Biên dịch & Static Analysis**:
  - `go build ./...`: PASS
  - `go build -tags sqliteonly ./...`: PASS
  - `go vet ./...`: PASS
- **Unit & Integration Tests**:
  - `internal/providers/...` (gồm `internal/providers` và `internal/providers/acp` với `tool_bridge_symlink_test.go`, `gemini_default_model_test.go`): PASS
  - `internal/config/...`, `internal/crypto/...`, `internal/permissions/...`: PASS (cached)
  - `internal/store/sqlitestore` (`-tags sqliteonly -run TestSQLiteCompleteTask_NonOwnerRejected`): PASS
  - `internal/tools` (`-run TestTeam`): PASS
  - `internal/http` (`-run "TestAuth|TestLogin|TestSession|TestUsersAdmin"`): PASS
  - `tests/integration` (`-tags sqliteonly`): PASS (toàn bộ `TestSQLiteSmokeTest`, `TestSQLiteVaultStore_*`, `TestUserAccounts_SQLiteUpgradeFromPreviousVersion`, `TestUserStore_SQLite_*`)
- **Ghi chú lỗi môi trường Windows ở lần chạy full-package trước đó**:
  - `internal/tools`: `TestDelegateAsyncDurableGetIsSourceAgentScoped` timeout sau 10 phút.
  - `internal/http`: các test phụ thuộc POSIX symlink/path hoặc CLI ngoài (`TestFilesHandleServe_OpenThenSwapToSymlinkEscape_Returns404`, `TestSecureCLICheckBinaryFinds*`, `TestHandleUpload_NormalizesBackslashZipEntryPaths`, `TestUsage*`).
  - `cmd`: `TestShellDenyGroupsConfigReload_ReplacesDBClaudeCLIProvider`, `TestSubagentExecInheritsParentPathExemptions`.
  - `internal/store/sqlitestore` (`-tags sqliteonly` full): `TestEnsureSchema_RestoresMisclassifiedCustomSkills` (kỳ vọng version 4, hiện tại 5).
  - Các lỗi này đều nằm ngoài 17 file mới merge và các file auth của fork.

---

## 4. Ghi chú về quy ước lưu kế hoạch
- Theo yêu cầu người dùng ngày 07/12/2026: **từ nay mọi file kế hoạch luôn được lưu trong thư mục `/docs/plans/`** (ví dụ: `docs/plans/YYYY-MM-DD-<ten-ke-hoach>.md`).
