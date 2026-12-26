package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

var listColumns = []string{"ID", "GROUP", "STATE", "REPOSITORY", "PIPELINE", "TITLE", "UPDATED"}

func tableOf(t *testing.T, stdout string) []map[string]string {
	t.Helper()
	return tableWith(t, stdout, listColumns)
}

func tableWith(t *testing.T, stdout string, columns []string) []map[string]string {
	t.Helper()
	requireNoControls(t, stdout)
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if got := strings.Fields(lines[0]); !slices.Equal(got, columns) || strings.Contains(stdout, "\t") {
		t.Fatalf("the table starts with %q, want the columns %q with spaces between them", lines[0], columns)
	}
	var rows []map[string]string
	for _, line := range lines[1:] {
		row, cells := map[string]string{}, []rune(line)
		for i, name := range columns {
			from, to := strings.Index(lines[0], name), len(cells)
			if i+1 < len(columns) {
				to = min(to, strings.Index(lines[0], columns[i+1]))
			}
			row[name] = strings.TrimSpace(string(cells[min(from, to):to]))
		}
		rows = append(rows, row)
	}
	return rows
}

func column(t *testing.T, stdout, name string) []string {
	t.Helper()
	var cells []string
	for _, row := range tableOf(t, stdout) {
		cells = append(cells, row[name])
	}
	return cells
}

func listedIn(t *testing.T, stdout string) *tsunev1.ListJobsResponse {
	t.Helper()
	requireJSONLayout(t, stdout)
	list := &tsunev1.ListJobsResponse{}
	if err := protojson.Unmarshal([]byte(stdout), list); err != nil {
		t.Fatal(err)
	}
	return list
}

func idsOf(list *tsunev1.ListJobsResponse) []string {
	var ids []string
	for _, job := range list.Jobs {
		ids = append(ids, job.Id)
	}
	return ids
}

func numberedID(number int) string { return fmt.Sprintf("j_%016x", number) }

func (p *jobsPlane) add(state tsunev1.JobState, group tsunev1.JobGroup, change func(*tsunev1.Job)) string {
	page := jobIn(numberedID(len(p.jobs)+1), state, group)
	page.Job.CreatedAt = timestamppb.New(startedAt.Add(time.Duration(len(p.jobs)) * time.Minute))
	if change != nil {
		change(page.Job)
	}
	p.jobs = append(p.jobs, page)
	return page.Job.Id
}

func eachKindOfJob() (plane *jobsPlane, ids map[string]string) {
	plane, ids = &jobsPlane{}, map[string]string{}
	elsewhere := func(job *tsunev1.Job) { job.Repository, job.Source = "owner/other", "linear" }
	ids["done"] = plane.add(stateDone, inEnded, elsewhere)
	ids["failed"] = plane.add(stateFailed, inFailed, nil)
	ids["waiting"] = plane.add(stateWaiting, inNeedsPerson, nil)
	ids["running"] = plane.add(stateRunning, inWorking, elsewhere)
	ids["held"] = plane.add(statePRReady, inNeedsPerson, elsewhere)
	ids["checked"] = plane.add(statePRReady, inWorking, nil)
	ids["queued"] = plane.add(stateQueued, inWorking, nil)
	ids["cancelled"] = plane.add(stateCancelled, inEnded, nil)
	return plane, ids
}

func TestTheListShowsWhatNeedsAPersonFirst(t *testing.T) {
	plane, ids := eachKindOfJob()
	url := plane.serve(t).URL
	var want []string
	for _, name := range []string{"waiting", "held", "failed", "running", "checked", "queued", "cancelled", "done"} {
		want = append(want, ids[name])
	}
	stdout := requireAnswer(t, runJob(t, url, "list"))
	if got := column(t, stdout, "ID"); !slices.Equal(got, want) {
		t.Errorf("the list has %q, want %q: needs a person, failed, working, ended", got, want)
	}
	groups := []string{"needs-person", "needs-person", "failed", "working", "working", "working", "ended", "ended"}
	if got := column(t, stdout, "GROUP"); !slices.Equal(got, groups) {
		t.Errorf("the groups are %q, want %q", got, groups)
	}
	if got := idsOf(listedIn(t, requireAnswer(t, runJob(t, url, "list", "--json")))); !slices.Equal(got, want) {
		t.Errorf("the JSON has %q, want the order of the text", got)
	}
}

func TestARowOfTheListHasWhatNamesTheJob(t *testing.T) {
	plane := &jobsPlane{}
	id := plane.add(stateWaiting, inNeedsPerson, func(job *tsunev1.Job) {
		job.Title, job.Pipeline = "Größe "+hostile+"\n"+numberedID(9)+"  ended", ""
		job.UpdatedAt = timestamppb.New(time.Date(2026, 12, 1, 23, 30, 0, 0, time.FixedZone("", -3600)))
	})
	rows := tableOf(t, requireAnswer(t, plane.run(t, "list")))
	want := map[string]string{
		"ID": id, "GROUP": "needs-person", "STATE": "waiting", "REPOSITORY": "owner/repo", "PIPELINE": "-",
		"TITLE": "Größe " + hostileLine + " " + numberedID(9) + "  ended", "UPDATED": "2026-12-02T00:30:00Z",
	}
	if len(rows) != 1 || fmt.Sprint(rows[0]) != fmt.Sprint(want) {
		t.Errorf("the rows are %q, want one, %q", rows, want)
	}
}

func TestTheListKeepsOnlyTheJobsThatAPersonAsksFor(t *testing.T) {
	plane, ids := eachKindOfJob()
	url := plane.serve(t).URL
	for _, test := range []struct {
		flags string
		want  []string
	}{
		{"--group needs-person", []string{"waiting", "held"}},
		{"--group failed", []string{"failed"}},
		{"--group working", []string{"running", "checked", "queued"}},
		{"--group ended", []string{"done", "cancelled"}},
		{"--group needs-person --group failed", []string{"waiting", "held", "failed"}},
		{"--group working --group ended", []string{"running", "checked", "queued", "done", "cancelled"}},
		{"--group working --repo owner/other", []string{"running"}},
		{"--group ended --source linear", []string{"done"}},
		{"--state waiting", []string{"waiting"}},
		{"--state running --state failed", []string{"running", "failed"}},
		{"--state done --repo owner/repo", nil},
		{"--repo owner/other", []string{"done", "running", "held"}},
		{"--source linear", []string{"done", "running", "held"}},
		{"--all", []string{"done", "failed", "waiting", "running", "held", "checked", "queued", "cancelled"}},
	} {
		t.Run(test.flags, func(t *testing.T) {
			args := append([]string{"list"}, strings.Fields(test.flags)...)
			var want []string
			for _, name := range test.want {
				want = append(want, ids[name])
			}
			slices.Sort(want)
			asJSON := listedIn(t, requireAnswer(t, runJob(t, url, append(args, "--json")...)))
			if got := slices.Sorted(slices.Values(idsOf(asJSON))); !slices.Equal(got, want) || int(asJSON.Total) != len(want) || asJSON.HasMore {
				t.Errorf("the JSON has %q, a total of %d and more = %v, want %q and no more", got, asJSON.Total, asJSON.HasMore, want)
			}
			text := runJob(t, url, args...)
			if len(want) == 0 {
				requireNote(t, text, "")
				return
			}
			if got := slices.Sorted(slices.Values(column(t, requireAnswer(t, text), "ID"))); !slices.Equal(got, want) {
				t.Errorf("the text has %q, want %q", got, want)
			}
		})
	}
}

func TestAPersonCanFilterByEachWordOfTheList(t *testing.T) {
	plane, _ := eachKindOfJob()
	url := plane.serve(t).URL
	for _, row := range tableOf(t, requireAnswer(t, runJob(t, url, "list"))) {
		for flag, name := range map[string]string{"--group": "GROUP", "--state": "STATE", "--repo": "REPOSITORY"} {
			got := runJob(t, url, "list", flag, row[name])
			if got.code != 0 || !slices.Contains(column(t, got.stdout, "ID"), row["ID"]) {
				t.Errorf("job list %s %s gives %+v, want the job that shows this word", flag, row[name], got)
			}
		}
	}
}

func TestAnEmptyListIsNoError(t *testing.T) {
	url := (&jobsPlane{}).serve(t).URL
	for _, flags := range [][]string{nil, {"--all"}, {"--group", "needs-person"}, {"--group", "failed"}, {"--state", "waiting"}} {
		requireNote(t, runJob(t, url, append([]string{"list"}, flags...)...), "")
		list := requireAnswer(t, runJob(t, url, append([]string{"list", "--json"}, flags...)...))
		if !strings.Contains(list, `"jobs": []`) || listedIn(t, list).Total != 0 {
			t.Errorf("%q: the JSON is %s, want an empty list", flags, list)
		}
	}
}

func manyJobs() *jobsPlane {
	plane := &jobsPlane{}
	for range 25 {
		plane.add(stateDone, inEnded, nil)
	}
	for range 60 {
		plane.add(stateFailed, inFailed, nil)
	}
	for i := range 240 {
		if i%2 == 0 {
			plane.add(statePRReady, inNeedsPerson, nil)
		} else {
			plane.add(statePRReady, inWorking, nil)
		}
	}
	return plane
}

func TestTheListHasEachActiveJobAndSaysThatOldOnesAreLeftOut(t *testing.T) {
	url := manyJobs().serve(t).URL
	text := runJob(t, url, "list")
	requireNote(t, text, text.stdout, "--all")
	active := 0
	for _, group := range column(t, text.stdout, "GROUP") {
		if group == "needs-person" || group == "working" {
			active++
		}
	}
	if rows := len(tableOf(t, text.stdout)); active != 240 || rows != 260 {
		t.Errorf("the list has %d active jobs in %d rows, want each of the 240, and the newest 20 of the others", active, rows)
	}
	if list := listedIn(t, requireAnswer(t, runJob(t, url, "list", "--json"))); len(list.Jobs) != 260 || !list.HasMore || list.Total != 325 {
		t.Errorf("the JSON has %d of %d jobs and more = %v, want 260 of 325 and more", len(list.Jobs), list.Total, list.HasMore)
	}
}

func TestTheListGoesThroughItsPages(t *testing.T) {
	url := manyJobs().serve(t).URL
	for _, test := range []struct {
		flags string
		page  int
		total int
	}{
		{"--group failed", 50, 60},
		{"--group failed --limit 25", 25, 60},
		{"--group ended --limit 200", 25, 25},
		{"--group needs-person --limit 50", 50, 120},
		{"--group working --limit 7", 7, 120},
		{"--state failed", 50, 60},
		{"--state pr_ready --limit 100", 100, 240},
		{"--all", 50, 325},
		{"--limit 100", 100, 325},
	} {
		t.Run(test.flags, func(t *testing.T) {
			var seen []string
			for offset := 0; offset < test.total; offset += test.page {
				args := append([]string{"list", "--offset", fmt.Sprint(offset)}, strings.Fields(test.flags)...)
				want, more := min(test.page, test.total-offset), offset+test.page < test.total
				text := runJob(t, url, args...)
				if more {
					requireNote(t, text, text.stdout, fmt.Sprint(test.total), "--offset")
				} else if text.code != 0 {
					t.Fatalf("got %+v, want the last page", text)
				}
				ids := column(t, text.stdout, "ID")
				list := listedIn(t, requireAnswer(t, runJob(t, url, append(args, "--json")...)))
				if len(ids) != want || !slices.Equal(ids, idsOf(list)) || int(list.Total) != test.total || list.HasMore != more {
					t.Fatalf("the page from %d has %d jobs as text, and %d of %d with more = %v as JSON; want %d of %d, more = %v",
						offset, len(ids), len(list.Jobs), list.Total, list.HasMore, want, test.total, more)
				}
				seen = append(seen, ids...)
			}
			slices.Sort(seen)
			if found := len(slices.Compact(seen)); found != test.total {
				t.Errorf("the pages have %d jobs, want %d", found, test.total)
			}
		})
	}
}

func TestAWrongFilterIsWrongUse(t *testing.T) {
	plane, _ := eachKindOfJob()
	url := plane.serve(t).URL
	for flags, says := range map[string]string{
		"--group person": "needs-person", "--group UNSPECIFIED": "needs-person", "--state nosuch": "waiting", "--state unspecified": "waiting",
		"--limit 0": "200", "--limit -1": "200", "--limit 201": "200", "--group working --limit 201": "200",
		"--offset -1": "", "--limit many": "", "extra": "",
	} {
		t.Run(flags, func(t *testing.T) {
			args := append([]string{"list"}, strings.Fields(flags)...)
			requireTextError(t, runJob(t, url, args...), 2)
			if message := requireError(t, runJob(t, url, append(args, "--json")...), 2, "usage"); !strings.Contains(message, says) {
				t.Errorf("message = %q, want it to name what is allowed, such as %s", message, says)
			}
		})
	}
}

func TestOnlyATerminalCutsATitle(t *testing.T) {
	plane := &jobsPlane{}
	title := strings.Repeat("Größe ändern ", 30) + "end"
	id := plane.add(stateWaiting, inNeedsPerson, func(job *tsunev1.Job) { job.Title = title })
	url := plane.serve(t).URL
	piped := requireAnswer(t, runJob(t, url, "list"))
	if got := column(t, piped, "TITLE"); got[0] != title {
		t.Errorf("a pipe gets the title %q, want all of it", got[0])
	}
	for columns, cut := range map[uint16]bool{0: false, 140: true, 1000: false} {
		_, seen := runOnTerminal(t, terminalSize{columns, 24}, jobArgs(url, "list")...)
		row := tableOf(t, seen)[0]
		if row["ID"] != id || row["UPDATED"] != "2026-12-01T10:00:00Z" || !strings.HasPrefix(row["TITLE"], "Größe") {
			t.Errorf("a terminal of %d columns shows %q, want the whole ID and time, and the start of the title", columns, row)
		}
		if !cut && seen != piped {
			t.Errorf("a terminal of %d columns shows %q, want the text of a pipe", columns, seen)
		}
		for line := range strings.Lines(seen) {
			if width := utf8.RuneCountInString(strings.TrimSuffix(line, "\n")); cut && width > int(columns) {
				t.Errorf("a line has %d characters on a terminal of %d", width, columns)
			}
		}
	}
	if _, seen := runOnTerminal(t, terminalSize{20, 24}, jobArgs(url, "list")...); !strings.Contains(seen, id) {
		t.Errorf("a narrow terminal shows %q, want the whole ID", seen)
	}
}

func TestTheListShowsAJobOfAGroupAndAStateThatThisProgramDoesNotKnow(t *testing.T) {
	plane := &jobsPlane{}
	plane.add(stateFailed, inFailed, nil)
	id := plane.add(stateRunning, 9, nil)
	plane.jobs[1].Job.State = 42
	url := plane.serve(t).URL
	rows := tableOf(t, requireAnswer(t, runJob(t, url, "list")))
	if len(rows) != 2 || rows[0]["ID"] != id || rows[0]["GROUP"] != "unknown (9)" || rows[0]["STATE"] != "unknown (42)" {
		t.Errorf("the rows are %q, want the unknown one first, as in the web app", rows)
	}
	var list struct{ Jobs []struct{ Group, State any } }
	if err := json.Unmarshal([]byte(requireAnswer(t, runJob(t, url, "list", "--json"))), &list); err != nil || list.Jobs[0].Group != float64(9) || list.Jobs[0].State != float64(42) {
		t.Errorf("the JSON has %+v (%v), want the numbers", list, err)
	}
}
