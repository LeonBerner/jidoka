package engine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type oneJob struct{}

func (oneJob) Job(_ context.Context, id string) (jobstore.Job, error) {
	if id != "job-1" {
		return jobstore.Job{}, jobstore.ErrNotFound
	}
	return jobstore.Job{ID: id, Repo: "owner/repo"}, nil
}

type answers struct {
	refusal error
	may     bool
	unread  error
}

func (a answers) Check(context.Context, access.Request) error {
	return a.refusal
}

func (a answers) MayRead(context.Context, jobs.ActsFor, string) (bool, error) {
	return a.may, a.unread
}

func TestAJobThatTheAskerCannotReadIsNotFound(t *testing.T) {
	refusal := &access.Refusal{Reason: "may only read it"}
	for name, test := range map[string]struct {
		id     string
		answer answers
		want   error
	}{
		"a job that does not exist":         {id: "job-2", want: jobstore.ErrNotFound},
		"a job that they can write to":      {id: "job-1"},
		"a job that they can only read":     {id: "job-1", answer: answers{refusal: refusal, may: true}, want: refusal},
		"a job that is hidden from them":    {id: "job-1", answer: answers{refusal: refusal}, want: jobstore.ErrNotFound},
		"a forge that does not say who may": {id: "job-1", answer: answers{refusal: refusal, unread: errors.New("no answer")}, want: engine.ErrReadUnanswered},
	} {
		t.Run(name, func(t *testing.T) {
			job, err := engine.JobAccess{Jobs: oneJob{}, Access: test.answer}.Writable(t.Context(), test.id, jobs.ActsForUser("user"), "merge a pull request")
			if !errors.Is(err, test.want) || (err == nil) != (job.ID == "job-1") {
				t.Fatalf("Writable = %q, %v; want %v", job.ID, err, test.want)
			}
		})
	}
}
