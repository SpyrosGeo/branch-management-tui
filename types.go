package main

import "time"

type Branch struct {
	Name string
	Repo string
	URL  string // empty when dev-status sends none
	PRs  []PR   // open or merged pull requests from this branch; declined ones are dropped
}

// PR is a pull request as seen from its source branch.
type PR struct {
	Status string // "OPEN" or "MERGED"
	Target string // destination branch
	URL    string // empty when dev-status sends none
	// Updated is dev-status lastUpdate; for a merged PR it stands in for the merge date. Zero when missing.
	Updated time.Time
}

type Ticket struct {
	ID      string
	Key     string
	Summary string
	Status  string
	Type    string // issue type name, e.g. "Bug"; empty when unknown
	// StatusCategory is Jira's category key for Status: "new", "indeterminate" or "done"; empty when unknown.
	StatusCategory string
	Assignee       *User // nil when unassigned
	Mine           bool  // assigned to the current user
	// Set by an action that took the ticket out of the user's list; it shows dimmed until the next refresh.
	Away     bool // assigned to someone else, or unassigned
	Closed   bool // moved to a done-category status
	Branches []Branch
	// Set when a lookup for this ticket failed; the ticket still shows.
	BranchError string
	PRError     string
}

// Detail is a ticket's description and comments as plain text, fetched on demand.
type Detail struct {
	Key         string
	Summary     string
	Description string
	Comments    []Comment
}

type Comment struct {
	Author  string
	Created string // as Jira sends it, e.g. 2026-11-20T10:00:00.000+0000
	Body    string
}

// Transition is a move Jira offers from a ticket's current status to the status To.
type Transition struct {
	ID          string
	Name        string
	To          string
	ToCategory  string // status category key of To, like Ticket.StatusCategory
	NeedsFields bool   // a required field without a default; the app cannot fill it in
}

// User is a Jira user a ticket can be assigned to.
type User struct {
	AccountID string
	Name      string
}
