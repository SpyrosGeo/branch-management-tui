package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	cfg, err := loadConfig(os.Getenv, configPath(os.Getenv))
	if err != nil {
		fmt.Fprintf(os.Stderr, "branch-tui: %v\n", err)
		os.Exit(1)
	}
	jira := createJira(cfg, &http.Client{Timeout: 20 * time.Second}) // no timeout would leave a hung request holding the busy lock
	load := func() ([]Ticket, error) {
		ts, err := loadTickets(jira.SearchTickets, jira.Branches, jira.PullRequests, cfg.JQL)
		if me, merr := jira.Myself(); merr == nil { // unknown: every assignee's name shows
			for i := range ts {
				ts[i].Mine = ts[i].Assignee != nil && ts[i].Assignee.AccountID == me
			}
		}
		return ts, err
	}
	actions, err := withKeymap([]Action{
		copyBranch(writeClipboard),
		copyTicket(cfg.BaseURL, writeClipboard),
		showDetail(jira.IssueDetail),
		openTicket(cfg.BaseURL, openBrowser),
		openBitbucket(openBrowser),
		transitionTicket(cfg.BaseURL, cfg.StatusTargets, jira.Transitions, jira.Transition, openBrowser),
		assignTicket(jira.AssignableUsers, jira.Myself, jira.Assign),
		openPR(cfg.PRTargets, openBrowser),
		newBranch(openBrowser),
	}, cfg.Keymap)
	if err != nil {
		fmt.Fprintf(os.Stderr, "branch-tui: %v\n", err)
		os.Exit(1)
	}
	m := newModel(load, actions)
	m.cfg = cfg
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "branch-tui: %v\n", err)
		os.Exit(1)
	}
}
