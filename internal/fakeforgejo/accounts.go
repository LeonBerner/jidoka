package fakeforgejo

import (
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) AddAccount(login string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := UserID(login)
	s.accounts[id] = login
	return id
}

func (s *Server) RenameAccount(id int64, login string) {
	s.Update(func() { s.accounts[id] = login })
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("username")
	for id, has := range s.accounts {
		if strings.EqualFold(has, login) {
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "login": has, "email": emailFor(r, has)})
			return
		}
	}
	if strings.EqualFold(s.user.Login, login) {
		writeJSON(w, http.StatusOK, account(s.user.Login))
		return
	}
	writeError(w, http.StatusNotFound, "The target couldn't be found.")
}

const NoReplyDomain = "hidden.forgejo.test"

// Forgejo shows a person's own address to anyone signed in, and the no-reply
// one to anyone else.
func emailFor(r *http.Request, login string) string {
	if r.Header.Get("Authorization") == "" {
		return strings.ToLower(login) + "@" + NoReplyDomain
	}
	return login + "@personal.example.test"
}

func (s *Server) searchAccounts(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("uid"), 10, 64)
	found := []map[string]any{}
	if login, ok := s.accounts[id]; ok {
		found = append(found, map[string]any{"id": id, "login": login})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": found})
}
