package fakeforgejo

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *Server) addLabels(w http.ResponseWriter, r *http.Request, repo *Repo) {
	var request struct{ Labels []string }
	if !readJSON(w, r, &request) {
		return
	}
	labels, issue := repo.labelsOn(r.PathValue("index"))
	if labels == nil {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	for _, name := range request.Labels {
		if !slices.ContainsFunc(repo.Labels, func(label Label) bool { return label.Name == name }) {
			writeError(w, http.StatusUnprocessableEntity, "label does not exist [name: "+name+"]")
			return
		}
		if !slices.Contains(*labels, name) {
			*labels = append(*labels, name)
			if issue != nil {
				issue.labelled(s.user.Login, name, false)
			}
		}
	}
	writeJSON(w, http.StatusOK, repo.labelsJSON(*labels))
}

func (s *Server) removeLabel(w http.ResponseWriter, r *http.Request, repo *Repo) {
	labels, issue := repo.labelsOn(r.PathValue("index"))
	name := r.PathValue("identifier")
	for _, label := range repo.Labels {
		if strconv.FormatInt(label.ID, 10) == name {
			name = label.Name
		}
	}
	if labels == nil || !slices.Contains(*labels, name) {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	*labels = slices.DeleteFunc(*labels, func(label string) bool { return label == name })
	if issue != nil {
		issue.labelled(s.user.Login, name, true)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Label has login put label on an issue at a time, or take it off, as a
// person does in Forgejo's web page.
func (s *Server) Label(issue *Issue, login, label string, removed bool, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if removed {
		issue.Labels = slices.DeleteFunc(issue.Labels, func(on string) bool { return on == label })
	} else if !slices.Contains(issue.Labels, label) {
		issue.Labels = append(issue.Labels, label)
	}
	issue.Events = append(issue.Events, LabelEvent{Login: login, Label: label, Removed: removed, At: at})
	issue.UpdatedAt = at
}

// RenameLabel renames one of repo's labels. As in Forgejo, the label keeps its
// ID and every issue, pull request and timeline shows it by its new name,
// including the events from before the rename. No issue changes.
func (s *Server) RenameLabel(repo *Repo, from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rename := func(names []string) {
		for index, name := range names {
			if name == from {
				names[index] = to
			}
		}
	}
	for index := range repo.Labels {
		if repo.Labels[index].Name == from {
			repo.Labels[index].Name = to
		}
	}
	for _, issue := range repo.Issues {
		rename(issue.Labels)
		for index := range issue.Events {
			if issue.Events[index].Label == from {
				issue.Events[index].Label = to
			}
		}
	}
	for _, pull := range repo.Pulls {
		rename(pull.Labels)
	}
}

func (issue *Issue) labelled(login, label string, removed bool) {
	now := time.Now().UTC()
	issue.Events = append(issue.Events, LabelEvent{Login: login, Label: label, Removed: removed, At: now})
	issue.UpdatedAt = now
}

func (s *Server) listLabels(w http.ResponseWriter, r *http.Request, repo *Repo) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, limit = max(page, 1), min(max(limit, 1), 50)
	start := min((page-1)*limit, len(repo.Labels))
	writeJSON(w, http.StatusOK, nonNil(repo.Labels[start:min(start+limit, len(repo.Labels))]))
}

// createLabel adds a label even when one has the name already, as Forgejo
// does.
func (s *Server) createLabel(w http.ResponseWriter, r *http.Request, repo *Repo) {
	var label Label
	if !readJSON(w, r, &label) {
		return
	}
	if len(strings.TrimPrefix(label.Color, "#")) != 6 {
		writeError(w, http.StatusUnprocessableEntity, "Color: invalid color")
		return
	}
	label.ID = int64(len(repo.Labels) + 1)
	label.Color = strings.TrimPrefix(label.Color, "#")
	repo.Labels = append(repo.Labels, label)
	writeJSON(w, http.StatusCreated, label)
}
