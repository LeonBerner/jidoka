package fakeforgejo

import "net/http"

func (s *Server) getBranch(w http.ResponseWriter, r *http.Request, repo *Repo) {
	branch := r.PathValue("branch")
	sha := repo.revParse(branch)
	if repo.Remote != "" && sha == "" {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": branch, "protected": repo.Protected && branch == repo.DefaultBranch, "commit": map[string]string{"id": sha}})
}

// deleteBranch deletes a branch from the repository's Remote. Forgejo answers
// 404 for a branch that is not there, and 403 for the default branch.
func (s *Server) deleteBranch(w http.ResponseWriter, r *http.Request, repo *Repo) {
	branch := r.PathValue("branch")
	switch {
	case branch == repo.DefaultBranch:
		writeError(w, http.StatusForbidden, "can not delete default branch")
	case repo.revParse(branch) == "":
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
	default:
		repo.git("update-ref", "-d", "refs/heads/"+branch)
		w.WriteHeader(http.StatusNoContent)
	}
}
