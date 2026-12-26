package jobs_test

import "github.com/LeonBerner/tsune/internal/jobs"

const earlierRun = "run_before"

var gateRunMoves = []move{
	{"a person approves the gate that they read", always(func(jobs.Job) jobs.Event {
		return jobs.GateApproved{By: "ana", NextStep: afterGate, CheckpointRun: gateRun, ReadRun: gateRun}
	})},
	{"a person approves from the page of an earlier run", always(func(jobs.Job) jobs.Event {
		return jobs.GateApproved{By: "ana", NextStep: afterGate, CheckpointRun: gateRun, ReadRun: earlierRun}
	})},
	{"a person denies the gate that they read", always(func(jobs.Job) jobs.Event {
		return jobs.GateDenied{By: "ana", ReadRun: gateRun}
	})},
	{"a person denies from the page of an earlier run", always(func(jobs.Job) jobs.Event {
		return jobs.GateDenied{By: "ana", ReadRun: earlierRun}
	})},
}

func mustRefuseAtGate(job jobs.Job, event jobs.Event) string {
	if resumes := resumesFromGate(event); resumes != nil && resumes.checkpoint == "" {
		return "with no checkpoint to resume from"
	}
	read := ""
	switch e := event.(type) {
	case jobs.GateApproved:
		read = e.ReadRun
	case jobs.GateDenied:
		read = e.ReadRun
	}
	if read != "" && (job.Gate == nil || job.Gate.Run != read) {
		return "of another run than the one whose gate the person read"
	}
	return ""
}
