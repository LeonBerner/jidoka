package fakeforgejo

import (
	"net/http"
	"strconv"
	"strings"
)

// AddAccount gives the server a person with login, whose ID is UserID(login),
// and returns that ID.
func (s *Server) AddAccount(login string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := UserID(login)
	s.accounts[id] = login
	return id
}

// RenameAccount gives the person with an ID another login. They keep their
// ID, so it is no longer UserID of their login.
func (s *Server) RenameAccount(id int64, login string) {
	s.Update(func() { s.accounts[id] = login })
}

// getAccount answers /users/{username} with the person who has the login now,
// in any case, or the token's own account.
func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("username")
	for id, has := range s.accounts {
		if strings.EqualFold(has, login) {
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "login": has})
			return
		}
	}
	if strings.EqualFold(s.user.Login, login) {
		writeJSON(w, http.StatusOK, account(s.user.Login))
		return
	}
	writeError(w, http.StatusNotFound, "The target couldn't be found.")
}

// searchAccounts answers /users/search?uid= as Forgejo does: an envelope
// holding the person with that ID, or no one.
func (s *Server) searchAccounts(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("uid"), 10, 64)
	found := []map[string]any{}
	if login, ok := s.accounts[id]; ok {
		found = append(found, map[string]any{"id": id, "login": login})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": found})
}

// Team is an organization's team with access to a repository. Units are what
// it may do to each part of the repository, such as repo.code, and Permission
// the one Forgejo sums them up as.
type Team struct {
	Name       string            `json:"name"`
	Permission string            `json:"permission"`
	Units      map[string]string `json:"units_map"`
}

// getPermission answers as Forgejo does: an account no one has is not found,
// and only an admin of the repository may ask about anyone but themselves.
func (s *Server) getPermission(w http.ResponseWriter, r *http.Request, repo *Repo) {
	login := r.PathValue("username")
	for id, has := range s.accounts {
		if !strings.EqualFold(has, login) {
			continue
		}
		if !repo.Admin && !strings.EqualFold(has, s.user.Login) {
			writeError(w, http.StatusForbidden, "Only admins can query all permissions, repo admins can query all repo permissions, collaborators can query only their own")
			return
		}
		permission := repo.Permissions[id]
		if permission == "" {
			permission = "none"
		}
		writeJSON(w, http.StatusOK, map[string]any{"permission": permission, "role_name": permission, "user": map[string]any{"id": id, "login": has}})
		return
	}
	writeError(w, http.StatusNotFound, "user does not exist [uid: 0, name: "+login+"]")
}

func (s *Server) listTeams(w http.ResponseWriter, _ *http.Request, repo *Repo) {
	if repo.Teams == nil {
		writeError(w, http.StatusMethodNotAllowed, "repo is not owned by an organization")
		return
	}
	writeJSON(w, http.StatusOK, repo.Teams)
}
