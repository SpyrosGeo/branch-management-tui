# Plan: business-logic, keybind and UI improvements

Agreed in a design review (2026-12-03); Phases E and F added 2026-12-07. Six phases, done in order. Each phase is one reviewable change.

Every phase:

- Ships tests in the existing `app_test.go` / `rows_test.go` / `jira_test.go` style. A phase is done only when `go test ./...` passes.
- Updates `README.md` (keys, config) and `GLOSSARY.md` (new terms) as part of the phase.
- Is not committed unless the user asks.

---

## Phase A: foundations and behavior bugs

### A1. `On` and `Safe` fields on `Action` (`actions.go`)

- `On`: `ticket`, `branch` or `both`. It drives the footer (C4), the help overlay (C5) and the group-title message (A3).
- A `branch` action run on a ticket row opens the branch picker (`chooseBranch`). With one branch, it runs directly.
- `Safe`: true for copy and open-in-browser actions. Safe actions run while another action is busy. Transition, assign and show-detail keep the busy lock.
- Tests: a safe action starts while `busy`, and an unsafe one is refused with `busyStatus`.

### A2. `y` asks which branch (`actions.go` `copyBranch`)

- Use `Choose: chooseBranch`, like `b` and `p`. This replaces the silent pick of `Branches[0]`.
- Tests: a ticket with 2 branches opens the picker, and a ticket with 1 branch copies directly.

### A3. Action on a group title

- The status line says "select a ticket first" (`app.go`, in the `default:` case of `key`), not nothing.

### A4. The cursor follows its row

- Remember the selected row as (ticket key, branch repo + name), or as the group name for a title row. After any rebuild (refresh, filter edit, fold, status change), put the cursor on the same row. If that row is gone, use the nearest row above it.
- Tests: refresh with reordered tickets, a filter that hides rows above the cursor, and a fold.

### A5. Fetch assignee and status category (`jira.go`, `types.go`)

- Search `fields=summary,status,assignee`. Parse `status.statusCategory.key` (`new` / `indeterminate` / `done`) into `Ticket.StatusCategory`. Parse `assignee.accountId` and `displayName` into `Ticket.Assignee` (a `*User`, nil when unassigned).
- Transitions: parse `to.statusCategory.key` into `Transition.ToCategory`.
- Update the `testdata/` fixtures and `jira_test.go`.

### A6. Tickets that leave the JQL stay dimmed until refresh

- After an assign to someone else, or a transition into a `done`-category status, keep the ticket in the list, dimmed, with the note "gone on refresh" (`→ Alice · gone on refresh` for an assign).
- A transitioned ticket moves to its new status group, a Done-category group included. The cursor follows it (A4).
- New `ActionContext` hooks pass the change back to the model, as `SetStatus` does now: `SetAssignee(*User)` and the target category. `doneMsg` carries them.
- Tests: assign to another user dims the ticket, assign to me does not, and a transition into the done category dims the ticket and moves it.

---

## Phase B: keybinds

### B1. Tree-style `h`/`l`

- `h`:
  - Branch row: jump to its ticket.
  - Ticket row with branches shown: hide its branches.
  - Ticket row with branches hidden, or with ≤1 branch: jump to the group title.
  - Group title: fold the group.
- `l`: the mirror image. On a folded group, unfold it. On an unfolded group, step to its first ticket. On a ticket with hidden branches, show them. On a ticket with branches shown, step to its first branch.
- Arrows `←`/`→` behave the same as `h`/`l`.

### B2. `enter` opens the popup, `space` folds

- `enter` runs show-detail. `s` stays as an alias.
- `space` is the only fold or unfold key, for groups and for a ticket's branches.
- `enter` stays a reserved key. Update `reservedKeys` and `navHelp`.

### B3. `Y` opens a copy menu

- `Y` uses `Choose` with three options: ticket key, ticket URL, and `KEY summary` (for commit messages).
- `y` stays the branch copy (A2).
- Rename the action ID from `copy-url` to `copy-ticket`. Keep `copy-url` working in `keymap` as an alias, so existing configs still load. Document it in the README.

### B4. Labels

- `b`: "view in Bitbucket". `p`: "new PR → target". Behavior stays the same.

### B5. Action keys inside the detail popup

- Every action key works in the popup, on the popup's ticket.
- Popup keys win on a clash: `j`/`k`/`g`/`G` scroll, `c`/`enter`/`space` toggle comments, `esc`/`q` close, and `s` closes the popup. Because the popup checks its own keys first, `withKeymap` refuses `show-detail` on a popup key (`c`), where it could not close the popup.
- After an action, the popup stays open. The status line shows the result, and the popup title shows the new status (A6).
- The popup's hint line lists the action keys that are available there.

---

## Phase C: UI

### C1. Merge columns (`app.go` `rowLine`)

- One column per `prTargets` entry, in config order. Each column has a fixed width and the target name as its header. The header goes on the group title line, or on a single header line at the top.
- Marks: `✓ 2 Dec` merged (latest merge date), `◐` PR open, `·` nothing.
- When the terminal is narrow, drop the dates first. Truncate the summary or branch name before dropping a column.
- PRs into targets that are not in `prTargets` stay as free text after the columns.

### C2. Ticket rows show the combined state

- Per column: `✓` when every branch is merged into that target, `◐` when some are merged or a PR is open, `·` when nothing is.
- The hidden-branches note shrinks from "N branches hidden" to "N".

### C3. Pickers

- `p` picker: each target shows its mark and date, for example `qa  ✓ 2 Dec`.
- Type-to-search in every picker: typed text filters the options (case-insensitive substring). Arrows and `ctrl+j`/`ctrl+k` move. `esc` clears the search first, then closes the picker. `j`/`k` become plain letters.
- "Other…" goes away. In a picker that accepts free text, typed text that matches no option shows a single entry `use "<typed>"`, and `enter` takes it. The `other` parameter of `Pick` keeps its meaning (free text allowed). Only the display changes.

### C4. Footer for the selected row

- New `Short` field on `Action`, for example `y branch`, `Y copy`, `t move`, `a assign`, `p new PR`.
- The footer shows `key short` for actions valid on the selected row (`On`, A1), then `space fold · / filter · ? help`. Pairs are cut from the right when they don't fit, and `? help` always stays.

### C5. Help overlay

- Three sections: List, Picker and Popup.
- Each action is tagged `[ticket]`, `[branch]` or `[both]`. Keys come from the live keymap.

### C6. Assignee

- Ticket rows end with the assignee, dimmed.
- In the `a` picker, the title shows the current assignee ("Assign PROJ-1 (now: Alice)"). "Assign to me" is hidden when the ticket is already yours.

---

## Phase D: business logic

### D1. Group order and colors (`rows.go` `statusRank`, `app.go` `statusStyle`)

- Default order: `indeterminate` category, then `new`, then others, then `done`. Alphabetical within each category.
- Optional config `statusOrder: [...]`. The statuses it lists come first, in that order, and the rest follow the default.
- Colors follow the category: in progress yellow, to do blue, done green, other grey. Remove the status names hard-coded in `statusRank` and `statusStyle`.
- The user's own config sets `"statusOrder": ["Issue Found", "In Progress"]` to keep today's order.

### D2. `statusTargets` config (`config.go`)

- `"statusTargets": {"Ready for QA": "qa", "Ready for UAT": "uat"}`, optional.
- The app refuses to start when a value is not a `prTargets` entry. The error style matches the keymap check.

### D3. Mismatch mark `⚠`

- A ticket whose status maps to target X gets `⚠` when any of its branches is not merged into X. An open PR into X does not count as merged.
- A ticket with no branches gets no mark.

### D4. `t` puts the matching transition first

- When a status S maps to target X and every branch is merged into X, the transition into S goes to the top of the `t` picker. The order changes only; nothing runs automatically.

### D5. Finished branches

- A branch merged into every `prTargets` entry is dimmed and listed after the ticket's other branches. It stays visible.

### D6. Filter terms (`rows.go` `buildRows`)

- `@x`: the branch is merged into `x`. `!x`: the branch is not merged into `x`. `x` is any target name, not only a `prTargets` entry.
- Terms and plain text are combined with AND. Merge terms match branch rows, and a ticket shows when any of its branches match. A ticket with no branches fails every merge term.

---

## Phase E: new branch

Start work on a ticket by opening Bitbucket Cloud's create-branch page, like the other open-in-browser actions. Bitbucket suggests the branch name and type, and the user picks the repo on the page.

### E1. Fetch the issue type (`jira.go`, `types.go`)

- Search `fields=summary,status,assignee,issuetype`. Parse `issuetype.name` into a new `Ticket.Type`.
- Update the `testdata/search-page*.json` fixtures and `jira_test.go`.

### E2. `createBranchURL` (`actions.go`)

- `createBranchURL(t *Ticket)` returns `https://bitbucket.org/branch/create?` with `issueKey`, `issueType` and `issueSummary`, form-encoded with `url.Values`. `issueType` is left out when `Type` is empty.
- This is the link Jira's own "Create branch" opens. The parameters are undocumented, so the function carries a `shortcut:` comment and is the one place to swap if they change.
- `issueType` lets Bitbucket's branching model suggest `feature/` or `bugfix/`.
- The URL cannot carry a repo or a source branch. The page asks for both.

### E3. `new-branch` action

- ID `new-branch`, key `n`, label "create branch in Bitbucket", short `new branch`.
- `On: OnTicket`, `Safe: true`. It shows on every ticket, including tickets that already have branches, for example when a second repo needs one.
- No Jira writes: it does not transition or assign the ticket. `t` and `a` do that.
- Status line: `opened create-branch for PROJ-123 · r to refresh once created`. Nothing refreshes automatically.
- Append it to the action list in `main.go`. The keymap, footer and help overlay pick it up.

### Tests

- `createBranchURL` encodes the summary and leaves out an empty type.
- The action opens the URL and shows the status message.
- `n` acts on the row's ticket from a branch row, and on the popup's ticket inside the popup.
- `issuetype` is parsed from the fixture.

### Docs

- README: `n` in Keys, `new-branch` in the `keymap` example.
- GLOSSARY: no new terms.

---

## Phase F: auto-refresh and "last refreshed"

The list reloads on its own every few minutes, and shows how old it is.

### F1. `refreshMinutes` config (`config.go`)

- Optional. A whole number ≥ 0, default `5`. `0` turns auto-refresh off.
- The app refuses to start on any other value, with `refreshMinutes: must be a whole number ≥ 0`. The error style matches the `statusTargets` check.

### F2. Refresh time (`app.go`)

- The model keeps the time of the last successful load as `refreshedAt`. A failed load leaves it unchanged.
- The clock is injected, so tests control time.

### F3. Timer

- One `tea.Tick` every minute redraws the age and starts a refresh when one is due.
- A refresh is due when `refreshMinutes` have passed since the last load finished: the first load, `r`, or an earlier auto-refresh. So the interval restarts after every refresh, and a refresh never fires right after `r`.
- A due refresh waits while a picker is open, an action that is not `Safe` is running, or the filter is being typed. It fires on the first tick after that ends, so up to one minute late.
- It runs under the detail popup and the help overlay.
- No refresh starts while one is already running.

### F4. Display

- The right end of the filter line shows the age: `updated just now` under a minute, `updated 3m ago`, `updated 2h 5m ago` from an hour on. Nothing shows before the first successful load.
- While a load runs (`r` or automatic), the same spot shows `refreshing…`.
- The status line is no longer cleared by `r` and no longer shows `refreshing…`, so the last action's result stays.
- A failed refresh keeps the old list and shows its error in the status line. The age keeps growing; there is no extra stale warning and no retry before the next interval.

### F5. Status after a refresh

- A successful refresh clears a status that came from an earlier failed refresh (load error or lookup failures). Action results and action errors stay until something replaces them.
- Tickets an action dimmed (assigned away, moved to done) disappear on any refresh, as with `r` today.

### Out of scope

- Pausing while the terminal window is unfocused (`tea.WithReportFocus`). Possible later.

### Tests

- Age format: just now, minutes, hours and minutes, and nothing before the first load.
- A tick before the interval does not refresh; a tick after it does.
- A due refresh waits for an open picker, a running unsafe action and filter typing, then fires on the next tick.
- `r` restarts the interval.
- A failed refresh keeps the list and the age, and shows the error.
- A successful refresh clears a refresh error but keeps an action result.
- `refreshMinutes`: default 5, 0 accepted, negative and non-whole values refused.

### Docs

- README: `refreshMinutes` in the config example and its description; a line on the refresh age next to `r` in Keys.
- GLOSSARY: no new terms.

---

## New glossary terms

- **Merge column**: one `prTargets` entry shown as a column with a merge mark.
- **Mismatch**: a ticket whose status expects a target that not all of its branches are merged into.
- **Finished branch**: a branch merged into every `prTargets` entry.
