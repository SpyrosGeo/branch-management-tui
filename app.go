package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var navHelp = [][2]string{
	{"j/k ↑/↓", "move"},
	{"g/G", "top/bottom"},
	{"enter", "show description and comments"},
	{"space", "fold/unfold group or ticket's branches"},
	{"h/l ←/→", "go up/down the tree, folding/unfolding on the way"},
	{"/", "filter (Esc clears)"},
	{"r", "refresh"},
	{"?", "help"},
	{"q", "quit"},
}

var (
	cyan     = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	keyStyle = cyan.Bold(true)
	magenta  = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	yellow   = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	green    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	red      = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	blue     = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	grey     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	dim      = lipgloss.NewStyle().Faint(true)
	inverse  = lipgloss.NewStyle().Reverse(true)
	box      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
)

func statusStyle(status string) lipgloss.Style {
	switch status {
	case "In Progress":
		return yellow
	case "Issue Found":
		return red
	case "Blocked":
		return magenta
	case "To Do":
		return blue
	}
	return grey
}

type loadedMsg struct {
	tickets []Ticket
	err     error
}

type statusMsg struct {
	text string
	err  bool
}

// doneMsg ends an action; an empty status leaves the status line as it was, except a stale busy refusal.
type doneMsg struct {
	safe   bool // a safe action ended; the busy lock belongs to another one
	status statusMsg
	detail *Detail // set when the action asked to show a ticket's detail
	// edit changes ticketKey's ticket in the list, without a reload; nil for no change.
	ticketKey string
	edit      func(*Ticket)
}

var busyStatus = statusMsg{"busy: wait for the current action", true}

type pickMsg struct {
	action  Action
	row     Row
	title   string
	options []string
	other   bool // adds an "Other…" entry that takes typed text
}

type picker struct {
	pickMsg
	cursor int
	typing bool // "Other…" chosen: keys edit text
	text   string
}

type detailView struct {
	Detail
	scroll       int
	showComments bool
}

type model struct {
	load      func() ([]Ticket, error)
	actions   []Action
	tickets   []Ticket
	folded    map[string]bool // by status; kept across refreshes
	collapsed map[string]bool // ticket keys with branches hidden; kept across refreshes
	loading   bool
	status    statusMsg
	cursor    int   // index of the selected row when it was last resolved; the fallback when at is gone
	at        rowID // the selected row, so the cursor stays on it when rows change
	filter    string
	filtering bool
	help      bool
	busy      bool    // an action is running; a second one is refused
	pick      *picker // open picker overlay, or nil
	detail    *detailView
	width     int
	height    int
}

func newModel(load func() ([]Ticket, error), actions []Action) model {
	return model{load: load, actions: actions, folded: map[string]bool{}, collapsed: map[string]bool{}, loading: true, height: 24}
}

func (m model) Init() tea.Cmd { return m.fetch() }

func (m model) fetch() tea.Cmd {
	return func() tea.Msg {
		t, err := m.load()
		return loadedMsg{t, err}
	}
}

func (m model) rows() []Row { return buildRows(m.tickets, m.filter, m.folded, m.collapsed) }

// rowID names a row independently of its position: a ticket row by key, a branch row by key and branch, a title by group.
type rowID struct{ group, key, repo, branch string }

func idOf(r Row) rowID {
	id := rowID{group: r.Group}
	if r.Ticket != nil {
		id.key = r.Ticket.Key
	}
	if r.Branch != nil {
		id.repo, id.branch = r.Branch.Repo, r.Branch.Name
	}
	return id
}

// sel finds the selected row; when it is gone, its ticket, then its group title, then the old position.
func (m model) sel(rows []Row) int {
	ticket, title := -1, -1
	for i, r := range rows {
		switch id := idOf(r); {
		case m.at.key != "" && id.key == m.at.key && id.repo == m.at.repo && id.branch == m.at.branch:
			return i
		case m.at.key != "" && id.key == m.at.key && id.branch == "" && ticket < 0:
			ticket = i
		case r.Ticket == nil && r.Group == m.at.group && title < 0:
			title = i
		}
	}
	if ticket >= 0 {
		return ticket
	}
	if title >= 0 {
		return title
	}
	return max(0, min(m.cursor, len(rows)-1))
}

// moveTo selects row i.
func (m model) moveTo(rows []Row, i int) model {
	if i >= 0 && i < len(rows) {
		m.cursor, m.at = i, idOf(rows[i])
	}
	return m
}

// lookupFailures names the tickets whose branch or pull request lookups failed.
func lookupFailures(tickets []Ticket) string {
	var msgs []string
	for _, kind := range []struct {
		what string
		err  func(Ticket) string
	}{
		{"branch", func(t Ticket) string { return t.BranchError }},
		{"pull request", func(t Ticket) string { return t.PRError }},
	} {
		var keys []string
		first := ""
		for _, t := range tickets {
			if e := kind.err(t); e != "" {
				keys = append(keys, t.Key)
				if first == "" {
					first = e
				}
			}
		}
		if len(keys) > 0 {
			msgs = append(msgs, fmt.Sprintf("%s lookup failed for %s: %s", kind.what, strings.Join(keys, ", "), first))
		}
	}
	return strings.Join(msgs, "; ")
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case loadedMsg:
		m.loading = false
		if msg.err != nil {
			m.status = statusMsg{msg.err.Error(), true}
			break
		}
		m.tickets = msg.tickets
		if f := lookupFailures(msg.tickets); f != "" {
			m.status = statusMsg{f, true}
		}
	case doneMsg:
		if !msg.safe {
			m.busy = false
		}
		if msg.detail != nil {
			m.detail = &detailView{Detail: *msg.detail}
		}
		if msg.status.text != "" || m.status == busyStatus {
			m.status = msg.status
		}
		if msg.edit != nil {
			// Copy: rows from the previous slice may still be read by an action in flight.
			m.tickets = append([]Ticket(nil), m.tickets...)
			for i := range m.tickets {
				if m.tickets[i].Key == msg.ticketKey {
					msg.edit(&m.tickets[i])
				}
			}
		}
	case pickMsg:
		if !msg.action.Safe {
			m.busy = false
		}
		m.pick = &picker{pickMsg: msg}
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

// setFold folds or unfolds group g; a cursor inside a folded group falls back to its title (sel).
func (m model) setFold(g string, fold bool) model {
	m.folded[g] = fold
	return m
}

func (m model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if m.pick != nil {
		return m.pickKey(k)
	}
	if m.detail != nil {
		return m.detailKey(k)
	}
	if m.filtering {
		switch k.Type {
		case tea.KeyEsc:
			m.filter, m.filtering = "", false
		case tea.KeyEnter:
			m.filtering = false
		default:
			m.filter = editText(m.filter, k)
		}
		return m, nil
	}
	if m.help {
		m.help = false
		return m, nil
	}
	rows := m.rows()
	sel := m.sel(rows)
	var row Row
	if len(rows) > 0 {
		row = rows[sel]
	}
	switch s := k.String(); s {
	case "q":
		return m, tea.Quit
	case "j", "down":
		m = m.moveTo(rows, min(sel+1, len(rows)-1))
	case "k", "up":
		m = m.moveTo(rows, max(sel-1, 0))
	case "g":
		m = m.moveTo(rows, 0)
	case "G":
		m = m.moveTo(rows, len(rows)-1)
	case "/":
		m.filtering = true
	case "?":
		m.help = true
	case "esc":
		m.filter = ""
	case "r":
		if !m.loading {
			m.loading = true
			m.status = statusMsg{}
			return m, m.fetch()
		}
	case " ":
		switch {
		case row.Group != "" && row.Ticket == nil:
			m = m.setFold(row.Group, !m.folded[row.Group])
		case collapsible(row):
			m.collapsed[row.Ticket.Key] = !m.collapsed[row.Ticket.Key]
		}
	case "h", "left":
		switch {
		case row.Branch != nil:
			for i := sel; i >= 0; i-- {
				if rows[i].Branch == nil {
					m = m.moveTo(rows, i)
					break
				}
			}
		case collapsible(row) && !row.Folded && m.filter == "":
			m.collapsed[row.Ticket.Key] = true
		case row.Ticket != nil:
			for i := sel; i >= 0; i-- {
				if rows[i].Ticket == nil {
					m = m.moveTo(rows, i)
					break
				}
			}
		case row.Group != "":
			m = m.setFold(row.Group, true)
		}
	case "l", "right":
		hasChild := sel+1 < len(rows) && rows[sel+1].Ticket != nil && (row.Ticket == nil || rows[sel+1].Ticket == row.Ticket && rows[sel+1].Branch != nil)
		switch {
		case row.Branch != nil:
		case row.Folded && row.Ticket == nil:
			m = m.setFold(row.Group, false)
		case row.Folded:
			m.collapsed[row.Ticket.Key] = false
		case hasChild:
			m = m.moveTo(rows, sel+1)
		}
	case "enter":
		return m.act(row, func(a Action) bool { return a.ID == "show-detail" })
	default:
		return m.act(row, func(a Action) bool { return a.Key == s })
	}
	return m, nil
}

// collapsible: a ticket row whose branches can be hidden; one branch is never hidden.
func collapsible(r Row) bool {
	return r.Ticket != nil && r.Branch == nil && len(r.Ticket.Branches) > 1
}

// act starts the first action that is, or says why it cannot run on row.
func (m model) act(row Row, is func(Action) bool) (tea.Model, tea.Cmd) {
	for _, a := range m.actions {
		switch {
		case !is(a):
		case row.Ticket == nil:
			m.status = statusMsg{"select a ticket first", true}
			return m, nil
		default:
			return m.start(a, row)
		}
	}
	return m, nil
}

// start runs a, refusing an unsafe action while another one is busy.
func (m model) start(a Action, row Row) (tea.Model, tea.Cmd) {
	if a.Safe {
		return m, startAction(a, row)
	}
	if m.busy {
		m.status = busyStatus
		return m, nil
	}
	m.busy, m.status = true, statusMsg{}
	return m, startAction(a, row)
}

// choose runs a picker's action with the chosen option or typed text; the busy lock is as in start.
func (m model) choose(a Action, row Row, choice int, text string) (tea.Model, tea.Cmd) {
	m.pick = nil
	if !a.Safe {
		m.busy, m.status = true, statusMsg{}
	}
	return m, runAction(a, row, choice, text)
}

// editText applies a typing key to s: runes and space append, backspace deletes.
func editText(s string, k tea.KeyMsg) string {
	switch k.Type {
	case tea.KeyBackspace, tea.KeyDelete:
		if r := []rune(s); len(r) > 0 {
			return string(r[:len(r)-1])
		}
	case tea.KeySpace:
		return s + " "
	case tea.KeyRunes:
		if !k.Alt {
			return s + string(k.Runes)
		}
	}
	return s
}

func (p picker) entries() []string {
	if p.other {
		return append(append([]string(nil), p.options...), "Other…")
	}
	return p.options
}

func (m model) pickKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := *m.pick
	if p.typing {
		switch k.Type {
		case tea.KeyEsc:
			m.pick = nil
			return m, nil
		case tea.KeyEnter:
			text := strings.TrimSpace(p.text)
			if text == "" {
				return m, nil
			}
			m.pick, m.busy, m.status = nil, true, statusMsg{}
			return m, runAction(p.action, p.row, -1, text)
		default:
			p.text = editText(p.text, k)
		}
		m.pick = &p
		return m, nil
	}
	switch k.String() {
	case "j", "down":
		p.cursor = min(p.cursor+1, len(p.entries())-1)
	case "k", "up":
		p.cursor = max(p.cursor-1, 0)
	case "enter":
		if p.other && p.cursor == len(p.options) {
			p.typing = true
			break
		}
		m.pick, m.busy, m.status = nil, true, statusMsg{}
		return m, runAction(p.action, p.row, p.cursor, "")
	case "esc", "q":
		m.pick = nil
		return m, nil
	}
	m.pick = &p
	return m, nil
}

// detailKey: popup keys win; s (show-detail's key) closes; other action keys act on the popup's ticket.
func (m model) detailKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := *m.detail
	maxScroll := max(0, len(m.detailLines(d))-m.detailHeight())
	switch s := k.String(); s {
	case "j", "down":
		d.scroll++
	case "k", "up":
		d.scroll--
	case "g":
		d.scroll = 0
	case "G":
		d.scroll = maxScroll
	case "c", "enter", " ":
		d.showComments = !d.showComments
		maxScroll = max(0, len(m.detailLines(d))-m.detailHeight())
	case "esc", "q", m.actionKey("show-detail"):
		m.detail = nil
		return m, nil
	default:
		t := m.ticket(d.Key)
		if t == nil {
			m.status = statusMsg{d.Key + " is no longer listed", true}
			return m, nil
		}
		return m.act(Row{Group: t.Status, Ticket: t}, func(a Action) bool { return a.Key == s && a.ID != "show-detail" })
	}
	d.scroll = max(0, min(d.scroll, maxScroll))
	m.detail = &d
	return m, nil
}

// actionKey is the key bound to action id, or "" when there is no such action.
func (m model) actionKey(id string) string {
	for _, a := range m.actions {
		if a.ID == id {
			return a.Key
		}
	}
	return ""
}

// ticket finds a listed ticket by key.
func (m model) ticket(key string) *Ticket {
	for i := range m.tickets {
		if m.tickets[i].Key == key {
			return &m.tickets[i]
		}
	}
	return nil
}

// detailWidth is the text width inside the popup's border and padding.
func (m model) detailWidth() int {
	w := m.width
	if w == 0 {
		w = 80
	}
	return max(20, min(w-4, 100))
}

// detailHeight is the number of scrolling lines; 5 go to the border, title, hint and status line.
func (m model) detailHeight() int { return max(1, m.height-5) }

func (m model) detailLines(d detailView) []string {
	wrap := lipgloss.NewStyle().Width(m.detailWidth())
	desc := d.Description
	if desc == "" {
		desc = dim.Render("no description")
	}
	text := []string{wrap.Render(desc), ""}
	arrow := "▸"
	if d.showComments {
		arrow = "▾"
	}
	text = append(text, lipgloss.NewStyle().Bold(true).Render(fmt.Sprintf("%s Comments (%d)", arrow, len(d.Comments))))
	if d.showComments {
		for _, c := range d.Comments {
			created := c.Created
			if len(created) >= 16 {
				created = strings.Replace(created[:16], "T", " ", 1)
			}
			text = append(text, "", cyan.Render(c.Author)+" "+dim.Render(created), wrap.Render(c.Body))
		}
	}
	return strings.Split(strings.Join(text, "\n"), "\n")
}

func (m model) detailViewString() string {
	d := *m.detail
	lines := m.detailLines(d)
	h := m.detailHeight()
	// Re-clamp: a resize since the last key press changes how many lines the text wraps to.
	start := max(0, min(d.scroll, len(lines)-h))
	end := min(start+h, len(lines))
	head := keyStyle.Render(d.Key)
	if t := m.ticket(d.Key); t != nil {
		head += " " + statusStyle(t.Status).Render("["+t.Status+"]")
	}
	title := lipgloss.NewStyle().Bold(true).Width(m.detailWidth()).MaxHeight(1).Render(head + " " + d.Summary)
	hint := "j/k scroll · c comments · esc close"
	var keys []string
	for _, a := range m.actions {
		if a.ID != "show-detail" {
			keys = append(keys, a.Key)
		}
	}
	if len(keys) > 0 {
		hint += " · " + strings.Join(keys, " ")
	}
	if len(lines) > h {
		hint = fmt.Sprintf("%d-%d/%d · ", start+1, end, len(lines)) + hint
	}
	body := append([]string{title}, lines[start:end]...)
	body = append(body, dim.Render(hint))
	popup := box.Render(strings.Join(body, "\n"))
	return lipgloss.Place(max(m.width, lipgloss.Width(popup)), m.height-1, lipgloss.Center, lipgloss.Center, popup) + "\n" + m.statusLine()
}

func failed(a Action, err error) doneMsg {
	return doneMsg{safe: a.Safe, status: statusMsg{fmt.Sprintf("%s failed: %v", a.Label, err), true}}
}

// startAction runs Choose off the UI thread, then either runs the only option or opens the picker.
func startAction(a Action, row Row) tea.Cmd {
	if a.Choose == nil {
		return runAction(a, row, -1, "")
	}
	return func() tea.Msg {
		title, opts, err := a.Choose(row.Ticket, row.Branch)
		switch {
		case err != nil:
			return failed(a, err)
		case len(opts) == 0:
			return failed(a, errors.New("nothing to choose"))
		case len(opts) == 1:
			return runAction(a, row, 0, "")()
		}
		return pickMsg{a, row, title, opts, false}
	}
}

func runAction(a Action, row Row, choice int, text string) tea.Cmd {
	return func() tea.Msg {
		var last string
		var edits []func(*Ticket)
		var detail *Detail
		var next *pickMsg
		err := a.Run(ActionContext{Ticket: row.Ticket, Branch: row.Branch, Choice: choice, Text: text,
			Notify: func(s string) { last = s },
			Show:   func(d Detail) { detail = &d },
			SetStatus: func(s, cat string) {
				edits = append(edits, func(t *Ticket) { t.Status, t.StatusCategory, t.Closed = s, cat, cat == "done" })
			},
			SetAssignee: func(u *User, mine bool) {
				edits = append(edits, func(t *Ticket) { t.Assignee, t.Away = u, !mine })
			},
			Pick: func(title string, options []string, other bool, then func(ActionContext) error) {
				a.Choose, a.Run = nil, then
				next = &pickMsg{a, row, title, options, other}
			}})
		switch {
		case err != nil:
			return failed(a, err)
		case next != nil && len(next.options) == 0 && !next.other:
			return failed(a, errors.New("nothing to choose"))
		case next != nil:
			return *next
		}
		d := doneMsg{safe: a.Safe, status: statusMsg{last, false}, detail: detail}
		if len(edits) > 0 {
			d.ticketKey, d.edit = row.Ticket.Key, func(t *Ticket) {
				for _, e := range edits {
					e(t)
				}
			}
		}
		return d
	}
}

func (m model) View() string {
	trunc := lipgloss.NewStyle().MaxWidth(m.width)
	if m.help {
		lines := []string{lipgloss.NewStyle().Bold(true).Render("Keys")}
		entries := navHelp
		for _, a := range m.actions {
			entries = append(entries, [2]string{a.Key, a.Label})
		}
		for _, e := range entries {
			lines = append(lines, cyan.Render(fmt.Sprintf("%-12s", e[0]))+e[1])
		}
		lines = append(lines, dim.Render("any key to close"))
		return box.Render(strings.Join(lines, "\n"))
	}
	if p := m.pick; p != nil {
		lines := []string{lipgloss.NewStyle().Bold(true).Render(p.title)}
		if p.typing {
			lines = append(lines, "> "+p.text+"▏", dim.Render("type a name · enter choose · esc cancel"))
			return box.Render(strings.Join(lines, "\n"))
		}
		opts := p.entries()
		// Window of options around the cursor; 4 lines go to the border, title and hint.
		h := max(1, m.height-4)
		start := max(0, min(p.cursor-h/2, len(opts)-h))
		for i := start; i < min(start+h, len(opts)); i++ {
			o := opts[i]
			if i == p.cursor {
				lines = append(lines, inverse.Render("> "+o))
			} else {
				lines = append(lines, "  "+o)
			}
		}
		lines = append(lines, dim.Render("j/k move · enter choose · esc/q cancel"))
		return box.Render(strings.Join(lines, "\n"))
	}

	if m.detail != nil {
		return m.detailViewString()
	}

	rows := m.rows()
	sel := m.sel(rows)
	// Scroll window keeps the cursor in view; 3 lines reserved for filter, status and footer.
	height := max(1, m.height-3)
	start := max(0, min(sel-height/2, len(rows)-height))

	var lines []string
	switch {
	case m.loading && len(m.tickets) == 0:
		lines = append(lines, yellow.Render("Loading tickets…"))
	case len(rows) == 0:
		if m.filter != "" {
			lines = append(lines, dim.Render("no matches"))
		} else {
			lines = append(lines, dim.Render("no open tickets"))
		}
	default:
		for i := start; i < min(start+height, len(rows)); i++ {
			lines = append(lines, trunc.Render(rowLine(rows[i], i == sel, m.width)))
		}
	}

	filterLine := " "
	if m.filtering || m.filter != "" {
		cur := ""
		if m.filtering {
			cur = "▏"
		}
		filterLine = green.Render("/" + m.filter + cur)
	}
	// Action keys only, so "? help" fits at 80 columns; help lists the labels.
	var keys []string
	for _, a := range m.actions {
		keys = append(keys, a.Key)
	}
	var footer []string
	if len(keys) > 0 {
		footer = append(footer, strings.Join(keys, " "))
	}
	footer = append(footer, "space fold", "/ filter", "r refresh", "? help", "q quit")

	lines = append(lines, filterLine, m.statusLine(), trunc.Render(dim.Render(strings.Join(footer, " · "))))
	return strings.Join(lines, "\n")
}

// statusLine is the last action's result, a running action or refresh, or a blank line.
func (m model) statusLine() string {
	style, text := green, m.status.text
	if m.status.err {
		style = red
	}
	if m.busy && text == "" {
		style, text = yellow, "working…"
	}
	if m.loading && len(m.tickets) > 0 {
		text = "refreshing…"
	}
	if text == "" {
		text = " "
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(style.Render(text))
}

func prLabel(p PR) (string, lipgloss.Style) {
	if p.Status == "MERGED" {
		label := "merged → " + p.Target
		if !p.Updated.IsZero() {
			d := p.Updated.Local()
			layout := "2 Jan"
			if d.Year() != time.Now().Year() {
				layout = "2 Jan 2006"
			}
			label += " (" + d.Format(layout) + ")"
		}
		return label, green
	}
	return "PR open → " + p.Target, cyan
}

// rowLine renders a row; the active row is plain inverse text since nested colors would reset the inverse.
// A group title is a divider rule filling width, so sections stand apart.
func rowLine(r Row, active bool, width int) string {
	if r.Ticket == nil {
		arrow := "▾"
		if r.Folded {
			arrow = "▸"
		}
		if width == 0 {
			width = 80
		}
		text := fmt.Sprintf("── %s %s (%d) ", arrow, r.Group, r.Count)
		text += strings.Repeat("─", max(0, width-lipgloss.Width(text)))
		if active {
			return inverse.Render(text)
		}
		return statusStyle(r.Group).Bold(true).Render(text)
	}

	t, b := r.Ticket, r.Branch
	if b != nil {
		var plain, styled []string
		merged := false
		for _, p := range b.PRs {
			label, style := prLabel(p)
			plain = append(plain, label)
			styled = append(styled, style.Render(label))
			merged = merged || p.Status == "MERGED"
		}
		if active {
			line := "      " + b.Repo + " " + b.Name
			if len(plain) > 0 {
				line += "  " + strings.Join(plain, ", ")
			}
			return inverse.Render(line)
		}
		name := b.Name
		if merged {
			name = dim.Render(name)
		}
		line := "      " + magenta.Render(b.Repo) + " " + name
		if len(styled) > 0 {
			line += "  " + strings.Join(styled, ", ")
		}
		return line
	}

	var notes []string
	switch {
	case r.Folded:
		notes = append(notes, fmt.Sprintf("%d branches hidden", len(t.Branches)))
	case len(t.Branches) == 0 && t.BranchError != "":
		notes = append(notes, "branch lookup failed")
	case len(t.Branches) == 0:
		notes = append(notes, "no branch")
	}
	switch {
	case t.Away && t.Assignee == nil:
		notes = append(notes, "unassigned")
	case t.Away:
		notes = append(notes, "→ "+t.Assignee.Name)
	}
	if t.Away || t.Closed {
		notes = append(notes, "gone on refresh")
	}
	note := ""
	if len(notes) > 0 {
		note = " — " + strings.Join(notes, " · ")
	}
	plain := "  " + t.Key + " [" + t.Status + "] " + t.Summary + note
	switch {
	case active:
		return inverse.Render(plain)
	case t.Away || t.Closed:
		return dim.Render(plain)
	}
	return "  " + keyStyle.Render(t.Key) + " " + statusStyle(t.Status).Render("["+t.Status+"]") + " " + t.Summary + dim.Render(note)
}
