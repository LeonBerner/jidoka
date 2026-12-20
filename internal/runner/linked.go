package runner

import (
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// linkedJobs reads the control file of a trigger step with from: the linked
// jobs an earlier step asked for. A file that is missing, is not valid or holds
// more entries than the step allows fails the step. The control plane checks
// each entry again, since a step wrote it.
func linkedJobs(control string, step runnerv1.Step) (runnerv1.TriggerRequest, error) {
	from := step.Trigger.From
	if !runnerv1.ValidControlFileName(from) {
		return runnerv1.TriggerRequest{}, fmt.Errorf("invalid trigger file name %q", from)
	}
	body, err := readControlBytes(control, from, runnerv1.MaxControlFileBytes)
	if err != nil {
		return runnerv1.TriggerRequest{}, fmt.Errorf("read %s: %w", from, err)
	}
	if body == nil {
		return runnerv1.TriggerRequest{}, fmt.Errorf("no step wrote %s, the jobs this step starts; write [] to start none", from)
	}
	jobs, err := runnerv1.ParseLinkedJobs(body, step.Trigger.Max)
	if err != nil {
		return runnerv1.TriggerRequest{}, fmt.Errorf("%s: %w", from, err)
	}
	return runnerv1.TriggerRequest{Step: step.Name, Jobs: jobs}, nil
}

// linkedIntent is what a trigger step with from prints. It holds each job it
// asks for, and under it the jobs it starts when its pull request opens or
// merges.
func linkedIntent(from string, jobs []runnerv1.LinkedJob) string {
	if len(jobs) == 0 {
		return fmt.Sprintf("%s lists no jobs, so this step starts none", from)
	}
	lines := []string{fmt.Sprintf("Start %d linked jobs from %s:", runnerv1.CountLinkedJobs(jobs), from)}
	return strings.Join(linkedLines(lines, jobs, ""), "\n")
}

func linkedLines(lines []string, jobs []runnerv1.LinkedJob, indent string) []string {
	for _, job := range jobs {
		line := indent + "- " + job.Repo
		if job.Pipeline != "" {
			line += " (" + job.Pipeline + ")"
		}
		if title := strings.TrimSpace(job.Title); title != "" {
			line += ": " + title
		}
		lines = append(lines, line)
		if len(job.OnPR) > 0 {
			lines = linkedLines(append(lines, indent+"  when its pull request opens:"), job.OnPR, indent+"  ")
		}
		if len(job.OnMerge) > 0 {
			lines = linkedLines(append(lines, indent+"  when its pull request merges:"), job.OnMerge, indent+"  ")
		}
	}
	return lines
}

// linkedJobFiles are the control files the trigger steps of a run read. A
// checkpoint keeps them, so that a run resumed after a gate still has them.
func linkedJobFiles(steps []runnerv1.Step) []string {
	var files []string
	for _, step := range steps {
		if step.Trigger != nil && step.Trigger.From != "" {
			files = append(files, step.Trigger.From)
		}
	}
	return files
}
