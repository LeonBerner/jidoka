package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

var namesAJob = []string{"show", "log"}

const (
	groupsSince   = 4
	prefixesSince = 7
)

func planeWithIDs(ids ...string) *jobsPlane {
	plane := &jobsPlane{events: map[string][]*tsunev1.RunEvent{}}
	for _, id := range ids {
		page := jobIn(id, stateFailed, inFailed)
		page.Job.Title = "The work of " + id
		run := runIn("run_"+strings.TrimPrefix(id, "j_"), tsunev1.RunState_RUN_STATE_FAILED)
		page.Runs = []*tsunev1.Run{run}
		plane.jobs = append(plane.jobs, page)
		plane.events[run.Id] = numbered(outputs("The output of " + id + "\n"))
	}
	return plane
}

func TestAPersonNamesAJobByItsIDTheStartOfItOrItsBranch(t *testing.T) {
	url := planeWithIDs("j_5be3000000000001", jobID, otherJob).serve(t).URL
	for _, command := range namesAJob {
		t.Run(command, func(t *testing.T) {
			want := requireAnswer(t, runJob(t, url, command, jobID))
			if !strings.Contains(want, "of "+jobID) || strings.Contains(want, otherJob) {
				t.Fatalf("the ID gives %q, want only the job that it names", want)
			}
			for _, name := range []string{"j_5be2", "5be2", "5be2d863b6ca1daf", "j_5be2d863b6ca1da", "tsune/" + jobID} {
				for _, form := range textAndJSON {
					byID, byName := runJob(t, url, append([]string{command, jobID}, form...)...), runJob(t, url, append([]string{command, name}, form...)...)
					if byName.code != 0 || byName != byID {
						t.Errorf("%s %q gives %+v, want the answer of the whole ID", name, form, byName)
					}
				}
			}
		})
	}
}

func TestANameWithTwoMatchesListsThemAndPicksNone(t *testing.T) {
	const second = "j_5be2ffffffffffff"
	plane := planeWithIDs(jobID, second, otherJob)
	plane.jobs[0].Job.Title = "Retry" + hostile + "\ntsune: merged"
	url := plane.serve(t).URL
	for _, command := range namesAJob {
		t.Run(command, func(t *testing.T) {
			text := runJob(t, url, command, "5be2")
			requireTextError(t, text, 2)
			message := requireError(t, runJob(t, url, command, "5be2", "--json"), 2, "usage")
			for _, said := range []string{text.stderr, message} {
				for _, want := range []string{jobID, second, "Retry" + hostileLine, "The work of " + second} {
					if !strings.Contains(said, want) {
						t.Errorf("the command says %q, want %q in it", said, want)
					}
				}
				if strings.Contains(said, otherJob) {
					t.Errorf("the command says %q, want only the jobs that match", said)
				}
			}
			if strings.Contains(text.stderr, "\ntsune: merged") {
				t.Errorf("a title starts a line of its own: %q", text.stderr)
			}
		})
	}
}

func TestANameWithNoMatchIsNotFound(t *testing.T) {
	url := planeWithIDs(otherJob).serve(t).URL
	for _, command := range namesAJob {
		for _, name := range []string{jobID, "j_5be2", "5be2", "tsune/" + jobID} {
			t.Run(command+" "+name, func(t *testing.T) {
				text := runJob(t, url, command, name)
				requireTextError(t, text, 3)
				message := requireError(t, runJob(t, url, command, name, "--json"), 3, "not_found")
				for _, said := range []string{text.stderr, message} {
					if !strings.Contains(said, strings.TrimPrefix(name, "tsune/")) || strings.Contains(said, otherJob) {
						t.Errorf("the command says %q, want the name %s and no other job", said, name)
					}
				}
			})
		}
	}
}

func TestANameThatCannotBeTheStartOfAnIDIsWrongUse(t *testing.T) {
	url := planeWithIDs(jobID).serve(t).URL
	for _, command := range namesAJob {
		for _, name := range []string{"", "j_", "5be", "j_5be", "tsune/", "5be%", "5be_2", "%%%%", "____", "1", "Add a retry", "main", "tsune/tsune/" + jobID, lastRun} {
			t.Run(command+" "+name, func(t *testing.T) {
				requireTextError(t, runJob(t, url, command, name), 2)
				requireError(t, runJob(t, url, command, name, "--json"), 2, "usage")
			})
		}
		for _, args := range [][]string{{command}, {command, jobID, otherJob}, {command, jobID, "--nope"}} {
			requireError(t, runJob(t, url, append(args, "--json")...), 2, "usage")
		}
	}
}

func TestACommandNeverTakesAJobThatTheNameDoesNotMatch(t *testing.T) {
	plane := planeWithIDs(otherJob)
	plane.ignoresPrefix = true
	url := plane.serve(t).URL
	for _, command := range namesAJob {
		got := runJob(t, url, command, "5be2")
		requireTextError(t, got, 3)
		if strings.Contains(got.stderr, otherJob) {
			t.Errorf("%s says %q, want nothing of a job with another ID", command, got.stderr)
		}
	}
}

func TestACommandNeedsAServerThatHasWhatItReads(t *testing.T) {
	plane := planeWithIDs(jobID)
	for _, test := range []struct {
		args  []string
		since int32
	}{
		{[]string{"list"}, groupsSince},
		{[]string{"show", "5be2"}, prefixesSince},
		{[]string{"log", "5be2"}, prefixesSince},
	} {
		t.Run(test.args[0], func(t *testing.T) {
			at := func(server int32) *recordingServer {
				real := clientRevision
				defer func() { clientRevision = real }()
				clientRevision = revision.Side{Revision: server, OldestAccepted: 1}
				return plane.serve(t)
			}
			old := at(test.since - 1)
			got := runJob(t, old.URL, test.args...)
			requireTextError(t, got, 7)
			if !strings.Contains(got.stderr, "update the server") {
				t.Errorf("stderr = %q, want it to say \"update the server\"", got.stderr)
			}
			requireError(t, runJob(t, old.URL, append(test.args, "--json")...), 7, "revision")
			for _, call := range old.seen() {
				if call.path != getServerPath {
					t.Errorf("the command calls %s on a server that is too old", call.path)
				}
			}
			requireAnswer(t, runJob(t, at(test.since).URL, test.args...))
		})
	}
}

func TestAPersonCanCopyTheIDOfTheListIntoEachCommand(t *testing.T) {
	url := planeWithIDs(jobID, "j_5be2ffffffffffff").serve(t).URL
	ids := column(t, requireAnswer(t, runJob(t, url, "list")), "ID")
	slices.Sort(ids)
	if !slices.Equal(ids, []string{jobID, "j_5be2ffffffffffff"}) {
		t.Fatalf("the list has the IDs %q, want each whole ID", ids)
	}
	for _, id := range ids {
		for _, command := range namesAJob {
			if said := requireAnswer(t, runJob(t, url, command, id)); !strings.Contains(said, "of "+id) {
				t.Errorf("%s %s says %q, want this job", command, id, said)
			}
		}
	}
}
