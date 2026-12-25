package contract

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestParseLinkedJobsReadsAnArrayOfEntries(t *testing.T) {
	entries, err := ParseLinkedJobs([]byte(`[
		{"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add currency to GET /prices."},
		{"repo": "acme/storefront", "prompt": "Show the currency.", "pipeline": "careful", "vars": {"area": "web"}}
	]`), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Repo != "acme/payments-api" || entries[1].Pipeline != "careful" || entries[1].Vars["area"] != "web" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries, err := ParseLinkedJobs([]byte(" [] \n"), 10); err != nil || len(entries) != 0 {
		t.Fatalf("an empty list: %+v, %v", entries, err)
	}
}

func TestParseLinkedJobsReadsTheEntriesUnderAnEntry(t *testing.T) {
	entries, err := ParseLinkedJobs([]byte(`[{
		"repo": "acme/payments-api", "prompt": "Add currency.",
		"on_merge": [{"repo": "acme/storefront", "prompt": "Show it.", "on_merge": [{"repo": "acme/docs", "prompt": "Document it."}]}],
		"on_pr": [{"repo": "acme/mobile", "prompt": "Read it."}]
	}]`), 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || len(entries[0].OnMerge) != 1 || entries[0].OnMerge[0].OnMerge[0].Repo != "acme/docs" || entries[0].OnPR[0].Repo != "acme/mobile" {
		t.Fatalf("entries = %+v", entries)
	}
	if count := CountLinkedJobs(entries); count != 4 {
		t.Fatalf("count = %d, want 4", count)
	}
}

func TestParseLinkedJobsRefusesWhatNoPlanWouldWrite(t *testing.T) {
	for name, test := range map[string]struct{ body, want string }{
		"empty file":            {"", "empty"},
		"null":                  {"null", "null"},
		"object":                {`{"repo": "acme/a", "prompt": "x"}`, "JSON array"},
		"unknown field":         {`[{"repo": "acme/a", "prompt": "x", "branch": "main"}]`, "unknown field"},
		"two values":            {`[] []`, "more than one"},
		"no repo":               {`[{"prompt": "x"}]`, "entry 1: repo is required"},
		"blank prompt":          {`[{"repo": "acme/a", "prompt": "x"}, {"repo": "acme/b", "prompt": "  "}]`, "entry 2: prompt is required"},
		"long title":            {`[{"repo": "acme/a", "prompt": "x", "title": "` + strings.Repeat("t", runnerv1.MaxLinkedJobTitleBytes+1) + `"}]`, "title is longer"},
		"over the limit":        {`[{"repo": "acme/a", "prompt": "x"}, {"repo": "acme/b", "prompt": "y"}, {"repo": "acme/c", "prompt": "z"}]`, "3 entries, and the step allows at most 2"},
		"nested over the limit": {`[{"repo": "acme/a", "prompt": "x", "on_merge": [{"repo": "acme/b", "prompt": "y", "on_pr": [{"repo": "acme/c", "prompt": "z"}]}]}]`, "3 entries, and the step allows at most 2"},
		"nested no prompt":      {`[{"repo": "acme/a", "prompt": "x", "on_merge": [{"repo": "acme/b", "prompt": ""}]}]`, "entry 1 on_merge 1: prompt is required"},
		"nested unknown field":  {`[{"repo": "acme/a", "prompt": "x", "on_pr": [{"repo": "acme/b", "prompt": "y", "after": "a"}]}]`, "unknown field"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseLinkedJobs([]byte(test.body), 2)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want one that says %q", err, test.want)
			}
		})
	}
}
