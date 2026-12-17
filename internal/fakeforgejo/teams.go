package fakeforgejo

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
)

// Team is an organization's team with access to a repository. Units are what
// it may do to each part of the repository, such as repo.code: none, read,
// write, admin or owner.
type Team struct {
	ID    int64             `json:"id"`
	Name  string            `json:"name"`
	Units map[string]string `json:"units_map"`
	// Members are account IDs.
	Members []int64 `json:"-"`
}

var modes = []string{"", "none", "read", "write", "admin", "owner"}

func atLeast(mode, least string) bool {
	return slices.Index(modes, mode) >= slices.Index(modes, least)
}

// access is the mode Forgejo sums up what an account may do on the whole
// repository as. A team counts as the least of its units that is not none.
func (repo *Repo) access(id int64) string {
	most := repo.Collaborators[id]
	for _, team := range repo.Teams {
		least := ""
		for _, mode := range team.Units {
			if atLeast(mode, "read") && (least == "" || !atLeast(mode, least)) {
				least = mode
			}
		}
		if slices.Contains(team.Members, id) && atLeast(least, most) {
			most = least
		}
	}
	return most
}

// listAssignees lists who issues can be assigned to: whoever may write, and
// the members of a team that may write any unit or read pull requests.
func (s *Server) listAssignees(w http.ResponseWriter, _ *http.Request, repo *Repo) {
	s.writePeople(w, func(id int64) bool {
		return atLeast(repo.access(id), "write") || slices.ContainsFunc(repo.Teams, func(team Team) bool {
			writes := slices.ContainsFunc(slices.Collect(maps.Values(team.Units)), func(mode string) bool { return atLeast(mode, "write") })
			return slices.Contains(team.Members, id) && (writes || team.Units["repo.pulls"] == "read")
		})
	})
}

func (s *Server) listReviewers(w http.ResponseWriter, _ *http.Request, repo *Repo) {
	s.writePeople(w, func(id int64) bool { return atLeast(repo.access(id), "read") })
}

func (s *Server) listTeams(w http.ResponseWriter, _ *http.Request, repo *Repo) {
	if repo.Teams == nil {
		writeError(w, http.StatusMethodNotAllowed, "repo is not owned by an organization")
		return
	}
	writeJSON(w, http.StatusOK, repo.Teams)
}

// listTeamMembers shows a team's members only to its members.
func (s *Server) listTeamMembers(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	for _, repo := range s.repos {
		for _, team := range repo.Teams {
			if team.ID != id {
				continue
			}
			if !slices.Contains(team.Members, UserID(s.user.Login)) {
				writeError(w, http.StatusForbidden, "Must be a team member")
				return
			}
			members := []map[string]any{}
			for _, member := range team.Members {
				members = append(members, map[string]any{"id": member, "login": s.accounts[member]})
			}
			writePage(w, r, s.pageSize(), members)
			return
		}
	}
	writeError(w, http.StatusNotFound, "The target couldn't be found.")
}

// writePeople answers with every match at once, without pages, as Forgejo does.
func (s *Server) writePeople(w http.ResponseWriter, match func(id int64) bool) {
	people := []map[string]any{}
	for _, id := range slices.Sorted(maps.Keys(s.accounts)) {
		if match(id) {
			people = append(people, map[string]any{"id": id, "login": s.accounts[id]})
		}
	}
	writeJSON(w, http.StatusOK, people)
}
