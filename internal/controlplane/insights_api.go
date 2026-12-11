package controlplane

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/insights"
)

// usageDays is how far back the usage charts on Home look, and how far the
// dashboard looks when it asks for no range.
const usageDays = 14

// maxStatsDays is the longest window the dashboard can ask for.
const maxStatsDays = 90

// insightsAPI serves jidoka.v1.InsightsService.
type insightsAPI struct{ server *Server }

func (a insightsAPI) GetStats(ctx context.Context, request *connect.Request[jidokav1.GetStatsRequest]) (*connect.Response[jidokav1.GetStatsResponse], error) {
	days := int(request.Msg.Days)
	if days == 0 {
		days = usageDays
	}
	if days < 1 || days > maxStatsDays {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("days must be a whole number from 1 to 90"))
	}
	stats, err := a.server.insights.Stats(ctx, days, strings.TrimSpace(request.Msg.Repository))
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(statsMessage(stats)), nil
}

func (a insightsAPI) GetUsage(ctx context.Context, _ *connect.Request[jidokav1.GetUsageRequest]) (*connect.Response[jidokav1.GetUsageResponse], error) {
	usage, err := a.server.runs.Usage(ctx, usageDays)
	if err != nil {
		return nil, apiError(err)
	}
	response := &jidokav1.GetUsageResponse{}
	for _, day := range usage.Days {
		response.Days = append(response.Days, &jidokav1.UsageDay{
			Day:       day.Day,
			Succeeded: int32(day.Succeeded),
			Failed:    int32(day.Failed),
			Cancelled: int32(day.Cancelled),
			Tokens:    day.Tokens,
			CostUsd:   day.Cost,
		})
	}
	return connect.NewResponse(response), nil
}

func (a insightsAPI) GetLedger(ctx context.Context, request *connect.Request[jidokav1.GetLedgerRequest]) (*connect.Response[jidokav1.GetLedgerResponse], error) {
	var since time.Time
	if request.Msg.Since != nil {
		since = request.Msg.Since.AsTime()
	}
	ledger, err := a.server.insights.Ledger(ctx, request.Msg.Repository, since)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.GetLedgerResponse{
		MergedPullRequests: int32(ledger.MergedPRs),
		FeedbackRounds:     ledger.FeedbackRounds,
		HumanCommits:       ledger.HumanCommits,
		Tokens:             ledger.Tokens,
		CostUsd:            ledger.Cost,
	}), nil
}

// measured is a duration measured in milliseconds, unset when nothing was
// measured.
func measured(milliseconds *int64) *durationpb.Duration {
	if milliseconds == nil {
		return nil
	}
	return durationpb.New(time.Duration(*milliseconds) * time.Millisecond)
}

func spreadMessage(spread insights.Spread) *jidokav1.DurationSpread {
	return &jidokav1.DurationSpread{Median: measured(spread.Median), P90: measured(spread.P90)}
}

func jobTotals(counts insights.JobCounts) *jidokav1.JobTotals {
	return &jidokav1.JobTotals{
		Total:     int32(counts.Total),
		Active:    int32(counts.Active),
		Waiting:   int32(counts.Waiting),
		Done:      int32(counts.Done),
		Failed:    int32(counts.Failed),
		Cancelled: int32(counts.Cancelled),
	}
}

func statsGroups(groups []insights.StatsGroup) []*jidokav1.StatsGroup {
	messages := make([]*jidokav1.StatsGroup, 0, len(groups))
	for _, group := range groups {
		messages = append(messages, &jidokav1.StatsGroup{
			Name:               group.Name,
			Jobs:               jobTotals(group.JobCounts),
			RunTime:            measured(group.RunMillis),
			Runs:               int32(group.Runs),
			Tokens:             group.Tokens,
			CostUsd:            group.Cost,
			HasCost:            group.HasCost,
			CostUnknown:        int32(group.CostUnknown),
			MergedPullRequests: int32(group.MergedPRs),
		})
	}
	return messages
}

func modelStats(models []insights.ModelStats) []*jidokav1.ModelStats {
	messages := make([]*jidokav1.ModelStats, 0, len(models))
	for _, model := range models {
		messages = append(messages, &jidokav1.ModelStats{
			Step:                  model.Step,
			Harness:               model.Harness,
			Model:                 model.Model,
			Runs:                  int32(model.Runs),
			Steps:                 int32(model.Steps),
			Passed:                int32(model.Passed),
			Failed:                int32(model.Failed),
			Cancelled:             int32(model.Cancelled),
			PassRate:              model.PassRate,
			OpenedPullRequests:    int32(model.OpenedPRs),
			MergedPullRequests:    int32(model.MergedPRs),
			MergeRate:             model.MergeRate,
			StepTime:              spreadMessage(model.DurationMillis),
			Tokens:                model.Tokens,
			CostUsd:               model.Cost,
			HasCost:               model.HasCost,
			MedianCostUsd:         model.MedianCost,
			CostUnknown:           int32(model.CostUnknown),
			TouchesPerPullRequest: model.TouchesPerPR,
			ReworkRate:            model.ReworkRate,
		})
	}
	return messages
}

func statsMessage(stats insights.Stats) *jidokav1.GetStatsResponse {
	response := &jidokav1.GetStatsResponse{
		Days:            int32(stats.Days),
		Repository:      stats.Repo,
		Repositories:    stats.Repositories,
		Jobs:            jobTotals(stats.Jobs),
		Runs:            &jidokav1.RunTotals{Total: int32(stats.Runs.Total), Succeeded: int32(stats.Runs.Succeeded), Failed: int32(stats.Runs.Failed), Cancelled: int32(stats.Runs.Cancelled)},
		SuccessRate:     stats.SuccessRate,
		RunTime:         spreadMessage(stats.RunMillis),
		WaitTime:        spreadMessage(stats.WaitMillis),
		Tokens:          stats.Tokens,
		CostUsd:         stats.Cost,
		HasCost:         stats.HasCost,
		CostUnknown:     int32(stats.CostUnknown),
		CostPerMergedPr: stats.CostPerMergedPR,
		MonthSpend: &jidokav1.MonthSpend{
			Month:                    stats.MonthSpend.Month,
			CostUsd:                  stats.MonthSpend.Cost,
			HasCost:                  stats.MonthSpend.HasCost,
			Tokens:                   stats.MonthSpend.Tokens,
			Runs:                     int32(stats.MonthSpend.Runs),
			CostUnknown:              int32(stats.MonthSpend.CostUnknown),
			MergedPullRequests:       int32(stats.MonthSpend.MergedPRs),
			CostPerMergedPullRequest: stats.MonthSpend.CostPerMergedPR,
		},
		ByPipeline:   statsGroups(stats.Pipelines),
		ByRepository: statsGroups(stats.Repos),
		BySource:     statsGroups(stats.Sources),
		Models:       modelStats(stats.Models),
		ModelSteps:   modelStats(stats.ModelSteps),
		PullRequests: &jidokav1.PullRequestTotals{Opened: int32(stats.PRs.Opened), Merged: int32(stats.PRs.Merged), MergeRate: stats.PRs.MergeRate},
		MergeGate: &jidokav1.MergeGateTotals{
			Evaluated:    int32(stats.MergeGate.Evaluated),
			Approved:     int32(stats.MergeGate.Approved),
			AutoMerged:   int32(stats.MergeGate.AutoMerged),
			HeldPolicy:   int32(stats.MergeGate.HeldPolicy),
			HeldTripwire: int32(stats.MergeGate.HeldTripwire),
			LowRisk:      int32(stats.MergeGate.LowRisk),
			MediumRisk:   int32(stats.MergeGate.MediumRisk),
			HighRisk:     int32(stats.MergeGate.HighRisk),
		},
		Cycle: &jidokav1.CycleTimes{
			Merged:        int32(stats.Cycle.Merged),
			Reviewed:      int32(stats.Cycle.Reviewed),
			ToMerge:       spreadMessage(stats.Cycle.ToMerge),
			ToPullRequest: spreadMessage(stats.Cycle.ToPR),
			ToReview:      spreadMessage(stats.Cycle.ToReview),
			ReviewToMerge: spreadMessage(stats.Cycle.ReviewToMerge),
		},
		Touches: &jidokav1.HumanTouches{
			Replies:        int32(stats.Touches.Replies),
			Reruns:         int32(stats.Touches.Reruns),
			Reviews:        int32(stats.Touches.Reviews),
			PerPullRequest: stats.Touches.PerPR,
		},
		Steward: &jidokav1.StewardTotals{Retries: int32(stats.Steward.Retries), Rescued: int32(stats.Steward.Rescued)},
		Steps:   stats.Steps,
		Context: contextMessage(stats.Context),
	}
	for _, day := range stats.Daily {
		steps := make(map[string]int32, len(day.Steps))
		for name, count := range day.Steps {
			steps[name] = int32(count)
		}
		response.Daily = append(response.Daily, &jidokav1.StatsDay{
			Day:         day.Day,
			Jobs:        int32(day.Jobs),
			Succeeded:   int32(day.Succeeded),
			Failed:      int32(day.Failed),
			Cancelled:   int32(day.Cancelled),
			Opened:      int32(day.Opened),
			Merged:      int32(day.Merged),
			CostUsd:     day.Cost,
			HasCost:     day.HasCost,
			Tokens:      day.Tokens,
			CostUnknown: int32(day.CostUnknown),
			Touches:     int32(day.Touches),
			Steps:       steps,
			Context:     contextMessage(day.Context),
		})
	}
	return response
}

func contextMessage(measured insights.Context) *jidokav1.ContextTokens {
	return &jidokav1.ContextTokens{Tokens: measured.Tokens, Runs: int32(measured.Runs)}
}
