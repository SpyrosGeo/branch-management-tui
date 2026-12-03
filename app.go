package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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

var pickerHelp = [][2]string{
	{"↑/↓ ctrl+j/k", "move"},
	{"enter", "choose"},
	{"esc", "clear search, then cancel"},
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

// statusStyle colors a status by its Jira category.
func statusStyle(category string) lipgloss.Style {
	switch category {
	case "indeterminate":
		return yellow
	case "new":
		return blue
	case "done":
		return green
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
	other   bool // typed text that is no option can be chosen
}

type picker struct {
	pickMsg
	cursor int    // index into entries()
	query  string // typed search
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
	cfg       Config // PR targets for the merge columns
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

func (m model) rows() []Row { return buildRows(m.tickets, m.filter, m.folded, m.collapsed, m.cfg) }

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
		if m.pick != nil { // a picker is already open; keep the one the user is in
			m.status = statusMsg{msg.action.Label + ": another picker was open; run it again", true}
			break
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

// pickEntry is a picker line: an option (choice is its index) or typed text (choice -1).
type pickEntry struct {
	label  string
	choice int
	text   string
}

// entries are the options containing the query, plus a use "<query>" entry when free text is allowed and no option is the query.
func (p picker) entries() []pickEntry {
	q := strings.TrimSpace(p.query)
	var out []pickEntry
	exact := false
	for i, o := range p.options {
		if strings.Contains(strings.ToLower(o), strings.ToLower(q)) {
			out = append(out, pickEntry{label: o, choice: i})
		}
		// "qa  ✓ 2 Dec" is exactly "qa": a label's text before two spaces is its name.
		exact = exact || strings.EqualFold(strings.SplitN(o, "  ", 2)[0], q)
	}
	if p.other && q != "" && !exact {
		out = append(out, pickEntry{label: fmt.Sprintf("use %q", q), choice: -1, text: q})
	}
	return out
}

// pickKey: typing filters, arrows or ctrl+j/k move, esc clears the search, then closes.
func (m model) pickKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := *m.pick
	es := p.entries()
	switch k.String() {
	case "down", "ctrl+j":
		p.cursor = min(p.cursor+1, len(es)-1)
	case "up", "ctrl+k":
		p.cursor = max(p.cursor-1, 0)
	case "enter":
		if len(es) == 0 {
			break
		}
		e := es[min(p.cursor, len(es)-1)]
		return m.choose(p.action, p.row, e.choice, e.text)
	case "esc":
		if p.query == "" {
			m.pick = nil
			return m, nil
		}
		p.query, p.cursor = "", 0
	default:
		if q := editText(p.query, k); q != p.query {
			p.query, p.cursor = q, 0
		}
	}
	m.pick = &p
	return m, nil
}

// popupKeys are the keys detailKey handles itself; every other key runs an action. withKeymap reads it too.
var popupKeys = map[string]bool{"j": true, "down": true, "k": true, "up": true, "g": true, "G": true,
	"c": true, "enter": true, " ": true, "esc": true, "q": true}

// detailKey: popup keys win; s (show-detail's key) closes; other action keys act on the popup's ticket.
func (m model) detailKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := *m.detail
	maxScroll := max(0, len(m.detailLines(d))-m.detailHeight())
	s := k.String()
	if !popupKeys[s] {
		if s == m.actionKey("show-detail") {
			m.detail = nil
			return m, nil
		}
		t := m.ticket(d.Key)
		if t == nil {
			m.status = statusMsg{d.Key + " is no longer listed", true}
			return m, nil
		}
		return m.act(Row{Group: t.Status, Ticket: t}, func(a Action) bool { return a.Key == s })
	}
	switch s {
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
	case "esc", "q":
		m.detail = nil
		return m, nil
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
		head += " " + statusStyle(t.StatusCategory).Render("["+t.Status+"]")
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
				edits = append(edits, func(t *Ticket) { t.Assignee, t.Mine, t.Away = u, mine, !mine })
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
		bold := lipgloss.NewStyle().Bold(true)
		section := func(title string, entries [][2]string, extra ...string) string {
			lines := []string{bold.Render(title)}
			for _, e := range entries {
				lines = append(lines, cyan.Render(fmt.Sprintf("%-12s", e[0]))+e[1])
			}
			return strings.Join(append(lines, extra...), "\n")
		}
		list := navHelp
		for _, a := range m.actions {
			on := "[ticket]"
			if a.On == OnBranch {
				on = "[branch]"
			}
			list = append(list, [2]string{a.Key, a.Label + " " + dim.Render(on)})
		}
		right := section("Picker", pickerHelp, "type to filter") + "\n\n" + section("Popup", [][2]string{
			{"j/k g/G", "scroll"},
			{"c/enter/spc", "fold/unfold comments"},
			{strings.TrimPrefix(m.actionKey("show-detail")+"/esc/q", "/"), "close"},
		}, "action keys act on the popup's ticket")
		body := lipgloss.JoinHorizontal(lipgloss.Top, section("List", list), "    ", right)
		return box.Render(body + "\n" + dim.Render("any key to close"))
	}
	if p := m.pick; p != nil {
		lines := []string{lipgloss.NewStyle().Bold(true).Render(p.title), green.Render("/" + p.query + "▏")}
		opts := p.entries()
		if len(opts) == 0 {
			lines = append(lines, dim.Render("  no match"))
		}
		// Window of options around the cursor; 6 lines go to the border, title, search, hint and status line.
		h := max(1, m.height-6)
		start := max(0, min(p.cursor-h/2, len(opts)-h))
		for i := start; i < min(start+h, len(opts)); i++ {
			o := opts[i].label
			if i == p.cursor {
				lines = append(lines, inverse.Render("> "+o))
			} else {
				lines = append(lines, "  "+o)
			}
		}
		lines = append(lines, dim.Render("type to filter · ↑/↓ move · enter choose · esc cancel"))
		return box.Render(strings.Join(lines, "\n")) + "\n" + m.statusLine()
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
			lines = append(lines, trunc.Render(m.rowLine(rows[i], i == sel)))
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
	var row Row
	if len(rows) > 0 {
		row = rows[sel]
	}
	lines = append(lines, filterLine, m.statusLine(), dim.Render(m.footer(row)))
	return strings.Join(lines, "\n")
}

// footer lists the actions valid on row, then fold and filter, cut from the right to fit; "? help" always stays.
func (m model) footer(row Row) string {
	var parts []string
	for _, a := range m.actions {
		if row.Ticket != nil && (a.On != OnBranch || len(row.Ticket.Branches) > 0) {
			parts = append(parts, a.Key+" "+a.Short)
		}
	}
	parts = append(parts, "space fold", "/ filter")
	width := m.width
	if width == 0 {
		width = 80
	}
	for {
		line := strings.Join(append(parts, "? help"), " · ")
		if lipgloss.Width(line) <= width || len(parts) == 0 {
			return line
		}
		parts = parts[:len(parts)-1]
	}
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

// mergeMark is what a merge column shows: ✓ merged (with the latest merge date), ◐ PR open, · nothing.
type mergeMark struct {
	sym  string
	when time.Time
}

// merged: ✓ in target's merge column; the one rule for mismatch, finished branches, the t order and @/! filters.
func merged(b *Branch, target string) bool { return branchMark(b, target).sym == "✓" }

// branchMark: an open PR wins over a merge, since it means more work is on its way to the target.
func branchMark(b *Branch, target string) mergeMark {
	mk := mergeMark{sym: "·"}
	for _, p := range b.PRs { // newest first (attachPRs)
		switch {
		case p.Target != target:
		case p.Status == "OPEN":
			return mergeMark{sym: "◐"}
		case p.Status == "MERGED" && mk.sym == "·":
			mk = mergeMark{"✓", p.Updated}
		}
	}
	return mk
}

// ticketMark combines a ticket's branches: ✓ when every branch is merged, ◐ when some are or a PR is open.
func ticketMark(t *Ticket, target string) mergeMark {
	all, some := len(t.Branches) > 0, false
	var when time.Time
	for i := range t.Branches {
		switch mk := branchMark(&t.Branches[i], target); mk.sym {
		case "✓":
			some = true
			if mk.when.After(when) {
				when = mk.when
			}
		case "◐":
			some, all = true, false
		default:
			all = false
		}
	}
	switch {
	case all:
		return mergeMark{"✓", when}
	case some:
		return mergeMark{sym: "◐"}
	}
	return mergeMark{sym: "·"}
}

func (mk mergeMark) text(dates bool) string {
	if dates && !mk.when.IsZero() {
		return mk.sym + " " + shortDate(mk.when)
	}
	return mk.sym
}

func (mk mergeMark) style() lipgloss.Style {
	switch mk.sym {
	case "✓":
		return green
	case "◐":
		return cyan
	}
	return dim
}

// shortDate fits a merge column: "2 Jan" this year, "Jan 06" before.
func shortDate(t time.Time) string {
	d := t.Local()
	if d.Year() == time.Now().Year() {
		return d.Format("2 Jan")
	}
	return d.Format("Jan 06")
}

// columns lays out the merge columns, one per PR target: the width left for the row's text, a column's width,
// and whether dates fit. Dates go first when the text would get narrower than 40 columns.
func (m model) columns() (left, col int, dates bool) {
	width := m.width
	if width == 0 {
		width = 80
	}
	ts := m.cfg.PRTargets
	if len(ts) == 0 {
		return width, 0, false
	}
	names := 1
	for _, t := range ts {
		names = max(names, lipgloss.Width(t))
	}
	col, dates = max(names, len("✓ 20 Dec")-2), true // ✓ is 3 bytes, 1 column
	if width-len(ts)*(col+2) < 40 {
		col, dates = names, false
	}
	return width - len(ts)*(col+2), col, dates
}

// cell is one column of a row: plain text for the inverse active row, styled text otherwise.
type cell struct{ plain, styled string }

// lay fits text into the left width and appends the columns, each two spaces after the last.
func (m model) lay(text cell, cells []cell, active bool) string {
	left, col, _ := m.columns()
	pad := func(s string, w int) string { return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s))) }
	line, styled := text.plain, text.styled
	if len(cells) > 0 {
		line, styled = pad(ansi.Truncate(line, left, "…"), left), pad(ansi.Truncate(styled, left, "…"), left)
		for _, c := range cells {
			line += "  " + pad(c.plain, col)
			styled += "  " + c.styled + strings.Repeat(" ", max(0, col-lipgloss.Width(c.plain)))
		}
	}
	if active {
		return inverse.Render(line)
	}
	return styled
}

func (m model) markCells(mark func(target string) mergeMark) []cell {
	_, _, dates := m.columns()
	var out []cell
	for _, t := range m.cfg.PRTargets {
		mk := mark(t)
		out = append(out, cell{mk.text(dates), mk.style().Render(mk.text(dates))})
	}
	return out
}

// rowLine renders a row; the active row is plain inverse text since nested colors would reset the inverse.
// A group title is a divider rule up to the merge columns, whose headers it carries, so sections stand apart.
func (m model) rowLine(r Row, active bool) string {
	if r.Ticket == nil {
		arrow := "▾"
		if r.Folded {
			arrow = "▸"
		}
		left, _, _ := m.columns()
		text := fmt.Sprintf("── %s %s (%d) ", arrow, r.Group, r.Count)
		text += strings.Repeat("─", max(0, left-lipgloss.Width(text)))
		style := statusStyle(r.Category).Bold(true)
		var heads []cell
		for _, t := range m.cfg.PRTargets {
			heads = append(heads, cell{t, style.Render(t)})
		}
		return m.lay(cell{text, style.Render(text)}, heads, active)
	}

	t, b := r.Ticket, r.Branch
	leaving := t.Away || t.Closed
	if b != nil {
		var plain, styled []string
		for _, p := range b.PRs {
			if slices.Contains(m.cfg.PRTargets, p.Target) {
				continue // shown in its column
			}
			label, style := prLabel(p)
			plain = append(plain, label)
			styled = append(styled, style.Render(label))
		}
		text := cell{"      " + b.Repo + " " + b.Name, "      " + magenta.Render(b.Repo) + " " + b.Name}
		if len(plain) > 0 {
			text.plain += "  " + strings.Join(plain, ", ")
			text.styled += "  " + strings.Join(styled, ", ")
		}
		if leaving || finished(b, m.cfg.PRTargets) {
			text.styled = dim.Render(text.plain)
		}
		return m.lay(text, m.markCells(func(target string) mergeMark { return branchMark(b, target) }), active)
	}

	var notes []string
	switch {
	case r.Folded:
		notes = append(notes, fmt.Sprintf("%d hidden", len(t.Branches)))
	case len(t.Branches) == 0 && t.BranchError != "":
		notes = append(notes, "branch lookup failed")
	case len(t.Branches) == 0:
		notes = append(notes, "no branch")
	}
	if target, ok := mismatch(t, m.cfg); ok {
		notes = append(notes, "⚠ not all in "+target)
	}
	switch {
	case t.Away && t.Assignee == nil:
		notes = append(notes, "unassigned")
	case t.Away:
		notes = append(notes, "→ "+t.Assignee.Name)
	}
	if leaving {
		notes = append(notes, "gone on refresh")
	}
	note := ""
	if len(notes) > 0 {
		note = " — " + strings.Join(notes, " · ")
	}
	if a := t.Assignee; a != nil && !t.Mine && !t.Away {
		note += "  " + a.Name
	}
	text := cell{"  " + t.Key + " [" + t.Status + "] " + t.Summary + note,
		"  " + keyStyle.Render(t.Key) + " " + statusStyle(t.StatusCategory).Render("["+t.Status+"]") + " " + t.Summary + dim.Render(note)}
	if leaving {
		text.styled = dim.Render(text.plain)
	}
	var cells []cell
	if len(t.Branches) > 0 {
		cells = m.markCells(func(target string) mergeMark { return ticketMark(t, target) })
	}
	return m.lay(text, cells, active)
}
