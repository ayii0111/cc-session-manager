# Known Issues

邊界情境與待修清單，收官後留存，日後有機會再處理。

> 以下「已修復」條目寫於 Node/TypeScript 版（`legacy/ts` 分支），提到的 `src/*.ts` 檔案已改寫為 Go，修法都已一併移植。

## ✅ 已修復

### 終端機太窄時欄位換行破版
**已修（Go 版）**：每列以 ANSI-aware 的 `ansi.Truncate` 截到終端機寬度減一，超出部分以 `…` 表示。

### `fs.watch` 在高負載下可能漏事件
**已修（Go 版）**：改為每秒輪詢 `~/.claude/sessions/`，不再依賴檔案監看事件。

### PID 殘留 → session 永遠無法刪除
Claude 崩潰（kill -9、強制關機）後 `~/.claude/sessions/[pid].json` 不清除，`isSessionActive()` 永遠回傳 true，`●` 永遠亮，刪除永遠被擋。

**已修**：`src/watcher.ts` 新增 `isPidAlive()`，讀取 PID（欄位優先，否則用檔名）後以 `process.kill(pid, 0)` 驗證 process 存活；`_scan()` 與 `isSessionActive()` 皆套用。

### onAction 錯誤被吞掉
`src/index.ts` 的 `onAction` `.then()` 沒有對應的 `.catch()`。操作失敗（權限問題、檔案已刪）靜默失敗，clone tree 狀態與實際不一致。

**已修**：`src/index.ts` 的 `onAction` 整段包 try/catch，失敗時 `addLog` 顯示於 log 區（所有 await 都在 tree 變動之前，失敗時 clone tree 不會被改 → 狀態一致）；`src/tree-prompt.ts` 兩個 `.then()` 補 `.catch(() => this.render())` 防止漏渲染。

### cwd 超過 32KB → session 靜默消失
第一條訊息超長（> 32KB），`src/reader.ts` 找不到 `cwd`，`parseSessionFile` 回傳 null，session 完全不顯示。

**已修**：改為先讀 tail 再放棄 — 任何訊息行都帶 `cwd`，故從 tail 取得真實 cwd 作主要 fallback；最後手段才用 `slugToPath()` 從 slug 反推（有損，但保證不消失）。不再回傳 null。

### 刪完所有 session 後畫面空白無提示
clone tree 為空，用戶不知道需要按 Esc 退出。

**已修**：`_renderTree()` 偵測空樹時顯示「沒有 session，按 Esc 退出」；`_processEnter()` 在空樹按 Enter 時直接 return，避免操作 undefined node。

### Session 名稱含 ANSI escape sequence 可能干擾顯示
**已修**：`src/reader.ts` 新增 `sanitizeName()`，讀取時剝除 ANSI escape 與控制字元，清空後 fallback 為 `(untitled)`。

### 安裝完成後 `~/.local/bin` 可能不在 PATH
**已修**：`install.sh` 寫入的 shell 整合區塊會在 `~/.local/bin` 不在 `PATH` 時自動加入。

### 最新 session 沒有 cwd 時，專案名稱與路徑取錯（如 `server-mode` 顯示成 `mode`）
**已修**：專案路徑改為遍歷所有 session，取最新一個帶真實 `cwd` 的值，沒有 `cwd` 的 session 也沿用它。全部 session 都沒有 `cwd` 才用 `slugToPath()` 反推，並在名稱後標註「（反推名稱）」以便發現錯誤。

### session 中途換過目錄時，回到會話失敗（`spawn claude ENOENT`）
`src/reader.ts` 取檔案開頭的 `cwd`，若該目錄已刪除，`spawn` 會回報看似找不到指令的 `ENOENT`，shell wrapper 的 `cd` 也跟著失敗。

**已修**：改取轉成 slug 後與所在專案資料夾相符的 `cwd`；該 session 找不到時沿用同專案其他 session 的相符目錄。啟動前也會確認目錄存在；不存在時不寫入 `/tmp/cr-cwd`，列表會在該專案標示黃色的「! 原路徑不存在」；回到會話會先提醒用 `/cd` 搬移 session，按 Enter 後才在當前目錄直接執行 `claude -r <session_id>`；開新 session 則顯示明確訊息並中止。

## 待處理

### Windows 版尚未在實機驗證
已能交叉編譯，`install.ps1` / `uninstall.ps1` 也尚未在 Windows 上實際執行過。
