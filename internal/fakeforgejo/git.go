package fakeforgejo

import (
	"net/http"
	"net/http/cgi"
	"os/exec"
	"path/filepath"
	"strings"
)

// serveGit answers git's HTTP protocol from Remote, for the account and token
// that git sends as a password. It takes a push too, as Forgejo does.
func (s *Server) serveGit(w http.ResponseWriter, r *http.Request) {
	owner, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	name, path, ok := strings.Cut(rest, ".git/")
	repo := s.repos[key(owner, name)]
	if login, password, _ := r.BasicAuth(); login != s.user.Login || password != s.Token {
		w.Header().Set("WWW-Authenticate", `Basic realm="Forgejo"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !ok || repo == nil || repo.Remote == "" {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	git, err := exec.LookPath("git")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	root := "/" + owner + "/" + name + ".git"
	(&cgi.Handler{
		Path: git, Args: []string{"http-backend"}, Root: root,
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Clean(repo.Remote), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + s.user.Login, "GIT_PROTOCOL=" + r.Header.Get("Git-Protocol"), "PATH_TRANSLATED=" + filepath.Join(repo.Remote, path)},
	}).ServeHTTP(w, r)
}
