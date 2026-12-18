// Package tui is cr's session browser: a project/session tree, then an action bar,
// a confirm bar or a text input for the chosen row.
package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayii0111/claude-cr/internal/active"
	"github.com/ayii0111/claude-cr/internal/ops"
	"github.com/ayii0111/claude-cr/internal/session"
)

const (
	actNewSession    = "新會話"
	actChangeDir     = "切換目錄"
	actDeleteAll     = "刪除所有 sessions"
	actDeleteMemory  = "僅刪除 memory"
	actDeleteProject = "完整清除 claude 專案的所有軌跡 (claude purge)"
	actResume        = "回到會話"
	actRename        = "重命名"
	actDelete        = "刪除"

	confirmYes      = "確定刪除"
	cancelLabel     = "取消"
	activeLocked    = "此 session 激活中，無法刪除"
	dirActiveLocked = "此專案有 session 激活中，無法刪除"

	purgeNote = "purge 範圍包含：對話紀錄與 memory、~/.claude.json 專案條目、各 session 的檔案修改歷史 (file-history)、在此專案輸入過的指令紀錄 (history.jsonl)"

	title       = "Claude Code Session: "
	maxLogs     = 5
	pollEvery   = time.Second
	defaultPage = 15
	// Rows outside the list: title, divider, blank + action bar + note, blank + logs.
	reservedRows = 1 + 1 + 3 + 1 + maxLogs
)

var (
	dirActions     = []string{actNewSession, actChangeDir, actDeleteAll, actDeleteMemory, actDeleteProject}
	sessionActions = []string{actResume, actRename, actDelete}
	needsConfirm   = map[string]bool{actDelete: true, actDeleteAll: true, actDeleteMemory: true, actDeleteProject: true}
)

var (
	cyan   = lipgloss.Color("6")
	green  = lipgloss.Color("2")
	yellow = lipgloss.Color("3")
	gray   = lipgloss.Color("8")

	sBold   = lipgloss.NewStyle().Bold(true)
	sDim    = lipgloss.NewStyle().Faint(true)
	sCyan   = lipgloss.NewStyle().Foreground(cyan)
	sSelect = lipgloss.NewStyle().Background(cyan).Foreground(lipgloss.Color("0"))
	sCursor = lipgloss.NewStyle().Background(lipgloss.Color("7")).Foreground(lipgloss.Color("0"))
)

type phase int

const (
	phaseTree phase = iota
	phaseAction
	phaseConfirm
	phaseInput
	phaseFilter
)

// What the filter matches, in the order of the radios.
const (
	modeDir = iota
	modeSession
	modeAll
)

var filterModes = []string{"目錄", "session", "全部"}

const (
	radioOn    = "\U000F043E" // nerd font glyphs, as in ftree
	radioOff   = "\U000F043D"
	searchIcon = "\uea6d"
)

// Dir is one project with its sessions, newest first.
type Dir struct {
	Project  *session.ProjectInfo
	Sessions []*session.SessionInfo
	Open     bool
}

// Result is what the user picked to do once the TUI closes.
type Result struct {
	Dir     *Dir
	Session *session.SessionInfo // nil when a directory was picked
	Action  string
}

// row is one line of the tree: a dir, or a session inside it.
type row struct {
	dir  *Dir
	sess *session.SessionInfo
}

type activeMsg active.Set

type Model struct {
	dirs      []*Dir
	cur       row
	activeSet active.Set
	launched  time.Time

	phase     phase
	actions   []string
	actionIdx int
	pending   string
	input     []rune
	inputDef  string
	// filter narrows the tree to what holds every keyword in it (space separated,
	// case ignored); mode says what is matched: dir names, session names or both.
	filter []rune
	mode   int
	// collapsed marks auto-opened dirs the user closed; reset when the filter changes.
	collapsed map[*Dir]bool
	// modeZones are the columns of the mode radios on the title line, as last drawn.
	modeZones [][2]int

	logs []string
	// Scroll state of the tree as last drawn: its first row, the end of the rows
	// shown, and whether the next draw should center the focused row.
	top, shownEnd int
	center        bool
	width, height int
	result        *Result
}

func New(dirs []*Dir, activeSet active.Set) *Model {
	m := &Model{dirs: dirs, activeSet: activeSet, launched: time.Now(), center: true}
	if len(dirs) > 0 {
		m.cur = row{dir: dirs[0]}
	}
	return m
}

// Result is nil when the user left without picking anything.
func (m *Model) Result() *Result { return m.result }

func pollActive() tea.Cmd {
	return tea.Tick(pollEvery, func(time.Time) tea.Msg { return activeMsg(active.Scan()) })
}

func (m *Model) Init() tea.Cmd { return pollActive() }

// ---------- tree navigation ----------

// shown is one dir on the filtered tree. auto marks a dir that is there for its
// sessions: it opens by itself and lists only the matching ones.
type shown struct {
	dir  *Dir
	sess []*session.SessionInfo
	auto bool
}

// containsAll reports whether every key is in at least one of texts.
func containsAll(keys []string, texts ...string) bool {
	for _, k := range keys {
		hit := false
		for _, t := range texts {
			if strings.Contains(t, k) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// filtered is the dirs that pass the filter: those matched by name first, then
// those matched only through their sessions.
func (m *Model) filtered() []shown {
	keys := strings.Fields(strings.ToLower(string(m.filter)))
	var dirHits, sessHits []shown
	for _, d := range m.dirs {
		name := strings.ToLower(DirName(d.Project))
		if len(keys) == 0 || (m.mode != modeSession && containsAll(keys, name)) {
			dirHits = append(dirHits, shown{dir: d})
			continue
		}
		if m.mode == modeDir {
			continue
		}
		var ss []*session.SessionInfo
		for _, s := range d.Sessions {
			sn := strings.ToLower(s.Name)
			if (m.mode == modeSession && containsAll(keys, sn)) || (m.mode == modeAll && containsAll(keys, name, sn)) {
				ss = append(ss, s)
			}
		}
		if len(ss) > 0 {
			sessHits = append(sessHits, shown{dir: d, sess: ss, auto: true})
		}
	}
	return append(dirHits, sessHits...)
}

func (m *Model) lookup(d *Dir) shown {
	for _, v := range m.filtered() {
		if v.dir == d {
			return v
		}
	}
	return shown{dir: d}
}

func (m *Model) isOpen(v shown) bool {
	if v.auto {
		return !m.collapsed[v.dir]
	}
	return v.dir.Open
}

func (m *Model) setOpen(d *Dir, open bool) {
	if m.lookup(d).auto {
		if m.collapsed == nil {
			m.collapsed = map[*Dir]bool{}
		}
		m.collapsed[d] = !open
		return
	}
	d.Open = open
}

// filterChanged drops manual collapses of auto-opened dirs and refocuses.
func (m *Model) filterChanged() {
	m.collapsed = nil
	m.fixCur()
}

// fixCur moves the focus off a row the filter hid: to its dir, else the first row.
func (m *Model) fixCur() {
	rows := m.rows()
	if m.curIndex(rows) >= 0 {
		return
	}
	if m.cur.sess != nil {
		if d := (row{dir: m.cur.dir}); m.curIndexOf(rows, d) >= 0 {
			m.cur = d
			return
		}
	}
	if len(rows) == 0 {
		m.cur = row{}
		return
	}
	m.cur = rows[0]
}

func (m *Model) curIndexOf(rows []row, want row) int {
	for i, r := range rows {
		if r == want {
			return i
		}
	}
	return -1
}

func (m *Model) rows() []row {
	var out []row
	for _, v := range m.filtered() {
		out = append(out, row{dir: v.dir})
		if !m.isOpen(v) {
			continue
		}
		ss := v.dir.Sessions
		if v.auto {
			ss = v.sess
		}
		for _, s := range ss {
			out = append(out, row{dir: v.dir, sess: s})
		}
	}
	return out
}

func (m *Model) curIndex(rows []row) int { return m.curIndexOf(rows, m.cur) }

// move wraps around at both ends.
func (m *Model) move(delta int) {
	rows := m.rows()
	if len(rows) == 0 {
		return
	}
	i := m.curIndex(rows) + delta
	m.cur = rows[((i%len(rows))+len(rows))%len(rows)]
}

// filtering reports whether the filter is shown: being typed or kept.
func (m *Model) filtering() bool { return m.phase == phaseFilter || len(m.filter) > 0 }

// headRows is the lines above the list: the title, plus the radio line while filtering.
func (m *Model) headRows() int {
	if m.filtering() {
		return 2
	}
	return 1
}

func (m *Model) pageSize() int {
	if m.height == 0 {
		return defaultPage
	}
	return max(3, m.height-reservedRows-(m.headRows()-1))
}

// page returns the window of rows on screen. A list longer than the page always
// fills it exactly, so the divider never moves: `...` takes the last row while
// items remain below it.
//
// Keys and the wheel center the focused row; otherwise (a click, a refresh) the
// list stays where it was on screen and only scrolls if the focus fell off it.
func (m *Model) page(rows []row) (top, end int, more bool) {
	size := m.pageSize()
	n := len(rows)
	cur := m.curIndex(rows)
	window := func(t int) (int, bool) {
		more := t+size < n
		end := t + size
		if more {
			end--
		}
		return min(end, n), more
	}
	top = m.top
	if m.center {
		top = cur - size/2
	}
	top = max(0, min(top, n-size))
	end, more = window(top)
	if cur >= 0 && cur < top {
		top = cur
		end, more = window(top)
	}
	for cur >= end && top < n-1 {
		top++
		end, more = window(top)
	}
	return top, end, more
}

// ---------- update ----------

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case activeMsg:
		if next := active.Set(msg); !active.Equal(m.activeSet, next) {
			m.activeSet = next
		}
		return m, pollActive()
	case tea.MouseClickMsg:
		if (m.phase == phaseTree || m.phase == phaseFilter) && msg.Button == tea.MouseLeft && m.filtering() && msg.Y == 1 {
			// The line under the title holds the filter mode radios.
			for i, z := range m.modeZones {
				if msg.X >= z[0] && msg.X < z[1] && i != m.mode {
					m.mode = i
					m.filterChanged()
				}
			}
		} else if (m.phase == phaseTree || m.phase == phaseFilter) && msg.Button == tea.MouseLeft {
			rows := m.rows()
			// Map the click onto the rows as last drawn. The list starts below the
			// title (and the radio line while filtering); `...` and the divider are ignored.
			h := m.headRows()
			if i := m.top + msg.Y - h; msg.Y >= h && i < m.shownEnd && i < len(rows) {
				m.cur = rows[i]
				// Clicking a directory also opens or closes it.
				if m.cur.sess == nil {
					m.setOpen(m.cur.dir, !m.isOpen(m.lookup(m.cur.dir)))
				}
			}
		}
	case tea.MouseWheelMsg:
		if m.phase == phaseTree || m.phase == phaseFilter {
			m.center = true
			switch msg.Button {
			case tea.MouseWheelUp:
				m.move(-1)
			case tea.MouseWheelDown:
				m.move(1)
			}
		}
	case tea.PasteMsg:
		switch m.phase {
		case phaseInput:
			m.input = append(m.input, []rune(sanitizeInput(msg.Content))...)
		case phaseFilter:
			m.filter = append(m.filter, []rune(sanitizeInput(msg.Content))...)
			m.filterChanged()
		}
	case tea.KeyPressMsg:
		m.center = true
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		switch m.phase {
		case phaseTree:
			return m.updateTree(msg)
		case phaseAction, phaseConfirm:
			return m.updateAction(msg)
		case phaseInput:
			return m.updateInput(msg)
		case phaseFilter:
			return m.updateFilter(msg)
		}
	}
	return m, nil
}

func (m *Model) updateTree(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if len(m.filter) > 0 { // the first Esc clears the filter
			m.filter = nil
			m.filterChanged()
			return m, nil
		}
		return m, tea.Quit
	case "q":
		return m, tea.Quit
	case "/":
		m.phase = phaseFilter
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "right", "l":
		if m.cur.dir != nil && m.cur.sess == nil {
			if !m.isOpen(m.lookup(m.cur.dir)) {
				m.setOpen(m.cur.dir, true)
			} else if len(m.cur.dir.Sessions) > 0 {
				m.move(1)
			}
		}
	case "left", "h":
		if m.cur.sess != nil {
			m.cur = row{dir: m.cur.dir}
		} else if m.cur.dir != nil && m.isOpen(m.lookup(m.cur.dir)) {
			m.setOpen(m.cur.dir, false)
		}
	case "space", "tab":
		if m.cur.dir != nil && m.cur.sess == nil {
			m.setOpen(m.cur.dir, !m.isOpen(m.lookup(m.cur.dir)))
		}
	case "enter":
		if m.cur.dir == nil {
			return m, nil
		}
		if m.cur.sess != nil {
			m.actions = sessionActions
		} else {
			m.actions = dirActions
		}
		m.actionIdx = 0
		m.phase = phaseAction
	}
	return m, nil
}

func (m *Model) updateAction(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	n := len(m.actions)
	switch msg.String() {
	case "esc":
		m.toTree()
	case "left", "h":
		m.actionIdx = (m.actionIdx - 1 + n) % n
	case "right", "l", "tab":
		m.actionIdx = (m.actionIdx + 1) % n
	case "enter":
		if m.phase == phaseConfirm {
			if m.actionIdx == n-1 { // the last option is always the way out
				m.toTree()
				return m, nil
			}
			action := m.pending
			m.toTree()
			m.perform(action)
			return m, nil
		}
		action := m.actions[m.actionIdx]
		switch {
		case needsConfirm[action] && m.cur.sess != nil && m.activeSet.Sessions[m.cur.sess.ID]:
			m.pending = action
			m.actions = []string{activeLocked}
			m.actionIdx = 0
			m.phase = phaseConfirm
		case needsConfirm[action] && m.cur.sess == nil && m.dirActive(m.cur.dir):
			m.pending = action
			m.actions = []string{dirActiveLocked}
			m.actionIdx = 0
			m.phase = phaseConfirm
		case action == actRename:
			m.pending = action
			m.inputDef = m.cur.sess.Name
			if m.inputDef == "(untitled)" {
				m.inputDef = ""
			}
			m.input = []rune(m.inputDef)
			m.phase = phaseInput
		case needsConfirm[action]:
			m.pending = action
			m.actions = []string{confirmYes, cancelLabel}
			m.actionIdx = 0
			m.phase = phaseConfirm
		default:
			m.result = &Result{Dir: m.cur.dir, Session: m.cur.sess, Action: action}
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *Model) updateInput(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.toTree()
	case "enter":
		value := strings.TrimSpace(string(m.input))
		if value == "" {
			value = m.inputDef
		}
		m.toTree()
		m.rename(value)
	case "backspace":
		if len(m.input) > 0 {
			m.input = m.input[:len(m.input)-1]
		}
	case "ctrl+u":
		m.input = nil
	default:
		if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
			m.input = append(m.input, []rune(sanitizeInput(msg.Text))...)
		}
	}
	return m, nil
}

// updateFilter edits the filter live; Enter keeps it and returns to the tree,
// Esc drops it.
func (m *Model) updateFilter(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	before := string(m.filter)
	defer func() {
		if string(m.filter) != before {
			m.filterChanged()
		}
	}()
	switch msg.String() {
	case "esc":
		m.filter = nil
		m.phase = phaseTree
	case "enter":
		m.phase = phaseTree
	case "up":
		m.move(-1)
	case "down":
		m.move(1)
	case "backspace":
		if len(m.filter) > 0 {
			m.filter = m.filter[:len(m.filter)-1]
		}
	case "ctrl+u":
		m.filter = nil
	default:
		if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
			m.filter = append(m.filter, []rune(sanitizeInput(msg.Text))...)
		}
	}
	m.fixCur()
	return m, nil
}

func sanitizeInput(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func (m *Model) toTree() {
	m.phase = phaseTree
	m.pending = ""
	m.input = nil
}

func (m *Model) addLog(format string, args ...any) {
	m.logs = append(m.logs, fmt.Sprintf(format, args...))
	if len(m.logs) > maxLogs {
		m.logs = m.logs[len(m.logs)-maxLogs:]
	}
}

// ---------- operations ----------

func (m *Model) rename(newName string) {
	s := m.cur.sess
	if s == nil || newName == "" || newName == s.Name {
		return
	}
	if err := ops.RenameSession(s.CCProjectDir, s.ID, newName); err != nil {
		m.addLog("操作「%s」失敗：%v", actRename, err)
		return
	}
	old := s.Name
	s.Name = newName
	m.addLog(`session "%s" 更名為 "%s"`, old, newName)
}

func (m *Model) dirIndex(d *Dir) int {
	for i, x := range m.dirs {
		if x == d {
			return i
		}
	}
	return -1
}

// removeDir drops a dir from the tree and focuses the next one (or the last).
func (m *Model) removeDir(d *Dir) {
	i := m.dirIndex(d)
	if i < 0 {
		return
	}
	m.dirs = append(m.dirs[:i], m.dirs[i+1:]...)
	if len(m.dirs) == 0 {
		m.cur = row{}
		return
	}
	m.cur = row{dir: m.dirs[min(i, len(m.dirs)-1)]}
	m.fixCur() // the next dir may be filtered out
}

func (m *Model) perform(action string) {
	d, s := m.cur.dir, m.cur.sess
	if d == nil {
		return
	}
	name := DirName(d.Project)
	fail := func(err error) { m.addLog("操作「%s」失敗：%v", action, err) }

	switch action {
	case actDelete:
		if s == nil {
			return
		}
		if err := ops.DeleteSession(s.CCProjectDir, s.ID); err != nil {
			fail(err)
			return
		}
		for i, x := range d.Sessions {
			if x == s {
				d.Sessions = append(d.Sessions[:i], d.Sessions[i+1:]...)
				if len(d.Sessions) == 0 {
					m.removeDir(d)
				} else {
					m.cur = row{dir: d, sess: d.Sessions[min(i, len(d.Sessions)-1)]}
				}
				break
			}
		}
		m.addLog(`session "%s" 已刪除`, s.Name)
	case actDeleteAll:
		if err := ops.DeleteAllSessions(d.Project.CCProjectDir); err != nil {
			fail(err)
			return
		}
		m.removeDir(d)
		m.addLog(`"%s" 所有 sessions 已刪除`, name)
	case actDeleteMemory:
		existed, err := ops.DeleteMemory(d.Project.CCProjectDir)
		switch {
		case err != nil:
			fail(err)
		case existed:
			m.addLog(`"%s" 的 memory 已刪除`, name)
		default:
			m.addLog(`"%s" 沒有 memory 可刪除`, name)
		}
	case actDeleteProject:
		err := ops.PurgeProject(d.Project.CCProjectDir, d.Project.OriginalProjectDir)
		if ops.ProjectGone(d.Project.CCProjectDir) {
			m.removeDir(d)
		}
		if err != nil {
			fail(err)
			return
		}
		m.addLog(`"%s" 的所有軌跡已完整清除 (claude purge)`, name)
	}
	m.fixCur() // the row focused after a delete may be filtered out
}

// dirActive reports whether any claude is running in this project: one of its
// sessions, or a new one in its folder that has no transcript yet.
func (m *Model) dirActive(d *Dir) bool {
	if d == nil {
		return false
	}
	if m.activeSet.Slugs[filepath.Base(d.Project.CCProjectDir)] {
		return true
	}
	for _, s := range d.Sessions {
		if m.activeSet.Sessions[s.ID] {
			return true
		}
	}
	return false
}

// ---------- view ----------

// DirName is the project's directory name, flagged when it came from the lossy slug.
func DirName(p *session.ProjectInfo) string {
	dir := p.OriginalProjectDir
	if dir == "" {
		dir = p.CCProjectDir
	}
	name := filepath.Base(dir)
	if p.PathInferred {
		name += "（反推名稱）"
	}
	return name
}

// seg is a piece of a row. Plain pieces turn cyan on the focused row.
type seg struct {
	text  string
	style lipgloss.Style
	plain bool
}

func renderRow(segs []seg, focused bool) string {
	var b strings.Builder
	for _, s := range segs {
		st := s.style
		if focused && s.plain {
			st = st.Foreground(cyan)
		}
		if s.text != "" {
			b.WriteString(st.Render(s.text))
		}
	}
	return b.String()
}

func plain(text string) seg { return seg{text: text, style: lipgloss.NewStyle(), plain: true} }

// countLabel is a dir's session count; an auto-opened dir shows matched/total.
func countLabel(v shown) string {
	if v.auto {
		return fmt.Sprintf("(%d/%d)", len(v.sess), len(v.dir.Sessions))
	}
	return fmt.Sprintf("(%d)", len(v.dir.Sessions))
}

func (m *Model) dirRow(v shown, prefixW int, focused bool) string {
	d := v.dir
	name := DirName(d.Project)
	count := countLabel(v)
	pad := strings.Repeat(" ", max(0, prefixW-lipgloss.Width(name+" "+count)))
	arrow := "→ "
	if m.isOpen(v) {
		arrow = "↓ "
	}
	nameStyle := lipgloss.NewStyle()
	if focused {
		nameStyle = sBold
	}
	hasActive := m.dirActive(d)
	latest := ""
	if len(d.Sessions) > 0 {
		latest = d.Sessions[0].LastTime
	}
	segs := []seg{
		plain("  " + arrow),
		{text: name, style: nameStyle, plain: true},
		plain(" "),
		{text: count, style: lipgloss.NewStyle().Foreground(gray)},
		plain(pad + "  "),
		{text: session.RelativeTime(latest, m.launched), style: sDim, plain: true},
	}
	if hasActive {
		segs = append(segs, plain("  "), seg{text: "●", style: lipgloss.NewStyle().Foreground(green)})
	}
	if d.Project.PathMissing {
		segs = append(segs, plain("  "), seg{text: "! 原路徑不存在", style: lipgloss.NewStyle().Foreground(yellow)})
	}
	return renderRow(segs, focused)
}

func (m *Model) sessionRow(s *session.SessionInfo, nameW, sizeW int, focused bool) string {
	pointer := "  "
	nameStyle := lipgloss.NewStyle()
	if focused {
		pointer = "❯ "
		nameStyle = sBold
	}
	size := session.FileSize(s.FileSize)
	segs := []seg{
		plain("    " + pointer),
		{text: "·", style: sDim, plain: true},
		plain(" "),
		{text: s.Name, style: nameStyle, plain: true},
		plain(strings.Repeat(" ", max(0, nameW-lipgloss.Width(s.Name))) + "  " + strings.Repeat(" ", max(0, sizeW-len(size)))),
		{text: size, style: sCyan},
		plain("  "),
		{text: session.RelativeTime(s.LastTime, m.launched), style: sDim, plain: true},
	}
	if m.activeSet.Sessions[s.ID] {
		segs = append(segs, plain("  "), seg{text: "●", style: lipgloss.NewStyle().Foreground(green)})
	}
	return renderRow(segs, focused)
}

func (m *Model) treePage() string {
	rows := m.rows()
	prefixW := 0
	views := map[*Dir]shown{}
	for _, v := range m.filtered() {
		views[v.dir] = v
		prefixW = max(prefixW, lipgloss.Width(DirName(v.dir.Project)+" "+countLabel(v)))
	}
	nameW, sizeW := map[*Dir]int{}, map[*Dir]int{}
	for _, r := range rows {
		if s := r.sess; s != nil {
			nameW[r.dir] = max(nameW[r.dir], lipgloss.Width(s.Name))
			sizeW[r.dir] = max(sizeW[r.dir], len(session.FileSize(s.FileSize)))
		}
	}

	top, end, more := m.page(rows)
	m.top, m.shownEnd, m.center = top, end, false
	lineW := m.width - 1 // one column short of full width: a full-width line can wrap
	var lines []string
	if len(rows) == 0 {
		lines = append(lines, sDim.Render("  沒有符合的專案"))
	}
	for _, r := range rows[top:end] {
		var line string
		if r.sess == nil {
			line = m.dirRow(views[r.dir], prefixW, r == m.cur)
		} else {
			line = m.sessionRow(r.sess, nameW[r.dir], sizeW[r.dir], r == m.cur)
		}
		if lineW > 0 {
			line = ansi.Truncate(line, lineW, "…")
		}
		lines = append(lines, line)
	}
	if more {
		lines = append(lines, sDim.Render("  ..."))
	}
	lines = append(lines, sDim.Render(strings.Repeat("─", max(0, lineW))))
	return strings.Join(lines, "\n")
}

func (m *Model) render() string {
	var b strings.Builder
	b.WriteString(sBold.Render(title))
	// The filter input rides on the title line; its radios get a line of their own.
	m.modeZones = nil
	switch {
	case m.filtering():
		b.WriteString(sCyan.Render(searchIcon + " " + string(m.filter)))
		if m.phase == phaseFilter {
			b.WriteString(sCursor.Render(" "))
		} else {
			b.WriteString(sDim.Render("  (Esc 清除)"))
		}
		// Radios picking what the filter matches; clicked, never keyed.
		b.WriteString("\n")
		x := 0
		for i, lbl := range filterModes {
			b.WriteString("  ")
			x += 2
			g, st := radioOff, sDim
			if i == m.mode {
				g, st = radioOn, sCyan
			}
			txt := g + " " + lbl
			w := lipgloss.Width(txt)
			m.modeZones = append(m.modeZones, [2]int{x, x + w})
			b.WriteString(st.Render(txt))
			x += w
		}
	case m.phase == phaseTree && len(m.dirs) > 0:
		b.WriteString(sDim.Render("(/ 篩選)"))
	}
	if len(m.dirs) == 0 {
		b.WriteString("\n" + sDim.Render("  沒有 session，按 Esc 退出"))
		b.WriteString(m.logSection(false))
		return b.String()
	}
	b.WriteString("\n" + m.treePage())

	switch m.phase {
	case phaseAction, phaseConfirm:
		bar := "  操作："
		for i, a := range m.actions {
			if i > 0 {
				bar += " "
			}
			if i == m.actionIdx {
				bar += sSelect.Render("[" + a + "]")
			} else {
				bar += sDim.Render(" " + a + " ")
			}
		}
		if m.width > 1 {
			// Wrap rather than cut, so every option stays reachable on a narrow terminal.
			bar = ansi.Wrap(bar, m.width-1, " ")
		}
		b.WriteString("\n\n" + bar)
		// What purge removes, under the bar while it is picked or being confirmed.
		locked := m.actions[0] == dirActiveLocked
		if !locked && ((m.phase == phaseAction && m.actions[m.actionIdx] == actDeleteProject) ||
			(m.phase == phaseConfirm && m.pending == actDeleteProject)) {
			note := purgeNote
			if m.width > 4 {
				note = ansi.Wrap(note, m.width-3, " ")
			}
			for _, line := range strings.Split(note, "\n") {
				b.WriteString("\n  " + sDim.Render(line))
			}
		}
	case phaseInput:
		b.WriteString("\n\n  新名稱：" + sCyan.Render(string(m.input)) + sCursor.Render(" "))
	}
	b.WriteString(m.logSection(m.phase != phaseTree && m.phase != phaseFilter))
	return b.String()
}

// logSection sits at the very bottom so new entries never shift the list.
func (m *Model) logSection(gap bool) string {
	if len(m.logs) == 0 {
		return ""
	}
	sep := "\n"
	if gap {
		sep = "\n\n"
	}
	lines := make([]string, len(m.logs))
	for i, l := range m.logs {
		lines[i] = sDim.Render(l)
	}
	return sep + strings.Join(lines, "\n")
}

func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "cr"
	return v
}

// Summary is the line printed after the TUI closes: what was picked and what happens next.
func Summary(r *Result) string {
	name := DirName(r.Dir.Project)
	if r.Session != nil {
		name = r.Session.Name
	}
	return sBold.Render(title) + sCyan.Render(name+"  →  "+r.Action)
}
