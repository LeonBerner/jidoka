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
