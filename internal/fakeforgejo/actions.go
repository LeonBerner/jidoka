package fakeforgejo

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Run is a Forgejo Actions run. A commit status links it by Number, its number
// in the repository, and the API finds its jobs by ID.
type Run struct {
	ID, Number int64
	Jobs       []Job
}

type Job struct {
	ID  int64
	Log string
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request, repo *Repo) {
	number := r.URL.Query().Get("run_number")
	runs := []map[string]any{}
	for _, run := range repo.Runs {
		if number == "" || number == strconv.FormatInt(run.Number, 10) {
			runs = append(runs, map[string]any{"id": run.ID, "index_in_repo": run.Number})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflow_runs": runs, "total_count": len(runs)})
}

// listRunJobs answers every job at once, as Forgejo does.
func (s *Server) listRunJobs(w http.ResponseWriter, r *http.Request, repo *Repo) {
	for _, run := range repo.Runs {
		if s.NoJobLogs || r.PathValue("id") != strconv.FormatInt(run.ID, 10) {
			continue
		}
		jobs := []map[string]any{}
		for _, job := range run.Jobs {
			jobs = append(jobs, map[string]any{"id": job.ID, "run_id": run.ID})
		}
		writeJSON(w, http.StatusOK, jobs)
		return
	}
	writeError(w, http.StatusNotFound, "The target couldn't be found.")
}

func (s *Server) getJobLog(w http.ResponseWriter, r *http.Request, repo *Repo) {
	for _, run := range repo.Runs {
		for _, job := range run.Jobs {
			if !s.NoJobLogs && r.PathValue("id") == strconv.FormatInt(job.ID, 10) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				http.ServeContent(w, r, "job.log", time.Time{}, strings.NewReader(job.Log))
				return
			}
		}
	}
	writeError(w, http.StatusNotFound, "The target couldn't be found.")
}
