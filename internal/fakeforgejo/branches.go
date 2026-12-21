package fakeforgejo

import (
	"net/http"
	"slices"
)

func (s *Server) getBranch(w http.ResponseWriter, r *http.Request, repo *Repo) {
	branch := r.PathValue("branch")
	if !repo.hasBranch(branch) {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	required, contexts := 0, []string{}
	if branch == repo.DefaultBranch {
		required = repo.RequiredApprovals
		contexts = append(contexts, repo.RequiredChecks...)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":                  branch,
		"protected":             (repo.Protected || len(contexts) > 0) && branch == repo.DefaultBranch,
		"required_approvals":    required,
		"enable_status_check":   len(contexts) > 0,
		"status_check_contexts": contexts,
		"commit":                map[string]string{"id": repo.revParse(branch)},
	})
}

// As Forgejo's DeleteBranch does, deleteBranch refuses the default branch and a
// protected one, and answers not found for a branch that is gone.
func (s *Server) deleteBranch(w http.ResponseWriter, r *http.Request, repo *Repo) {
	branch := r.PathValue("branch")
	switch {
	case !repo.hasBranch(branch):
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
	case branch == repo.DefaultBranch:
		writeError(w, http.StatusForbidden, "can not delete default branch")
	default:
		if repo.Remote != "" {
			repo.git("update-ref", "-d", "refs/heads/"+branch)
		}
		repo.DeletedBranches = append(repo.DeletedBranches, branch)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (repo *Repo) hasBranch(branch string) bool {
	if repo.Remote != "" {
		return repo.revParse(branch) != ""
	}
	return !slices.Contains(repo.DeletedBranches, branch)
}
