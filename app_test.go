package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// send feeds msg to the model and runs resulting commands synchronously.
func send(m tea.Model, msg tea.Msg) tea.Model {
	for msg != nil {
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		if cmd == nil {
			break
		}
		msg = cmd()
	}
	return m
}

func press(m tea.Model, keys ...string) tea.Model {
	special := map[string]tea.KeyType{"esc": tea.KeyEsc, "enter": tea.KeyEnter, "space": tea.KeySpace, "left": tea.KeyLeft,
		"up": tea.KeyUp, "down": tea.KeyDown, "backspace": tea.KeyBackspace}
	for _, k := range keys {
		if t, ok := special[k]; ok {
			m = send(m, tea.KeyMsg{Type: t})
		} else {
			m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		}
	}
	return m
}

func setup(t *testing.T) (tea.Model, *[]string) {
	copied := &[]string{}
	copy := func(s string) error { *copied = append(*copied, s); return nil }
	m := newModel(func() ([]Ticket, error) { return fixtureTickets(), nil }, []Action{copyBranch(copy)})
	return send(m, m.Init()()), copied
}

func TestAppRendersTree(t *testing.T) {
	m, _ := setup(t)
	out := m.View()
	for _, s := range []string{"── ▾ In Progress (1) ──", "── ▾ Blocked (1) ──", "A-1", "[Blocked]", "feature/A-1-login", "no branch"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in\n%s", s, out)
		}
	}
}

func TestAppCopiesBranchUnderCursor(t *testing.T) {
	m, copied := setup(t)
	m = press(m, "j", "j", "j", "y")
	if len(*copied) != 1 || (*copied)[0] != "A-1-api" {
		t.Errorf("copied %v", *copied)
	}
	if !strings.Contains(m.View(), "copied A-1-api") {
		t.Errorf("status missing:\n%s", m.View())
	}
}

func TestAppCopyBranchAsksWhichBranch(t *testing.T) {
	ts := append(fixtureTickets(), Ticket{Key: "C-3", Status: "Blocked", Branches: []Branch{{Name: "C-3-only", Repo: "web"}}})
	m := newModel(func() ([]Ticket, error) { return ts, nil }, nil)
	copied := &[]string{}
	m.actions = []Action{copyBranch(func(s string) error { *copied = append(*copied, s); return nil })}
	var tm tea.Model = send(m, m.Init()())
	if out := press(tm, "j", "y").View(); !strings.Contains(out, "Branch for A-1") || len(*copied) != 0 {
		t.Fatalf("ticket with two branches should ask: %v\n%s", *copied, out)
	}
	press(tm, "j", "y", "down", "enter")
	press(tm, "G", "y")
	if strings.Join(*copied, "|") != "A-1-api|C-3-only" {
		t.Errorf("copied %v", *copied)
	}
	if out := press(tm, "G", "k", "k", "y").View(); !strings.Contains(out, "copy branch failed: B-2 has no branch") {
		t.Errorf("no-branch error missing:\n%s", out)
	}
}

func TestAppActionOnGroupTitle(t *testing.T) {
	m, copied := setup(t)
	if out := press(m, "y").View(); len(*copied) != 0 || !strings.Contains(out, "select a ticket first") {
		t.Errorf("copied %v\n%s", *copied, out)
	}
	if out := press(m, "x").View(); strings.Contains(out, "select a ticket first") {
		t.Errorf("unbound key should stay silent:\n%s", out)
	}
}

func TestAppCursorFollowsRow(t *testing.T) {
	loads := 0
	load := func() ([]Ticket, error) {
		loads++
		ts := fixtureTickets()
		if loads > 1 { // B-2 moves to the top group, above A-1
			ts[1].Status = "In Progress"
			ts[0], ts[1] = ts[1], ts[0]
		}
		return ts, nil
	}
	copied := &[]string{}
	rec := func(s string) error { *copied = append(*copied, s); return nil }
	m := newModel(load, []Action{copyTicket("https://x", rec), copyBranch(rec)})
	var tm tea.Model = send(m, m.Init()())

	press(tm, "G", "r", "Y", "down", "enter")
	// filter hides the rows above the cursor
	press(tm, "j", "j", "j", "/", "a", "p", "i", "enter", "y")
	// filter hides the selected branch: the cursor falls back to its ticket
	press(tm, "j", "j", "j", "/", "f", "e", "a", "t", "enter", "Y", "down", "enter")
	if strings.Join(*copied, "|") != "https://x/browse/B-2|A-1-api|https://x/browse/A-1" {
		t.Errorf("copied %v", *copied)
	}
}

func TestAppFilterAndClear(t *testing.T) {
	m, _ := setup(t)
	m = press(m, "/", "c", "a", "r", "t")
	if strings.Contains(m.View(), "A-1") {
		t.Errorf("filter kept A-1:\n%s", m.View())
	}
	m = press(m, "esc")
	if !strings.Contains(m.View(), "A-1") {
		t.Errorf("clear lost A-1:\n%s", m.View())
	}
}

func TestAppShowsLoadError(t *testing.T) {
	m := newModel(func() ([]Ticket, error) { return nil, errors.New("Jira rejected credentials (401)") }, nil)
	out := send(m, m.Init()()).View()
	if !strings.Contains(out, "Jira rejected credentials (401)") {
		t.Errorf("error missing:\n%s", out)
	}
}

func TestAppFoldsGroups(t *testing.T) {
	m, _ := setup(t)
	m = press(m, "space")
	if out := m.View(); strings.Contains(out, "A-1") || !strings.Contains(out, "▸ In Progress (1)") {
		t.Errorf("space on title should fold:\n%s", out)
	}
	m = press(m, "space")
	if !strings.Contains(m.View(), "feature/A-1-login") {
		t.Errorf("space should unfold:\n%s", m.View())
	}
}

func TestAppTreeKeys(t *testing.T) {
	m, copied := setup(t)
	// branch row: h goes to the ticket, then hides its branches, then goes to the title, then folds the group
	m = press(m, "j", "j", "j", "h", "h")
	if out := m.View(); !strings.Contains(out, "2 hidden") {
		t.Fatalf("second h should hide the ticket's branches:\n%s", out)
	}
	m = press(m, "h", "h")
	if out := m.View(); strings.Contains(out, "A-1") || !strings.Contains(out, "▸ In Progress (1)") {
		t.Fatalf("h on the title should fold:\n%s", out)
	}
	// l mirrors it: unfold, step to the ticket, show branches, step to the first branch
	m = press(m, "l", "l", "l")
	if out := m.View(); !strings.Contains(out, "A-1-api") {
		t.Fatalf("l on a ticket should show branches:\n%s", out)
	}
	press(m, "l", "y")
	if strings.Join(*copied, "|") != "feature/A-1-login" {
		t.Errorf("cursor should end on the first branch: %v", *copied)
	}
}

func TestAppFoldSurvivesRefreshAndFilter(t *testing.T) {
	m, _ := setup(t)
	m = press(m, "space", "r")
	if strings.Contains(m.View(), "A-1") {
		t.Errorf("fold lost on refresh:\n%s", m.View())
	}
	m = press(m, "/", "a", "p", "i", "enter")
	if !strings.Contains(m.View(), "A-1-api") {
		t.Errorf("filter should unfold:\n%s", m.View())
	}
	m = press(m, "esc")
	if strings.Contains(m.View(), "A-1") {
		t.Errorf("esc should restore fold:\n%s", m.View())
	}
}

func TestAppShowsMergeInfo(t *testing.T) {
	ts := fixtureTickets()
	ts[0].Branches[0].PRs = []PR{{Status: "MERGED", Target: "develop"}, {Status: "OPEN", Target: "main"}}
	ts[0].PRError = "pr boom"
	m := newModel(func() ([]Ticket, error) { return ts, nil }, nil)
	out := send(m, m.Init()()).View()
	for _, s := range []string{"feature/A-1-login  merged → develop, PR open → main", "pull request lookup failed for A-1: pr boom"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in\n%s", s, out)
		}
	}
}

func TestAppMergeColumns(t *testing.T) {
	day := time.Date(time.Now().Year(), 12, 2, 12, 0, 0, 0, time.Local)
	ts := fixtureTickets()
	ts[0].Branches[0].PRs = []PR{{Status: "MERGED", Target: "qa", Updated: day}, {Status: "OPEN", Target: "uat"}, {Status: "MERGED", Target: "develop"}}
	ts[0].Branches[1].PRs = []PR{{Status: "MERGED", Target: "qa", Updated: day.AddDate(0, 0, -1)}}
	m := newModel(func() ([]Ticket, error) { return ts, nil }, nil)
	m.cfg.PRTargets = []string{"master", "uat", "qa"}
	loaded := send(m, m.Init()())
	out := send(loaded, tea.WindowSizeMsg{Width: 100, Height: 24}).View()
	lines := strings.Split(out, "\n")
	col := func(line, s string) int { return lipgloss.Width(line[:max(0, strings.Index(line, s))]) }
	title, ticket, branch := lines[0], lines[1], lines[2]
	if !strings.Contains(title, "master") || !strings.Contains(branch, "merged → develop") {
		t.Fatalf("headers or extra PR missing:\n%s", out)
	}
	if col(branch, "✓ 2 Dec") != col(title, "qa") || col(branch, "◐") != col(title, "uat") || col(branch, "·") != col(title, "master") {
		t.Errorf("branch marks should sit under their targets:\n%s", out)
	}
	if col(ticket, "✓ 2 Dec") != col(title, "qa") || col(ticket, "◐") != col(title, "uat") {
		t.Errorf("ticket row should combine its branches:\n%s", out)
	}
	narrow := send(loaded, tea.WindowSizeMsg{Width: 60, Height: 24}).View()
	if strings.Contains(narrow, "2 Dec") || !strings.Contains(narrow, "✓") {
		t.Errorf("narrow terminal should drop dates first:\n%s", narrow)
	}
}

func TestAppMismatchMark(t *testing.T) {
	ts := append(fixtureTickets(), Ticket{Key: "C-3", Status: "In Progress", StatusCategory: "indeterminate"})
	ts[0].Branches[0].PRs = []PR{{Status: "MERGED", Target: "qa"}}
	ts[0].Branches[1].PRs = []PR{{Status: "OPEN", Target: "qa"}}
	view := func(ts []Ticket) string {
		m := newModel(func() ([]Ticket, error) { return ts, nil }, nil)
		m.cfg = Config{PRTargets: []string{"master", "qa"}, StatusTargets: map[string]string{"In Progress": "qa"}}
		return send(m, m.Init()()).View()
	}
	out := view(ts)
	if !strings.Contains(out, "Login page — ⚠ not all in qa") || strings.Contains(out, "C-3 [In Progress]  — ⚠") || strings.Count(out, "⚠") != 1 {
		t.Errorf("A-1 alone should be marked:\n%s", out)
	}
	ts[0].Branches[1].PRs = []PR{{Status: "MERGED", Target: "qa"}}
	if out := view(ts); strings.Contains(out, "⚠") {
		t.Errorf("all merged: no mark:\n%s", out)
	}
}

func setupActions(t *testing.T, ts []Ticket) (tea.Model, *[]string) {
	got := &[]string{}
	rec := func(s string) error { *got = append(*got, s); return nil }
	actions := []Action{
		openBitbucket(rec),
		copyTicket("https://x.atlassian.net", rec),
		copyBranch(rec),
	}
	m := newModel(func() ([]Ticket, error) { return ts, nil }, actions)
	return send(m, m.Init()()), got
}

func TestAppPickerChoosesBranchToOpen(t *testing.T) {
	m, opened := setupActions(t, fixtureTickets())
	m = press(m, "j", "b")
	if out := m.View(); !strings.Contains(out, "Branch for A-1") || !strings.Contains(out, "> web feature/A-1-login") {
		t.Fatalf("picker missing:\n%s", out)
	}
	m = press(m, "down", "enter")
	if len(*opened) != 1 || (*opened)[0] != "https://bitbucket.org/api/branch/A-1-api" {
		t.Errorf("opened %v", *opened)
	}
	if !strings.Contains(m.View(), "opened https://bitbucket.org/api/branch/A-1-api") {
		t.Errorf("status missing:\n%s", m.View())
	}
}

func TestAppPickerCancels(t *testing.T) {
	m, opened := setupActions(t, fixtureTickets())
	m = press(m, "j", "b", "esc")
	if out := m.View(); len(*opened) != 0 || strings.Contains(out, "Branch for") || !strings.Contains(out, "A-1") {
		t.Errorf("esc should cancel and keep the app running: %v\n%s", *opened, out)
	}
}

func TestAppPickerTypeToSearch(t *testing.T) {
	m, opened := setupActions(t, fixtureTickets())
	m = press(m, "j", "b", "A", "P", "I")
	if out := m.View(); !strings.Contains(out, "> api A-1-api") || strings.Contains(out, "feature/A-1-login") || !strings.Contains(out, "/API▏") {
		t.Fatalf("typing should filter:\n%s", out)
	}
	m = press(m, "esc")
	if out := m.View(); !strings.Contains(out, "feature/A-1-login") || !strings.Contains(out, "Branch for") {
		t.Fatalf("first esc should clear the search only:\n%s", out)
	}
	press(m, "q", "backspace", "a", "p", "enter")
	if strings.Join(*opened, "|") != "https://bitbucket.org/api/branch/A-1-api" {
		t.Errorf("q should type, and the filtered choice should map to its branch: %v", *opened)
	}
}

func TestAppPickerMovesUp(t *testing.T) {
	m, opened := setupActions(t, fixtureTickets())
	press(m, "j", "b", "down", "up", "enter")
	if len(*opened) != 1 || (*opened)[0] != "https://bitbucket.org/web/branch/feature/A-1-login" {
		t.Errorf("opened %v", *opened)
	}
}

func TestAppHelpSections(t *testing.T) {
	m, _ := setupActions(t, fixtureTickets())
	mm := m.(model)
	mm.actions, _ = withKeymap(append(mm.actions, showDetail(nil)), map[string]string{"copy-branch": "c"})
	out := press(mm, "?").View()
	for _, s := range []string{"List", "Picker", "Popup", "c           copy branch [branch]", "Y           copy ticket key, URL or key and summary [ticket]", "type to filter", "s/esc/q"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in\n%s", s, out)
		}
	}
}

func TestAppFooterFollowsRow(t *testing.T) {
	m, _ := setupActions(t, fixtureTickets())
	m = send(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	footer := func(m tea.Model) string { lines := strings.Split(m.View(), "\n"); return lines[len(lines)-1] }
	for keys, want := range map[string]string{
		"":  "space fold · / filter · ? help",
		"j": "b view · Y copy · y branch · space fold · / filter · ? help",
		"G": "Y copy · space fold · / filter · ? help",
	} {
		if got := footer(press(m, strings.Fields(keys)...)); got != want {
			t.Errorf("%q: footer %q, want %q", keys, got, want)
		}
	}
	if got := footer(press(send(m, tea.WindowSizeMsg{Width: 30, Height: 24}), "j")); got != "b view · Y copy · ? help" {
		t.Errorf("narrow footer %q", got)
	}
}

func TestAppClearsStaleBusyRefusal(t *testing.T) {
	m, _ := setupActions(t, fixtureTickets())
	mm := press(m, "j").(model)
	mm.busy, mm.status = true, busyStatus
	if out := send(mm, doneMsg{}).View(); strings.Contains(out, "busy:") {
		t.Errorf("busy refusal should clear:\n%s", out)
	}
	mm.status = statusMsg{"keep me", true}
	if out := send(mm, doneMsg{}).View(); !strings.Contains(out, "keep me") {
		t.Errorf("other status should stay:\n%s", out)
	}
}

func TestAppOpenBranchRowSkipsPicker(t *testing.T) {
	ts := fixtureTickets()
	ts[0].Branches[0].PRs = []PR{{Status: "OPEN", URL: "https://bb/pr/1"}}
	m, opened := setupActions(t, ts)
	press(m, "j", "j", "b")
	if len(*opened) != 1 || (*opened)[0] != "https://bb/pr/1" {
		t.Errorf("opened %v", *opened)
	}
}

func TestAppOpenNoBranch(t *testing.T) {
	m, _ := setupActions(t, fixtureTickets())
	m = press(m, "G", "b")
	if !strings.Contains(m.View(), "view in Bitbucket failed: B-2 has no branch") {
		t.Errorf("status missing:\n%s", m.View())
	}
}

func TestAppCopyTicketMenu(t *testing.T) {
	m, copied := setupActions(t, fixtureTickets())
	m = press(m, "j", "j", "Y")
	if out := m.View(); !strings.Contains(out, "Copy A-1") || !strings.Contains(out, "> A-1") || !strings.Contains(out, "A-1 Login page") {
		t.Fatalf("copy menu missing:\n%s", out)
	}
	press(m, "enter")
	press(m, "down", "enter")
	press(m, "down", "down", "enter")
	if strings.Join(*copied, "|") != "A-1|https://x.atlassian.net/browse/A-1|A-1 Login page" {
		t.Errorf("copied %v", *copied)
	}
}

func TestAppRefusesUnsafeActionWhileBusy(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	mm := m.(model)
	mm.busy = true
	out := press(mm, "j", "t").View()
	if len(*got) != 0 || strings.Contains(out, "Transition A-1") || !strings.Contains(out, "busy: wait for the current action") {
		t.Errorf("got %v\n%s", *got, out)
	}
}

func TestAppSafeActionRunsWhileBusy(t *testing.T) {
	copied := &[]string{}
	rec := func(s string) error { *copied = append(*copied, s); return nil }
	d := Detail{Key: "A-1", Description: "the description"}
	var m tea.Model = newModel(func() ([]Ticket, error) { return fixtureTickets(), nil }, []Action{showDetail(func(string) (Detail, error) { return d, nil }), copyTicket("https://x.atlassian.net", rec)})
	m = press(send(m, m.Init()()), "j")
	// Update without running the command, so the detail fetch is still in flight.
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if !strings.Contains(m.View(), "working…") {
		t.Errorf("working status missing:\n%s", m.View())
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if !strings.Contains(m.View(), "busy: wait for the current action") {
		t.Errorf("second unsafe action not refused:\n%s", m.View())
	}
	m = press(m, "Y", "down", "enter")
	if strings.Join(*copied, "|") != "https://x.atlassian.net/browse/A-1" || !m.(model).busy {
		t.Errorf("safe action should run and keep the lock: %v busy=%v", *copied, m.(model).busy)
	}
	if m = send(m, cmd()); !strings.Contains(m.View(), "the description") || m.(model).busy {
		t.Errorf("fetch should finish and unlock:\n%s", m.View())
	}
}

func TestAppPickerScrollsWithCursor(t *testing.T) {
	ts := fixtureTickets()
	for i := range 20 {
		ts[0].Branches = append(ts[0].Branches, Branch{Name: fmt.Sprintf("extra-%02d", i), Repo: "web"})
	}
	m, _ := setupActions(t, ts)
	m = send(m, tea.WindowSizeMsg{Width: 80, Height: 10})
	m = press(m, "j", "b")
	if out := m.View(); strings.Contains(out, "extra-19") || !strings.Contains(out, "esc cancel") {
		t.Errorf("picker should fit the screen:\n%s", out)
	}
	for range 21 {
		m = press(m, "down")
	}
	if out := m.View(); !strings.Contains(out, "> web extra-19") || strings.Contains(out, "feature/A-1-login") || strings.Contains(out, "▾") {
		t.Errorf("picker should scroll to the cursor:\n%s", out)
	}
}

func TestBitbucketURLOrder(t *testing.T) {
	b := &Branch{Name: "x", Repo: "r", URL: "https://b/branch", PRs: []PR{{Status: "MERGED", URL: "https://b/merged"}, {Status: "OPEN", URL: "https://b/open"}}}
	for _, want := range []string{"https://b/open", "https://b/merged", "https://b/branch", "https://bitbucket.org/r/branch/x"} {
		if got, _ := bitbucketURL(b); got != want {
			t.Errorf("got %q want %q", got, want)
		}
		switch want {
		case "https://b/open":
			b.PRs = b.PRs[:1]
		case "https://b/merged":
			b.PRs = nil
		case "https://b/branch":
			b.URL = ""
		}
	}
	if _, err := bitbucketURL(&Branch{Name: "x", Repo: "?"}); err == nil {
		t.Error("unknown repo should fail")
	}
	if got, _ := bitbucketURL(&Branch{Name: "x", Repo: "r", URL: "http://bb.local/x"}); got != "http://bb.local/x" {
		t.Errorf("http link should be kept: %q", got)
	}
	b = &Branch{Name: "bugfix/fix#12?x", Repo: "r", URL: "file:///etc/passwd", PRs: []PR{{Status: "OPEN", URL: `C:\x.exe`}}}
	if got, _ := bitbucketURL(b); got != "https://bitbucket.org/r/branch/bugfix/fix%2312%3Fx" {
		t.Errorf("non-https links should be skipped and the name escaped: %q", got)
	}
}

func TestAppDetailPopupFoldsComments(t *testing.T) {
	d := Detail{Key: "A-1", Summary: "Login", Description: "the description",
		Comments: []Comment{{Author: "Bob", Created: "2026-11-20T10:05:00.000+0000", Body: "looks good"}}}
	var asked string
	fetch := func(key string) (Detail, error) { asked = key; return d, nil }
	m := newModel(func() ([]Ticket, error) { return fixtureTickets(), nil }, []Action{showDetail(fetch)})
	m2 := press(send(m, m.Init()()), "j", "enter")
	out := m2.View()
	if asked != "A-1" || !strings.Contains(out, "the description") || !strings.Contains(out, "▸ Comments (1)") || strings.Contains(out, "looks good") {
		t.Fatalf("asked %q, popup:\n%s", asked, out)
	}
	if out := press(m2, "j", "s").View(); strings.Contains(out, "the description") {
		t.Errorf("s should close the popup:\n%s", out)
	}
	out = press(m2, "enter").View()
	if !strings.Contains(out, "▾ Comments (1)") || !strings.Contains(out, "Bob 2026-11-20 10:05") || !strings.Contains(out, "looks good") {
		t.Errorf("comments not shown:\n%s", out)
	}
	if out := press(m2, "esc").View(); strings.Contains(out, "the description") {
		t.Errorf("popup not closed:\n%s", out)
	}
}

func TestAppDetailPopupRunsActions(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	mm := m.(model)
	mm.actions = append(mm.actions, showDetail(func(string) (Detail, error) {
		return Detail{Key: "A-1", Summary: "Login page", Description: "the description"}, nil
	}))
	m = press(mm, "j", "enter")
	if out := m.View(); !strings.Contains(out, "A-1 [In Progress] Login page") || !strings.Contains(out, "t a p") {
		t.Fatalf("popup title or action keys missing:\n%s", out)
	}
	m = press(m, "t")
	if !strings.Contains(m.View(), "Transition A-1") {
		t.Fatalf("t in the popup should open the picker:\n%s", m.View())
	}
	out := press(m, "enter").View()
	if strings.Join(*got, "|") != "transition A-1 11" || !strings.Contains(out, "the description") || !strings.Contains(out, "A-1 [In Review] Login page") {
		t.Errorf("popup should stay open with the new status: %v\n%s", *got, out)
	}
}

func TestAppDetailPopupScrollsAndSurvivesResize(t *testing.T) {
	d := Detail{Key: "A-1", Description: strings.Repeat("lorem ipsum dolor ", 60) + "THE-END"}
	m := newModel(func() ([]Ticket, error) { return fixtureTickets(), nil }, []Action{showDetail(func(string) (Detail, error) { return d, nil })})
	m2 := send(send(m, m.Init()()), tea.WindowSizeMsg{Width: 30, Height: 10})
	m2 = press(m2, "j", "s", "G")
	if out := m2.View(); !strings.Contains(out, "THE-END") || !strings.Contains(out, "▸ Comments (0)") {
		t.Errorf("G did not reach the end:\n%s", out)
	}
	m2 = send(m2, tea.WindowSizeMsg{Width: 140, Height: 10})
	if out := m2.View(); !strings.Contains(out, "THE-END") {
		t.Errorf("after resize:\n%s", out)
	}
}

func TestAppDetailFetchErrorShowsStatus(t *testing.T) {
	m := newModel(func() ([]Ticket, error) { return fixtureTickets(), nil }, []Action{showDetail(func(string) (Detail, error) { return Detail{}, errors.New("Jira 404") })})
	out := press(send(m, m.Init()()), "j", "s").View()
	if !strings.Contains(out, "show description and comments failed: Jira 404") || strings.Contains(out, "Comments (") {
		t.Errorf("error not shown:\n%s", out)
	}
}

func setupTicketActions(t *testing.T, ts []Ticket) (tea.Model, *[]string) {
	got := &[]string{}
	rec := func(s string) error { *got = append(*got, s); return nil }
	list := func(key string) ([]Transition, error) {
		return []Transition{{ID: "11", Name: "Review", To: "In Review"}, {ID: "21", Name: "Reopen", To: "To Do"},
			{ID: "22", Name: "Back", To: "To Do"}, {ID: "31", Name: "Close", To: "Done", NeedsFields: true},
			{ID: "41", Name: "Finish", To: "Done", ToCategory: "done"}}, nil
	}
	apply := func(key, id string) error { *got = append(*got, "transition "+key+" "+id); return nil }
	users := func(key string) ([]User, error) { return []User{{AccountID: "u1", Name: "Ann"}}, nil }
	me := func() (string, error) { return "me-id", nil }
	assign := func(key, id string) error { *got = append(*got, "assign "+key+" "+id); return nil }
	actions := []Action{
		transitionTicket("https://x.atlassian.net", map[string]string{"Done": "qa"}, list, apply, rec),
		assignTicket(users, me, assign),
		openPR([]string{"master", "uat", "qa"}, rec),
	}
	m := newModel(func() ([]Ticket, error) { return ts, nil }, actions)
	return send(m, m.Init()()), got
}

func TestAppTransitionUpdatesRow(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	m = press(m, "j", "t")
	out := m.View()
	for _, s := range []string{"Transition A-1 [In Progress]", "> In Review", "Reopen → To Do", "Back → To Do", "Close → Done", "Finish → Done"} {
		if !strings.Contains(out, s) {
			t.Fatalf("missing %q in\n%s", s, out)
		}
	}
	out = press(m, "enter").View()
	if strings.Join(*got, "|") != "transition A-1 11" || !strings.Contains(out, "A-1 → In Review") || !strings.Contains(out, "[In Review]") {
		t.Errorf("got %v\n%s", *got, out)
	}
}

func TestAppTransitionMatchingMergesFirst(t *testing.T) {
	ts := fixtureTickets()
	ts[0].Branches[0].PRs = []PR{{Status: "MERGED", Target: "qa"}}
	m, _ := setupTicketActions(t, ts)
	if out := press(m, "j", "t").View(); !strings.Contains(out, "> In Review") {
		t.Errorf("one branch unmerged: order unchanged:\n%s", out)
	}
	ts[0].Branches[1].PRs = []PR{{Status: "MERGED", Target: "qa"}}
	m, got := setupTicketActions(t, ts)
	if out := press(m, "j", "t").View(); !strings.Contains(out, "> Close → Done\n") && !strings.Contains(out, "> Close → Done ") || strings.Index(out, "Finish → Done") > strings.Index(out, "In Review") {
		t.Errorf("transitions into Done should lead:\n%s", out)
	}
	press(m, "j", "t", "down", "enter")
	if strings.Join(*got, "|") != "transition A-1 41" {
		t.Errorf("the chosen label should run its own transition: %v", *got)
	}
}

func TestAppTransitionNeedingFieldsOpensBrowser(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	out := press(m, "j", "t", "down", "down", "down", "enter").View()
	if strings.Join(*got, "|") != "https://x.atlassian.net/browse/A-1" || !strings.Contains(out, `A-1: "Close" needs fields, opened in browser`) || !strings.Contains(out, "[In Progress]") {
		t.Errorf("got %v\n%s", *got, out)
	}
}

func TestAppTicketLeavingListStaysDimmed(t *testing.T) {
	m, _ := setupTicketActions(t, fixtureTickets())
	out := press(m, "j", "t", "fin", "enter").View()
	if !strings.Contains(out, "── ▾ Done (1)") || !strings.Contains(out, "A-1 [Done] Login page — gone on refresh") {
		t.Errorf("done ticket should move and dim:\n%s", out)
	}
	for _, c := range []struct {
		keys []string
		note string
	}{
		{[]string{"down", "enter"}, "Login page — unassigned · gone on refresh"},
		{[]string{"ann", "enter"}, "Login page — → Ann · gone on refresh"},
		{[]string{"enter"}, ""},
	} {
		m, _ := setupTicketActions(t, fixtureTickets())
		out := press(m, append([]string{"j", "a"}, c.keys...)...).View()
		if c.note == "" && strings.Contains(out, "gone on refresh") || c.note != "" && !strings.Contains(out, c.note) {
			t.Errorf("want %q:\n%s", c.note, out)
		}
		if out := press(m, append(append([]string{"j", "a"}, c.keys...), "r")...).View(); strings.Contains(out, "gone on refresh") {
			t.Errorf("refresh should clear the note:\n%s", out)
		}
	}
}

func TestAppShowsOtherAssignee(t *testing.T) {
	ts := fixtureTickets()
	ts[0].Assignee = &User{"u1", "Ann"}
	ts[1].Assignee, ts[1].Mine = &User{"me-id", "Me Myself"}, true
	m := newModel(func() ([]Ticket, error) { return ts, nil }, nil)
	out := send(m, m.Init()()).View()
	if !strings.Contains(out, "Login page  Ann") || strings.Contains(out, "Me Myself") {
		t.Errorf("only someone else's name should show:\n%s", out)
	}
}

func TestAppAssignPickerShowsCurrentAssignee(t *testing.T) {
	for _, c := range []struct {
		assignee *User
		mine     bool
		title    string
		toMe     bool
	}{
		{nil, false, "Assign A-1 (now: unassigned)", true},
		{&User{"u1", "Ann"}, false, "Assign A-1 (now: Ann)", true},
		{&User{"me-id", "Me Myself"}, true, "Assign A-1 (now: Me Myself)", false},
	} {
		ts := fixtureTickets()
		ts[0].Assignee, ts[0].Mine = c.assignee, c.mine
		m, got := setupTicketActions(t, ts)
		m = press(m, "j", "a")
		out := m.View()
		if !strings.Contains(out, c.title) || strings.Contains(out, "Assign to me") != c.toMe {
			t.Errorf("want %q, assign to me %v:\n%s", c.title, c.toMe, out)
		}
		if !c.toMe {
			press(m, "enter")
			if strings.Join(*got, "|") != "assign A-1 " {
				t.Errorf("first option should unassign: %v", *got)
			}
		}
	}
}

func TestAppAssign(t *testing.T) {
	for _, c := range []struct {
		keys       []string
		want, note string
	}{
		{nil, "assign A-1 me-id", "A-1 → me"},
		{[]string{"down"}, "assign A-1 ", "A-1 unassigned"},
		{[]string{"down", "down"}, "assign A-1 u1", "A-1 → Ann"},
	} {
		m, got := setupTicketActions(t, fixtureTickets())
		m = press(m, "j", "a")
		if out := m.View(); !strings.Contains(out, "Assign A-1") || !strings.Contains(out, "Ann") {
			t.Fatalf("picker missing:\n%s", out)
		}
		out := press(m, append(c.keys, "enter")...).View()
		if strings.Join(*got, "|") != c.want || !strings.Contains(out, c.note) {
			t.Errorf("got %v\n%s", *got, out)
		}
	}
}

func TestAppOpenPRChainsBranchAndTargetPickers(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	m = press(m, "j", "p")
	if !strings.Contains(m.View(), "Branch for A-1") {
		t.Fatalf("branch picker missing:\n%s", m.View())
	}
	m = press(m, "enter")
	if out := m.View(); !strings.Contains(out, "Target branch for feature/A-1-login") || !strings.Contains(out, "master") {
		t.Fatalf("target picker missing:\n%s", out)
	}
	out := press(m, "down", "enter").View()
	want := "https://bitbucket.org/web/pull-requests/new?dest=uat&source=feature%2FA-1-login"
	if strings.Join(*got, "|") != want || !strings.Contains(out, "opened "+want) {
		t.Errorf("got %v\n%s", *got, out)
	}
}

func TestAppOpenPRTypedTarget(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	m = press(m, "j", "j", "p", "q", "a")
	if out := m.View(); !strings.Contains(out, "> qa") || strings.Contains(out, "use \"qa\"") {
		t.Fatalf("an exact match needs no typed entry:\n%s", out)
	}
	m = press(m, "space", "r", "e", "l", "x", "backspace")
	if out := m.View(); !strings.Contains(out, "> use \"qa rel\"") || strings.Contains(out, "uat") {
		t.Fatalf("typed entry missing:\n%s", out)
	}
	m = press(m, "backspace", "backspace", "backspace", "backspace", "backspace", "backspace")
	press(m, "r", "e", "l", "/", "1", "enter")
	if strings.Join(*got, "|") != "https://bitbucket.org/web/pull-requests/new?dest=rel%2F1&source=feature%2FA-1-login" {
		t.Errorf("got %v", *got)
	}
}

func TestAppOpenPRPickerShowsMarks(t *testing.T) {
	ts := fixtureTickets()
	ts[0].Branches[0].PRs = []PR{{Status: "MERGED", Target: "qa", Updated: time.Date(time.Now().Year(), 12, 2, 12, 0, 0, 0, time.Local)}, {Status: "OPEN", Target: "uat"}}
	m, got := setupTicketActions(t, ts)
	m = press(m, "j", "j", "p")
	if out := m.View(); !strings.Contains(out, "qa      ✓ 2 Dec") || !strings.Contains(out, "uat     ◐") || !strings.Contains(out, "> master\n") && !strings.Contains(out, "> master ") {
		t.Fatalf("marks missing:\n%s", out)
	}
	if out := press(m, "q", "a").View(); strings.Contains(out, "use \"qa\"") {
		t.Errorf("a marked option still matches its target exactly:\n%s", out)
	}
	press(m, "q", "a", "enter")
	if !strings.Contains(strings.Join(*got, "|"), "dest=qa") {
		t.Errorf("got %v", *got)
	}
}

func TestAppOpenPRPrefersOpenPR(t *testing.T) {
	ts := fixtureTickets()
	ts[0].Branches[0].PRs = []PR{{Status: "OPEN", Target: "qa", URL: "https://bb/pr/9"}, {Status: "MERGED", Target: "master", URL: "https://bb/pr/1"}}
	m, got := setupTicketActions(t, ts)
	press(m, "j", "j", "p", "down", "down", "enter")
	if strings.Join(*got, "|") != "https://bb/pr/9" {
		t.Errorf("got %v", *got)
	}
	m, got = setupTicketActions(t, ts)
	press(m, "j", "j", "p", "enter")
	if !strings.Contains(strings.Join(*got, "|"), "/pull-requests/new?dest=master") {
		t.Errorf("merged PR should not be reused: %v", *got)
	}
}

func TestWithKeymapRejectsBadBindings(t *testing.T) {
	as := []Action{copyBranch(nil), copyTicket("", nil)}
	for keymap, want := range map[string]string{
		`{"copy-brnach":"c"}`:                 `unknown action "copy-brnach" (known: copy-branch, copy-ticket)`,
		`{"copy-branch":"j"}`:                 `copy-branch: "j" is a navigation key`,
		`{"copy-branch":"Y"}`:                 `copy-branch and copy-ticket are both bound to "Y"`,
		`{"copy-branch":"",  "copy-url":"y"}`: `copy-branch and copy-ticket are both bound to "y"`,
	} {
		var km map[string]string
		json.Unmarshal([]byte(keymap), &km)
		if _, err := withKeymap(as, km); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", keymap, err)
		}
	}
}

func TestWithKeymapKeepsOldCopyURLName(t *testing.T) {
	as, err := withKeymap([]Action{copyTicket("", nil)}, map[string]string{"copy-url": "c"})
	if err != nil || as[0].Key != "c" {
		t.Errorf("copy-url should rebind copy-ticket: %v %v", as, err)
	}
	_, err = withKeymap([]Action{copyTicket("", nil)}, map[string]string{"copy-url": "c", "copy-ticket": "x"})
	if err == nil || !strings.Contains(err.Error(), `"copy-url" is the old name of "copy-ticket"; keep one`) {
		t.Errorf("both names should be refused: %v", err)
	}
}

func TestWithKeymapRefusesPopupKeyForShowDetail(t *testing.T) {
	_, err := withKeymap([]Action{showDetail(nil)}, map[string]string{"show-detail": "c"})
	if err == nil || !strings.Contains(err.Error(), `show-detail: "c" is a popup key, so it could not close the popup`) {
		t.Errorf("c should be refused: %v", err)
	}
}

func TestAppLatePickerKeepsOpenOne(t *testing.T) {
	m, got := setupTicketActions(t, fixtureTickets())
	m = press(m, "j", "j", "p") // safe: target picker opens
	mm := m.(model)
	mm.busy = true // the unsafe action whose picker arrives late
	late := pickMsg{action: Action{Label: "transition ticket", Run: func(ActionContext) error { return nil }}, title: "Transition A-1", options: []string{"Done"}}
	m = send(mm, late)
	if m.(model).busy {
		t.Fatal("a dropped picker must release the busy lock")
	}
	if out := m.View(); !strings.Contains(out, "Target branch for") || strings.Contains(out, "Transition A-1") || !strings.Contains(out, "transition ticket: another picker was open; run it again") {
		t.Fatalf("open picker should stay, with a warning under it:\n%s", out)
	}
	if press(m, "enter"); !strings.Contains(strings.Join(*got, "|"), "dest=master") {
		t.Errorf("got %v", *got)
	}
}

func TestAppCollapsesTicketBranches(t *testing.T) {
	m, _ := setup(t)
	m = press(m, "j", "space")
	if out := m.View(); strings.Contains(out, "A-1-api") || !strings.Contains(out, "2 hidden") {
		t.Errorf("space on ticket should hide branches:\n%s", out)
	}
	m = press(m, "r", "space")
	if !strings.Contains(m.View(), "A-1-api") {
		t.Errorf("space should show branches:\n%s", m.View())
	}
}

func TestPRLabelDate(t *testing.T) {
	now := time.Now()
	thisYear := time.Date(now.Year(), 3, 20, 12, 0, 0, 0, time.Local)
	lastYear := thisYear.AddDate(-1, 0, 0)
	for _, c := range []struct {
		pr   PR
		want string
	}{
		{PR{Status: "MERGED", Target: "develop", Updated: thisYear}, "merged → develop (20 Mar)"},
		{PR{Status: "MERGED", Target: "develop", Updated: lastYear}, fmt.Sprintf("merged → develop (20 Mar %d)", lastYear.Year())},
		{PR{Status: "MERGED", Target: "develop"}, "merged → develop"},
		{PR{Status: "OPEN", Target: "main", Updated: thisYear}, "PR open → main"},
	} {
		if got, _ := prLabel(c.pr); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestCreateBranchURL(t *testing.T) {
	got := createBranchURL(&Ticket{Key: "A-1", Type: "Bug", Summary: "Login & signup fail"})
	if want := "https://bitbucket.org/branch/create?issueKey=A-1&issueSummary=Login+%26+signup+fail&issueType=Bug"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got := createBranchURL(&Ticket{Key: "B-2", Summary: "Cart"}); got != "https://bitbucket.org/branch/create?issueKey=B-2&issueSummary=Cart" {
		t.Errorf("empty type should be left out: %q", got)
	}
}

func TestAppNewBranch(t *testing.T) {
	opened := &[]string{}
	actions := []Action{
		newBranch(func(u string) error { *opened = append(*opened, u); return nil }),
		showDetail(func(key string) (Detail, error) { return Detail{Key: key, Summary: "Cart"}, nil }),
	}
	m := newModel(func() ([]Ticket, error) { return fixtureTickets(), nil }, actions)
	m2 := send(m, m.Init()())
	out := press(m2, "j", "j", "n").View()
	if len(*opened) != 1 || !strings.Contains((*opened)[0], "issueKey=A-1&") {
		t.Errorf("a branch row should act on its ticket: %v", *opened)
	}
	if !strings.Contains(out, "opened create-branch for A-1 · r to refresh once created") {
		t.Errorf("status missing:\n%s", out)
	}
	if !strings.Contains(press(m2, "G").View(), "n new branch") {
		t.Error("footer should offer n on a ticket with no branch")
	}
	press(m2, "G", "enter", "n")
	if len(*opened) != 2 || !strings.Contains((*opened)[1], "issueKey=B-2&") {
		t.Errorf("n in the popup should act on the popup's ticket: %v", *opened)
	}
}
