package main

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func serveFixture(t *testing.T, h func(w http.ResponseWriter, r *http.Request) string) *Jira {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := os.ReadFile("testdata/" + h(w, r))
		if err != nil {
			t.Error(err)
		}
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return createJira(Config{BaseURL: srv.URL, Email: "me@x", Token: "t"}, srv.Client())
}

func TestSearchTicketsPaginatesWithAuth(t *testing.T) {
	var auth string
	j := serveFixture(t, func(w http.ResponseWriter, r *http.Request) string {
		auth = r.Header.Get("Authorization")
		if f := r.URL.Query().Get("fields"); !strings.Contains(f, "issuetype") {
			t.Errorf("fields %q", f)
		}
		if r.URL.Query().Get("nextPageToken") == "page2" {
			return "search-page2.json"
		}
		return "search-page1.json"
	})
	tickets, err := j.SearchTickets("status = x")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, tk := range tickets {
		keys = append(keys, tk.Key)
	}
	if !reflect.DeepEqual(keys, []string{"P00535-43", "P00535-41", "P00268-1431"}) {
		t.Errorf("keys %v", keys)
	}
	if tk := tickets[1]; tk.Status != "Ready For QA" || tk.StatusCategory != "indeterminate" || tk.Assignee == nil || *tk.Assignee != (User{"u9", "Ann"}) {
		t.Errorf("ticket %+v", tk)
	}
	if tickets[1].Type != "Bug" || tickets[0].Type != "" {
		t.Errorf("types %q %q", tickets[0].Type, tickets[1].Type)
	}
	if tickets[0].Assignee != nil {
		t.Errorf("unassigned ticket got %+v", tickets[0].Assignee)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("me@x:t")); auth != want {
		t.Errorf("auth %q", auth)
	}
}

func TestBranchesFromDevStatus(t *testing.T) {
	j := serveFixture(t, func(w http.ResponseWriter, r *http.Request) string {
		if r.URL.Path != "/rest/dev-status/latest/issue/detail" || r.URL.Query().Get("applicationType") != "bitbucket" {
			t.Errorf("unexpected request %s", r.URL)
		}
		return "dev-status-10041.json"
	})
	got, err := j.Branches("10041")
	if err != nil {
		t.Fatal(err)
	}
	want := []Branch{
		{Name: "bugfix/P00535-41-list-view-–-screen-size-issue", Repo: "pmmretail/mediamarkt", URL: "https://bitbucket.org/x"},
		{Name: "P00535-41-followup", Repo: "pmmretail/ecomm-ui-bo"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestUnauthorizedNamesEnvVars(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer srv.Close()
	_, err := createJira(Config{BaseURL: srv.URL}, srv.Client()).SearchTickets("x")
	if err == nil || !strings.Contains(err.Error(), "JIRA_EMAIL and JIRA_API_TOKEN") {
		t.Errorf("err %v", err)
	}
}

func TestRateLimitRetriesOnceWithBody(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
		}
	}))
	defer srv.Close()
	if err := createJira(Config{BaseURL: srv.URL}, srv.Client()).Assign("A-1", "u"); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 || bodies[1] != bodies[0] || bodies[1] == "" {
		t.Errorf("bodies %q", bodies)
	}
}

func TestRateLimitGivesUpAfterOneRetry(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	err := createJira(Config{BaseURL: srv.URL}, srv.Client()).Assign("A-1", "u")
	if calls != 2 || err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("calls %d err %v", calls, err)
	}
}

func TestRetryAfter(t *testing.T) {
	for h, want := range map[string]time.Duration{"": time.Second, "x": time.Second, "-1": time.Second, "3": 3 * time.Second, "999": 10 * time.Second} {
		if got := retryAfter(h); got != want {
			t.Errorf("%q: %v want %v", h, got, want)
		}
	}
}

func TestLoadTicketsKeepsFailuresAndCapsConcurrency(t *testing.T) {
	var found []Ticket
	for i := range 12 {
		found = append(found, Ticket{ID: string(rune('a' + i)), Key: "K-" + string(rune('a'+i))})
	}
	var mu sync.Mutex
	inFlight, peak := 0, 0
	branches := func(id string) ([]Branch, error) {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		if id == "d" {
			return nil, errors.New("boom")
		}
		return []Branch{{Name: "b-" + id, Repo: "r"}}, nil
	}
	prs := func(id string) ([]PullRequest, error) {
		if id == "e" {
			return nil, errors.New("pr boom")
		}
		return []PullRequest{{Repo: "r", Branch: "b-" + id, Status: "MERGED", Target: "develop"}}, nil
	}
	tickets, err := loadTickets(func(string) ([]Ticket, error) { return found, nil }, branches, prs, "jql")
	if err != nil {
		t.Fatal(err)
	}
	if peak != 5 {
		t.Errorf("peak %d", peak)
	}
	for i, tk := range tickets {
		if tk.Key != found[i].Key {
			t.Errorf("order changed at %d: %s", i, tk.Key)
		}
	}
	if tickets[3].BranchError != "boom" || len(tickets[3].Branches) != 0 {
		t.Errorf("failed ticket %+v", tickets[3])
	}
	if !reflect.DeepEqual(tickets[4].Branches, []Branch{{Name: "b-e", Repo: "r"}}) || tickets[4].PRError != "pr boom" {
		t.Errorf("PR failure should keep branches: %+v", tickets[4])
	}
	if !reflect.DeepEqual(tickets[5].Branches[0].PRs, []PR{{Status: "MERGED", Target: "develop"}}) {
		t.Errorf("ticket 5 %+v", tickets[5])
	}
}

func TestPullRequestsAttachToBranches(t *testing.T) {
	j := serveFixture(t, func(w http.ResponseWriter, r *http.Request) string {
		if r.URL.Query().Get("dataType") == "pullrequest" {
			return "dev-status-pr-10041.json"
		}
		return "dev-status-10041.json"
	})
	branches, err := j.Branches("10041")
	if err != nil {
		t.Fatal(err)
	}
	prs, err := j.PullRequests("10041")
	if err != nil {
		t.Fatal(err)
	}
	attachPRs(branches, prs)
	// Two merges into develop collapse to the later one, #120.
	merged := time.Date(2026, 11, 20, 10, 0, 0, 0, time.FixedZone("", 0)) // how time.Parse stores "+0000"
	if got := branches[0].PRs; !reflect.DeepEqual(got, []PR{{Status: "MERGED", Target: "develop", URL: "https://bitbucket.org/pmmretail/mediamarkt/pull-requests/120", Updated: merged}}) {
		t.Errorf("merged branch %v", got)
	}
	// The declined PR into develop is dropped; the open one into main stays.
	if got := branches[1].PRs; !reflect.DeepEqual(got, []PR{{Status: "OPEN", Target: "main"}}) {
		t.Errorf("followup branch %v", got)
	}
}

func TestAttachPRsDedupsMergesAndOrders(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }
	b := []Branch{{Name: "x", Repo: "r"}, {Name: "y", Repo: "r"}, {Name: "z", Repo: "r"}}
	attachPRs(b, []PullRequest{
		{Branch: "x", Status: "MERGED", Target: "develop", URL: "https://bb/d1", Updated: day(1)},
		{Branch: "x", Status: "MERGED", Target: "main", URL: "https://bb/m1", Updated: day(5)},
		{Branch: "x", Status: "MERGED", Target: "develop", URL: "https://bb/d3", Updated: day(3)},
		{Branch: "x", Status: "OPEN", Target: "develop", URL: "https://bb/o"},
		{Branch: "x", Status: "OPEN", Target: "develop", URL: "https://bb/o2"},
		{Branch: "x", Status: "MERGED", Target: "develop", URL: "https://bb/d2", Updated: day(2)},
		// Merge-only branch: b opens the newest merge.
		{Branch: "y", Status: "MERGED", Target: "develop", URL: "https://bb/y1", Updated: day(1)},
		{Branch: "y", Status: "MERGED", Target: "qa", URL: "https://bb/y4", Updated: day(4)},
		// Newest merge without a URL borrows the older one's, in either arrival order.
		{Branch: "z", Status: "MERGED", Target: "develop", URL: "https://bb/z1", Updated: day(1)},
		{Branch: "z", Status: "MERGED", Target: "develop", Updated: day(6)},
		{Branch: "z", Status: "MERGED", Target: "main", Updated: day(5)},
		{Branch: "z", Status: "MERGED", Target: "main", URL: "https://bb/z2", Updated: day(2)},
	})
	urls := func(br Branch) []string {
		var out []string
		for _, p := range br.PRs {
			out = append(out, p.URL)
		}
		return out
	}
	if got, want := urls(b[0]), []string{"https://bb/o", "https://bb/o2", "https://bb/m1", "https://bb/d3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("x got %v, want %v", got, want)
	}
	if got, want := urls(b[2]), []string{"https://bb/z1", "https://bb/z2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("z got %v, want %v", got, want)
	}
	if got := b[2].PRs[0].Updated; !got.Equal(day(6)) {
		t.Errorf("z kept merge dated %v, want the newest", got)
	}
	for i, want := range []string{"https://bb/o", "https://bb/y4", "https://bb/z1"} {
		if got, _ := bitbucketURL(&b[i]); got != want {
			t.Errorf("bitbucketURL(%s) = %q, want %q", b[i].Name, got, want)
		}
	}
}

func TestParseUpdated(t *testing.T) {
	want := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for _, s := range []string{"2026-11-20T10:00:00.000+0000", "2026-11-20T10:00:00Z", "2026-11-20T10:00:00+00:00"} {
		if got := parseUpdated(s); !got.Equal(want) {
			t.Errorf("parseUpdated(%q) = %v", s, got)
		}
	}
	for _, s := range []string{"", "yesterday"} {
		if got := parseUpdated(s); !got.IsZero() {
			t.Errorf("parseUpdated(%q) = %v, want zero", s, got)
		}
	}
}

func TestAttachPRsMatchesRepo(t *testing.T) {
	b := []Branch{{Name: "develop-x", Repo: "a"}}
	attachPRs(b, []PullRequest{{Repo: "b", Branch: "develop-x", Status: "MERGED", Target: "main"}})
	if len(b[0].PRs) != 0 {
		t.Errorf("PR from another repo attached: %v", b[0].PRs)
	}
}

func TestIssueDetailFlattensADF(t *testing.T) {
	j := serveFixture(t, func(w http.ResponseWriter, r *http.Request) string {
		if r.URL.Path != "/rest/api/3/issue/A-1" || r.URL.Query().Get("fields") != "summary,description,comment" {
			t.Errorf("unexpected request %s", r.URL)
		}
		return "issue-detail.json"
	})
	d, err := j.IssueDetail("A-1")
	if err != nil {
		t.Fatal(err)
	}
	want := Detail{Key: "A-1", Summary: "Login page", Description: "Hello @Ana\nsecond line]0;pwned\n\n1. first\n2. second\n\n• one\n• two",
		Comments: []Comment{{Author: "Bob", Created: "2026-11-20T10:05:00.000+0000", Body: "looks good"}}}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("got %#v", d)
	}
}

func TestTicketWrites(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		switch r.URL.Path {
		case "/rest/api/3/issue/A-1/transitions":
			if r.Method == "GET" {
				w.Write([]byte(`{"transitions":[{"id":"11","name":"Review","to":{"name":"In Review"},"fields":{"x":{"required":true,"hasDefaultValue":true}}},
					{"id":"31","name":"Close","to":{"name":"Done","statusCategory":{"key":"done"}},"fields":{"resolution":{"required":true,"hasDefaultValue":false}}}]}`))
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/rest/api/3/issue/A-1/assignee":
			w.WriteHeader(http.StatusNoContent)
		case "/rest/api/3/user/assignable/search":
			w.Write([]byte(`[{"accountId":"z","displayName":"zed","accountType":"atlassian","active":true},
				{"accountId":"b","displayName":"Bot","accountType":"app","active":true},
				{"accountId":"o","displayName":"Old","accountType":"atlassian","active":false},
				{"accountId":"a","displayName":"Ann","accountType":"atlassian","active":true}]`))
		case "/rest/api/3/myself":
			w.Write([]byte(`{"accountId":"me-id"}`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	j := createJira(Config{BaseURL: srv.URL}, srv.Client())

	ts, err := j.Transitions("A-1")
	want := []Transition{{ID: "11", Name: "Review", To: "In Review"}, {ID: "31", Name: "Close", To: "Done", ToCategory: "done", NeedsFields: true}}
	if err != nil || !reflect.DeepEqual(ts, want) {
		t.Errorf("transitions %+v %v", ts, err)
	}
	us, err := j.AssignableUsers("A-1")
	if err != nil || !reflect.DeepEqual(us, []User{{"a", "Ann"}, {"z", "zed"}}) {
		t.Errorf("users %+v %v", us, err)
	}
	for range 2 {
		if id, err := j.Myself(); id != "me-id" || err != nil {
			t.Errorf("myself %q %v", id, err)
		}
	}
	calls = nil
	if err := j.Transition("A-1", "11"); err != nil {
		t.Error(err)
	}
	if err := j.Assign("A-1", "a"); err != nil {
		t.Error(err)
	}
	if err := j.Assign("A-1", ""); err != nil {
		t.Error(err)
	}
	wantCalls := []string{
		`POST /rest/api/3/issue/A-1/transitions {"transition":{"id":"11"}}`,
		`PUT /rest/api/3/issue/A-1/assignee {"accountId":"a"}`,
		`PUT /rest/api/3/issue/A-1/assignee {"accountId":null}`,
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("calls %q", calls)
	}
}

func TestMyselfAskedOnce(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Write([]byte(`{"accountId":"me-id"}`))
	}))
	defer srv.Close()
	j := createJira(Config{BaseURL: srv.URL}, srv.Client())
	j.Myself()
	j.Myself()
	if n != 1 {
		t.Errorf("asked %d times", n)
	}
}
