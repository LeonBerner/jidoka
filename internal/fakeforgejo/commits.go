package fakeforgejo

import (
	"net/http"
	"strings"
)

// commits reads commits from the remote with git log.
func (repo *Repo) commits(args ...string) []map[string]any {
	commits := []map[string]any{}
	log := repo.git(append([]string{"log", "-z", "--format=%H%n%P%n%aI%n%cI%n%B"}, args...)...)
	for entry := range strings.SplitSeq(log, "\x00") {
		fields := strings.SplitN(entry, "\n", 5)
		if len(fields) < 5 {
			continue
		}
		parents := []map[string]string{}
		for _, parent := range strings.Fields(fields[1]) {
			parents = append(parents, map[string]string{"sha": parent})
		}
		commits = append(commits, map[string]any{
			"sha":      fields[0],
			"html_url": "https://forgejo.test/" + repo.Owner + "/" + repo.Name + "/commit/" + fields[0],
			"parents":  parents,
			"author":   nil,
			"commit": map[string]any{
				"message":   fields[4],
				"author":    map[string]any{"date": fields[2]},
				"committer": map[string]any{"date": fields[3]},
			},
		})
	}
	return commits
}

func (s *Server) listRepoCommits(w http.ResponseWriter, r *http.Request, repo *Repo) {
	branch := r.URL.Query().Get("sha")
	if branch == "" {
		branch = repo.DefaultBranch
	}
	head := repo.git("rev-parse", "--verify", "--quiet", "--end-of-options", branch+"^{commit}")
	if head == "" {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	writePage(w, r, s.pageSize(), repo.commits(head))
}

// Forgejo finds a pull request only by the one commit that it records for the
// merge.
func (s *Server) getCommitPull(w http.ResponseWriter, r *http.Request, repo *Repo) {
	for _, pull := range repo.Pulls {
		if pull.Merged && pull.MergeSHA == r.PathValue("ref") {
			s.getPull(w, r, repo, pull)
			return
		}
	}
	writeError(w, http.StatusNotFound, "pull request does not exist")
}
