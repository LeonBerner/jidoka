package fakeforgejo

import (
	"net/http"
	"os/exec"
	"strings"
)

// getContents answers an entry at a ref of the repository's Remote, as
// Forgejo's contents route does: a file's type and blob ID, or a directory's
// entries as a list. The ref is the default branch when the query names none.
func (s *Server) getContents(w http.ResponseWriter, r *http.Request, repo *Repo) {
	ref, path := repo.at(r)
	entry := strings.Fields(repo.git("--literal-pathspecs", "ls-tree", "--end-of-options", ref, "--", path))
	if len(entry) < 3 {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	if entry[1] == "tree" {
		entries := []map[string]string{}
		for _, line := range strings.Split(repo.git("ls-tree", "--end-of-options", entry[2]), "\n") {
			if fields := strings.Fields(line); len(fields) == 4 {
				entries = append(entries, map[string]string{"name": fields[3], "path": path + "/" + fields[3], "type": contentType(fields[0], fields[1]), "sha": fields[2]})
			}
		}
		writeJSON(w, http.StatusOK, entries)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": path[strings.LastIndex(path, "/")+1:], "path": path, "type": contentType(entry[0], entry[1]), "sha": entry[2]})
}

// contentType is Forgejo's name for a tree entry's mode and type.
func contentType(mode, kind string) string {
	switch {
	case kind == "tree":
		return "dir"
	case kind == "commit":
		return "submodule"
	case mode == "120000":
		return "symlink"
	default:
		return "file"
	}
}

// getRaw answers a file's bytes at a ref of the repository's Remote, as
// Forgejo's raw route does. A directory, like a missing path, is not found.
func (s *Server) getRaw(w http.ResponseWriter, r *http.Request, repo *Repo) {
	ref, path := repo.at(r)
	blob := repo.git("rev-parse", "--verify", "--quiet", "--end-of-options", ref+":"+path)
	if blob == "" || repo.git("cat-file", "-t", blob) != "blob" {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	body, err := exec.Command("git", "--git-dir", repo.Remote, "cat-file", "blob", blob).Output()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(body)
}

// at is the ref and the file's path a file route names.
func (repo *Repo) at(r *http.Request) (ref, path string) {
	ref = r.URL.Query().Get("ref")
	if ref == "" {
		ref = repo.DefaultBranch
	}
	return ref, r.PathValue("path")
}
