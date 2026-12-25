package ship

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// AddRoute ends body with the route, or with why route.json is not valid, since
// the route never stops a pull request from opening. With no control directory
// or no route.json, the body stays as it is.
func AddRoute(body, control string) string {
	if control == "" {
		return body
	}
	route, err := contract.ReadRoute(control)
	if errors.Is(err, contract.ErrNoRoute) {
		return body
	}
	section := "## Route\n\n"
	if err != nil {
		section += "route.json is not valid, so this pull request cannot say which playbook ran: " + contract.RouteNote(err) + "\n"
	} else {
		section += formatRoute(route)
	}
	return appendSection(body, section)
}

func appendSection(body, section string) string {
	if body = strings.TrimRightFunc(body, unicode.IsSpace); body != "" {
		body += "\n\n"
	}
	return body + section
}

func formatRoute(route contract.Route) string {
	titles := make([]string, len(route.Principles))
	for i, principle := range route.Principles {
		titles[i] = principle.Title()
	}
	checks := make([]string, len(route.Checks))
	for i, check := range route.Checks {
		checks[i] = codeSpan(check)
	}
	return fmt.Sprintf("Followed the **%s** playbook: %s\n\n- **Principles:** %s\n- **Checks:** %s\n",
		route.Playbook.Title(), route.Reason, listOrNone(titles), listOrNone(checks))
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

// codeSpan is text as a Markdown code span that CommonMark reads back as text.
// Its fence is one backtick longer than the longest run of backticks in text.
// A space pads text inside the fence when text starts or ends with a backtick.
func codeSpan(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return fence + text + fence
}
