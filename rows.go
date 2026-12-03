package main

import (
	"slices"
	"sort"
	"strings"
)

// Row is a group title when Ticket is nil, a ticket row when Branch is nil, else a branch row.
// Group is the status name on every row so actions like folding can find the row's group.
type Row struct {
	Group    string
	Category string // group title only: the status category of the group's first ticket
	Count    int    // group title only: tickets shown in the group
	Folded   bool   // group title: tickets hidden; ticket row: branches hidden
	Ticket   *Ticket
	Branch   *Branch
}

// statusRank puts the configured statusOrder first, then in-progress, to-do, unknown and done categories,
// then Blocked: work nobody can move on goes to the bottom.
func statusRank(status, category string, order []string) int {
	if i := slices.Index(order, status); i >= 0 {
		return i - len(order)
	}
	if status == "Blocked" {
		return 4
	}
	switch category {
	case "indeterminate":
		return 0
	case "new":
		return 1
	case "done":
		return 3
	}
	return 2
}

// finished: merged into every PR target, with no PR open into one.
func finished(b *Branch, targets []string) bool {
	for _, t := range targets {
		if !merged(b, t) {
			return false
		}
	}
	return len(targets) > 0
}

// mismatch is the target t's status expects (statusTargets) when some branch is not merged into it yet.
func mismatch(t *Ticket, cfg Config) (string, bool) {
	target, ok := cfg.StatusTargets[t.Status]
	if !ok {
		return "", false
	}
	for i := range t.Branches {
		if !merged(&t.Branches[i], target) {
			return target, true
		}
	}
	return "", false
}

// filterTerms splits merge terms off the filter: @x keeps branches merged into x, !x those not merged into x,
// as merged() decides.
// The rest is plain text, matched as one phrase.
func filterTerms(filter string) (string, []func(*Branch) bool) {
	var text []string
	var terms []func(*Branch) bool
	for _, w := range strings.Fields(filter) {
		if len(w) < 2 || (w[0] != '@' && w[0] != '!') {
			text = append(text, w)
			continue
		}
		want, target := w[0] == '@', w[1:]
		terms = append(terms, func(b *Branch) bool {
			return merged(b, target) == want
		})
	}
	if len(terms) == 0 {
		return filter, nil
	}
	return strings.Join(text, " "), terms
}

// buildRows groups tickets by status. A group or ticket with a filter match is unfolded while the filter is set.
// collapsed holds ticket keys whose branches are hidden; only tickets with more than one branch collapse.
func buildRows(tickets []Ticket, filter string, folded, collapsed map[string]bool, cfg Config) []Row {
	text, terms := filterTerms(filter)
	f := strings.ToLower(text)
	hit := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(strings.ToLower(x), f) {
				return true
			}
		}
		return false
	}

	groups := map[string][]Row{}
	category := map[string]string{}
	var order []string
	for i := range tickets {
		t := &tickets[i]
		ticketHit := hit(t.Key, t.Summary)
		var branches []Row
		for j := range t.Branches {
			b := &t.Branches[j]
			if !slices.ContainsFunc(terms, func(term func(*Branch) bool) bool { return !term(b) }) && (ticketHit || hit(b.Repo, b.Name)) {
				branches = append(branches, Row{Group: t.Status, Ticket: t, Branch: b})
			}
		}
		sort.SliceStable(branches, func(a, b int) bool {
			return !finished(branches[a].Branch, cfg.PRTargets) && finished(branches[b].Branch, cfg.PRTargets)
		})
		if (!ticketHit || len(terms) > 0) && len(branches) == 0 {
			continue
		}
		if _, ok := groups[t.Status]; !ok {
			order = append(order, t.Status)
			category[t.Status] = t.StatusCategory
		}
		isCollapsed := collapsed[t.Key] && len(t.Branches) > 1 && filter == ""
		groups[t.Status] = append(groups[t.Status], Row{Group: t.Status, Ticket: t, Folded: isCollapsed})
		if !isCollapsed {
			groups[t.Status] = append(groups[t.Status], branches...)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		ra, rb := statusRank(order[a], category[order[a]], cfg.StatusOrder), statusRank(order[b], category[order[b]], cfg.StatusOrder)
		if ra != rb {
			return ra < rb
		}
		return order[a] < order[b]
	})

	var rows []Row
	for _, g := range order {
		count := 0
		for _, r := range groups[g] {
			if r.Branch == nil {
				count++
			}
		}
		isFolded := folded[g] && filter == ""
		rows = append(rows, Row{Group: g, Category: category[g], Count: count, Folded: isFolded})
		if !isFolded {
			rows = append(rows, groups[g]...)
		}
	}
	return rows
}
