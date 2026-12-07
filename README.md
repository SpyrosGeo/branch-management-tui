# branch-tui

Keyboard-driven terminal UI listing your open (not Done) Jira tickets, grouped by status, with their linked Bitbucket repos and branches.

## Setup

```sh
go mod tidy && go install .   # installs the `branch-tui` command
```

Secrets come from the environment ([create an API token](https://id.atlassian.com/manage-profile/security/api-tokens)):

```sh
export JIRA_EMAIL=you@example.com
export JIRA_API_TOKEN=...
```

Non-secret settings live in `~/.config/branch-tui/config.json` (all optional except `baseUrl`, which can also be `JIRA_BASE_URL`):

```json
{
  "baseUrl": "https://your-site.atlassian.net",
  "jql": "assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC",
  "keymap": { "copy-branch": "y", "copy-ticket": "Y", "show-detail": "s", "open-ticket": "o", "open-bitbucket": "b", "transition": "t", "assign": "a", "open-pr": "p", "new-branch": "n" },
  "prTargets": ["master", "uat", "qa"],
  "statusOrder": ["Issue Found", "In Progress"],
  "statusTargets": { "Ready for QA": "qa", "Ready for UAT": "uat" }
}
```

`keymap` rebinds actions only; navigation keys are fixed. The old ID `copy-url` still works for `copy-ticket`, but not both at once. `show-detail` cannot be bound to `c`, which folds comments in the popup. The app refuses to start on an unknown action ID, an action bound to a navigation key, or two actions on the same key. `prTargets` replaces the default target branches (`master`, `uat`, `qa`).

Status groups are ordered by Jira's status category (in progress, to do, others, done), alphabetically within one, and colored by it; `Blocked` always comes last. `statusOrder` lists statuses to show first, in that order.

`statusTargets` maps a status to the target its tickets should be merged into; each value must be a `prTargets` entry. A ticket in such a status gets `⚠ not all in <target>` while any of its branches is not merged there (an open PR does not count), and `t` puts the transitions into a status whose target every branch is already merged into first.

## Tests

```sh
go test ./...
```

## Keys

`j/k` or arrows move, `g/G` top/bottom, `space` folds or unfolds a group (on a ticket with several branches: hides or shows its branches), `h/l` (or `←/→`) move up and down the tree: `h` goes from a branch to its ticket, hides the ticket's branches, goes to the group title, then folds the group; `l` does the reverse. `/` filter (Esc clears; `@qa` keeps branches merged into qa, `!master` those not merged into master, as the merge columns show them, combined with each other and with text), `r` refresh, `y` copy branch (asks which one on a ticket with several), `Y` copy the ticket key, URL, or key and summary, `enter` or `s` show description and comments in a popup (`j/k` scroll, `c`/`enter`/`space` fold/unfold comments, `s`/`esc` close; action keys act on the popup's ticket), `o` open ticket in browser, `b` view the branch's PR (open, else the latest merge) or branch page in Bitbucket, `t` transition the ticket (transitions that need extra fields open the ticket in the browser instead), `a` assign to me, unassign or pick an assignable user, `p` open a PR from the branch into a target branch (each target shows its merge mark; type a name that is not listed and pick `use "<name>"`; an existing open PR into that target opens instead), `n` open Bitbucket's create-branch page for the ticket (Bitbucket suggests the name and type from the ticket; pick the repo there, then `r` to see the branch), `?` help, `q` quit.

In every picker, typing filters the options, `↑/↓` or `ctrl+j/k` move, `enter` chooses, and `esc` clears the search, then cancels. The footer lists only the actions that work on the selected row.

Each `prTargets` entry is a merge column, headed on the group titles: `✓ 2 Dec` merged (latest merge), `◐` pull request open, `·` nothing. A ticket row combines its branches: `✓` when every branch is merged, `◐` when some are or a PR is open. Pull requests into other targets show as text after the branch name. In a narrow terminal the dates go first. A finished branch (merged into every target, no PR open) is dimmed and listed last. A ticket assigned to someone else shows their name.

## Adding a feature

Write an `Action` (`actions.go`) and append it to the list in `main.go`. Set `On` to `OnBranch` when it acts on one branch (and give it `Choose: chooseBranch`), and `Safe` when it neither writes to Jira nor opens a popup, so it may run while another action is busy. The footer, help overlay and keymap pick it up automatically. An action that needs a choice sets `Choose`: one option runs directly, more open a picker, and `Run` gets the index as `ctx.Choice`. For a choice that depends on work done in `Run` (or a second choice), `Run` calls `ctx.Pick`; `other` adds an `Other…` entry whose typed text arrives as `ctx.Text`. `ctx.SetStatus` and `ctx.SetAssignee` update the ticket in the list without a reload; the list otherwise stays as it is until `r`. A ticket an action moved to a done status or assigned away from you stays in the list, dimmed, until the next refresh. Actions run in the background; an action that is not `Safe` is refused while another one runs. The cursor stays on its ticket or branch when the list changes.

Branches come from Jira's undocumented dev-status endpoint (`BranchSource` in `jira.go`); swap that function if it breaks. Merge info comes from the same endpoint's pull requests (`PRSource`), so a branch merged without a pull request shows as not merged. Each target shows only its latest merge, dated from the pull request's last update.
