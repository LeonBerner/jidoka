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
	writeJSON(w, http.StatusOK, map[string]any{"name": branch, "protected": repo.Protected && branch == repo.DefaultBranch, "commit": map[string]string{"id": repo.revParse(branch)}})
}

// deleteBranch answers as Forgejo's DeleteBranch does: it refuses the default
// branch and a protected one, and a branch that is gone is not found.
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

// hasBranch reports whether the repository has a branch: on its Remote when
// it has one, and otherwise unless it was deleted.
func (repo *Repo) hasBranch(branch string) bool {
	if repo.Remote != "" {
		return repo.revParse(branch) != ""
	}
	return !slices.Contains(repo.DeletedBranches, branch)
}
