# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 專案簡介

`cr` (Claude Code Session manager) 是一個 TUI CLI 工具，用於管理 Claude Code (cc) 的會話 (session)。用戶可以瀏覽、切換、重命名、刪除 cc sessions，並在退出後自動 `cd` 回原專案目錄。

以 Go + bubbletea v2 撰寫，支援 macOS / Linux / Windows。Node/TypeScript 舊版保留在 `legacy/ts` 分支與 `ts-final` tag。

## 指令

```bash
go run .                         # 直接執行（開發用）
go build -o cr .                 # 編譯
go vet ./...                     # 靜態檢查
GOOS=windows go build -o cr.exe .  # 交叉編譯 Windows 版，確認平台相關檔案可編譯
sh uninstall.sh && sh install.sh # 一鍵移除 + 從當前原始碼一鍵安裝（macOS / Linux）
```

Windows：`.\uninstall.ps1; .\install.ps1`。

沒有測試套件。

## 開發流程

改完原始碼後，一律執行 `sh uninstall.sh && sh install.sh`（先一鍵移除、再一鍵安裝）讓工具實裝新狀態，不要手動複製檔案或另外部署。動到平台相關程式碼時，另外用 `GOOS=windows go build` 確認 Windows 版能編譯。

## 架構

### 資料來源
- **Sessions**：`~/.claude/projects/[slug]/*.jsonl`，每個 `.jsonl` 是一個 cc 會話的對話紀錄
- **Active sessions**：`~/.claude/sessions/[pid].json`，cc 正在執行時的 PID 檔案
- **cd 橋接**：`cr` 離開後把目錄寫入暫存檔（macOS / Linux 為 `/tmp/cr-cwd`，Windows 為 `%TEMP%\cr-cwd`，可用 `CR_CWD_FILE` 覆蓋），shell wrapper 讀取後執行 `cd`

### 核心模組

| 檔案 | 職責 |
|------|------|
| `main.go` | 進入點：載入專案、目前目錄的專案排第一並展開、啟動 TUI、依選擇執行動作 |
| `internal/session/reader.go` | 解析 `.jsonl` 取得 session 名稱、cwd、時間戳；大檔案用 head+tail 避免全量讀取（閾值 64KB）；`startedByProgram` 比照 cc 的 `/resume`，略過 `entrypoint` 為 `sdk-*` 或帶 `nestedSession` 的 session |
| `internal/session/format.go` | 相對時間、檔案大小格式化 |
| `internal/active/` | 掃描 active sessions（session ID 與其 cwd 的 slug，後者讓目錄上的刪除類操作在專案有 cc 執行中時被擋下）；`pid_unix.go` / `pid_windows.go` 分平台驗證 PID 存活 |
| `internal/ops/ops.go` | rename/delete/new/resume session 的實作；resume 以前景子進程執行 `claude -r <session_id>` |
| `internal/ops/claudejson.go` | 「完整清除」：對 `~/.claude.json`（或 `$CLAUDE_CONFIG_DIR/.claude.json`）中路徑編碼後等於該專案 slug 的每個路徑執行 `claude purge <path> -y`，再補刪殘留的專案目錄與條目（從原文切掉條目、其餘位元組不動，原子寫入） |
| `internal/relocate/relocate.go` | 原路徑不存在時找專案新位置：同名目錄（`fd`，無則逐層走訪）；找不到再比對 session 用過的檔案，判斷是否改名 |
| `internal/tui/tui.go` | bubbletea v2 model：tree / action / confirm / input / filter 五個 phase、滑鼠、操作 log |
| `vt_windows.go` | Windows 下開啟 console 的 ANSI 處理（TUI 以外印出的訊息用） |

### TUI 互動流程

```
tree phase → (Enter) → action phase → (Enter on confirm-required action) → confirm phase
                                    → (Enter on 重命名) → input phase
                                    → (Enter on normal action) → 結束 TUI，回傳 Result
```

- **tree phase**：瀏覽 project 目錄與 session 列表，支援滑鼠點選與滾輪
- **action phase**：`←/→` 切換操作，`Esc` 退回 tree
- **confirm phase**：需二次確認的操作（刪除），最後一個選項永遠是「取消」
- **input phase**：需文字輸入的操作（重命名）
- **filter phase**：tree 中按 `/` 以關鍵字（空白分隔、需全部符合、不分大小寫）即時篩選；Enter 保留篩選回 tree，Esc 清除。篩選字串在標題列，其下一列是 radio（只能滑鼠點選，無熱鍵）切換比對對象：目錄（預設，不自動展開）／session（符合的目錄自動展開，只列符合的 session）／全部（每個關鍵字符合目錄或 session 名稱任一即可；目錄名稱命中者排前）。自動展開的目錄可手動收合，篩選條件一變就重置
- 使用 alt screen；active 狀態每秒輪詢一次（`pollActive`）

### 部署路徑

```
macOS / Linux：~/.local/share/cr/cr → symlink: ~/.local/bin/cr
Windows：%LOCALAPPDATA%\cr\cr.exe（加入使用者 PATH）
```

shell wrapper 攔截 `cr` 指令，在執行後讀取 cwd 暫存檔並 `cd`：
- `install.sh` 以 `# >>> cr shell integration >>>` 標記的區塊寫入 `~/.zshrc` 或 `~/.bashrc`，`uninstall.sh` 依標記移除
- `install.ps1` 以同樣標記寫入 `Documents\WindowsPowerShell\profile.ps1` 與 `Documents\PowerShell\profile.ps1`，`uninstall.ps1` 依標記移除
- 兩個 `.ps1` 檔需保留 UTF-8 BOM，否則 Windows PowerShell 5.1 會把中文讀成亂碼

推送 `v*` tag 時，`.github/workflows/release.yml` 會交叉編譯各平台執行檔（`cr-<os>-<arch>[.exe]`）並建立 GitHub Release，供 `curl | sh` / `irm | iex` 安裝下載。

## 已知問題

詳見 `KNOWN_ISSUES.md`。
