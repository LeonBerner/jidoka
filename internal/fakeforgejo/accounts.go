package fakeforgejo

import (
	"net/http"
	"strconv"
	"strings"
)

// AddAccount returns the account's ID, which is UserID(login).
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

// getAccount matches the login in any case.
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

// NoReplyDomain is the domain of the address the fake gives people in place of
// their own, as Forgejo's NO_REPLY_ADDRESS setting is.
const NoReplyDomain = "hidden.forgejo.test"

// emailFor is a person's own address to anyone signed in, and their no-reply
// one to anyone else, as Forgejo shows a person who does not hide theirs.
func emailFor(r *http.Request, login string) string {
	if r.Header.Get("Authorization") == "" {
		return strings.ToLower(login) + "@" + NoReplyDomain
	}
	return login + "@personal.example.test"
}

// Forgejo answers /users/search?uid= with an envelope holding the person with
// that ID, or no one.
func (s *Server) searchAccounts(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("uid"), 10, 64)
	found := []map[string]any{}
	if login, ok := s.accounts[id]; ok {
		found = append(found, map[string]any{"id": id, "login": login})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": found})
}
