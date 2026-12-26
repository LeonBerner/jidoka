package jobclient_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobclient"
)

func event(seq int64) *tsunev1.WatchJobResponse {
	return &tsunev1.WatchJobResponse{Seq: seq, Event: &tsunev1.JobEvent{Seq: seq, Type: "job.changed", Body: fmt.Sprintf(`{"n":%d}`, seq)}}
}

func shown(since *int64) string {
	if since == nil {
		return "none"
	}
	return fmt.Sprint(*since)
}

func seqs(updates []jobclient.JobUpdate) (all []int64) {
	for _, update := range updates {
		for _, event := range update.Events {
			all = append(all, event.Seq)
		}
	}
	return all
}

func oneTo(last int64) (all []int64) {
	for seq := int64(1); seq <= last; seq++ {
		all = append(all, seq)
	}
	return all
}

func TestAWatchOfAJobGoesOnFromTheLastSeqAndGivesEachEventOnce(t *testing.T) {
	const last = 40
	for name, test := range map[string]struct {
		since *int64
		want  []int64
	}{
		"the whole log":  {new(int64(0)), oneTo(last)},
		"after an event": {new(int64(12)), oneTo(last)[12:]},
		"from now":       {nil, oneTo(last)[20:]},
	} {
		t.Run(name, func(t *testing.T) {
			onFakeClock(t, 24*time.Hour, func(t *testing.T, ctx context.Context) {
				var asked, told []string
				plane := &plane{job: func(ctx context.Context, connection int, since *int64, stream jobStream) error {
					asked = append(asked, shown(since))
					sent := int64(20)
					if since != nil {
						sent = *since
					}
					_ = stream.Send(&tsunev1.WatchJobResponse{Seq: sent})
					if connection > 1 {
						for seq := sent + 1; seq <= min(sent+3, last); seq++ {
							_ = stream.Send(event(seq))
							told = append(told, fmt.Sprint(seq))
							sent = seq
							time.Sleep(time.Second)
						}
					}
					_ = stream.Send(&tsunev1.WatchJobResponse{Seq: sent, Heartbeat: true})
					if sent == last {
						return untilTheClientLeaves(ctx)
					}
					time.Sleep(time.Second)
					return breaks()
				}}
				watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, test.since, endsWhenGone)
				seen := until(t, watch, func(update jobclient.JobUpdate) bool {
					return len(update.Events) > 0 && update.Events[len(update.Events)-1].Seq == last
				})
				synctest.Wait()
				if got := seqs(seen); !slices.Equal(got, test.want) {
					t.Errorf("the events are %v, want %v", got, test.want)
				}
				if got := seen[len(seen)-1].Events; got[len(got)-1].Body != fmt.Sprintf(`{"n":%d}`, last) {
					t.Errorf("the last event is %v, want it whole", got[len(got)-1])
				}
				if asked[0] != shown(test.since) || slices.Contains(asked[1:], "none") {
					t.Errorf("the connections ask for the events after %q, want %s first, and then always the last seq", asked, shown(test.since))
				}
				if len(told) != len(test.want) {
					t.Errorf("the server sent the events %q, want each one asked for once", told)
				}
			})
		})
	}
}

func TestAnEventThatTheServerSendsAgainIsGivenOnce(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{job: func(ctx context.Context, connection int, _ *int64, stream jobStream) error {
			_ = stream.Send(&tsunev1.WatchJobResponse{})
			for seq := int64(1); seq <= int64(2*connection); seq++ {
				_ = stream.Send(event(seq))
			}
			if connection == 1 {
				time.Sleep(time.Second)
				return breaks()
			}
			return untilTheClientLeaves(ctx)
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, new(int64(0)), endsWhenGone)
		seen := until(t, watch, func(update jobclient.JobUpdate) bool { return slices.Contains(seqs([]jobclient.JobUpdate{update}), 4) })
		if got := seqs(seen); !slices.Equal(got, oneTo(4)) {
			t.Errorf("the events are %v, want each one once", got)
		}
	})
}

func TestANewConnectionOfAJobSaysToReadItAgain(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{job: func(ctx context.Context, connection int, _ *int64, stream jobStream) error {
			time.Sleep(time.Second)
			_ = stream.Send(&tsunev1.WatchJobResponse{Seq: 7})
			time.Sleep(time.Second)
			_ = stream.Send(&tsunev1.WatchJobResponse{Seq: 7, RunId: fmt.Sprint("run_", connection)})
			time.Sleep(time.Second)
			if connection < 3 {
				return breaks()
			}
			return untilTheClientLeaves(ctx)
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, nil, endsWhenGone)
		reads := 0
		var runs []string
		for _, update := range until(t, watch, func(update jobclient.JobUpdate) bool { return slices.Contains(update.Runs, "run_3") }) {
			if update.ReadAgain {
				reads++
				if update.Connection != (jobclient.Connection{State: jobclient.Connected}) {
					t.Errorf("the update is %+v, want to read again only while a stream watches", update)
				}
			}
			runs = append(runs, update.Runs...)
		}
		if reads != 3 || !slices.Equal(runs, []string{"run_1", "run_2", "run_3"}) {
			t.Errorf("the watch says %d times to read again and names the runs %q, want 3 times and each run", reads, runs)
		}
	})
}

func TestTheOutputOfARunIsOneUpdateForASlowReader(t *testing.T) {
	const times = 1000
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		sent := 0
		plane := &plane{job: func(ctx context.Context, _ int, _ *int64, stream jobStream) error {
			_ = stream.Send(&tsunev1.WatchJobResponse{Seq: 7})
			for range times {
				_ = stream.Send(&tsunev1.WatchJobResponse{Seq: 7, RunId: "run_1"})
				_ = stream.Send(&tsunev1.WatchJobResponse{Seq: 7, RunId: "run_2"})
				sent++
			}
			return untilTheClientLeaves(ctx)
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, nil, endsWhenGone)
		synctest.Wait()
		if sent != times {
			t.Fatalf("the server sent %d of %d rounds, want the watch to read on while nobody asks", sent, times)
		}
		if update := next(t, watch); !update.ReadAgain || len(update.Runs) > 2 || len(slices.Compact(slices.Clone(update.Runs))) != len(update.Runs) {
			t.Errorf("the update names %d runs, want each of the two at most once", len(update.Runs))
		}
	})
}

func TestALongLogDoesNotPileUpForASlowReader(t *testing.T) {
	const last, most = 10_000, 3_000
	onFakeClock(t, 24*time.Hour, func(t *testing.T, ctx context.Context) {
		var highest int64
		plane := &plane{job: func(ctx context.Context, _ int, since *int64, stream jobStream) error {
			sent := *since
			_ = stream.Send(&tsunev1.WatchJobResponse{Seq: sent})
			for seq := sent + 1; seq <= last; seq++ {
				if err := stream.Send(event(seq)); err != nil {
					return err
				}
				highest = max(highest, seq)
			}
			for ctx.Err() == nil {
				time.Sleep(30 * time.Second)
				_ = stream.Send(&tsunev1.WatchJobResponse{Seq: last, Heartbeat: true})
			}
			return ctx.Err()
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, new(int64(0)), endsWhenGone)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if highest == 0 || highest > most {
			t.Fatalf("the watch took %d events while nobody asked, want some and at most %d", highest, most)
		}
		var got []int64
		for len(got) == 0 || got[len(got)-1] < last {
			got = append(got, seqs([]jobclient.JobUpdate{next(t, watch)})...)
		}
		if !slices.Equal(got, oneTo(last)) {
			t.Errorf("a slow reader gets %d events, want each of the %d once and in order", len(got), last)
		}
	})
}

func TestTheEventsFromBeforeTheEndOfAWatchAreNotLost(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{job: func(_ context.Context, _ int, _ *int64, stream jobStream) error {
			_ = stream.Send(&tsunev1.WatchJobResponse{})
			_ = stream.Send(event(1))
			_ = stream.Send(event(2))
			return connect.NewError(connect.CodeNotFound, errors.New("the job is deleted"))
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, new(int64(0)), endsWhenGone)
		time.Sleep(time.Minute)
		var seen []jobclient.JobUpdate
		for {
			update, err := watch.Next()
			if err == nil {
				seen = append(seen, update)
				continue
			}
			if !isGone(err) || !slices.Equal(seqs(seen), oneTo(2)) {
				t.Errorf("the watch gives the events %v and ends with %v, want two events and then the error of the server", seqs(seen), err)
			}
			return
		}
	})
}

func TestACallerCanChangeItsSeqWhileAWatchRuns(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		asked := make(chan string, 1)
		plane := &plane{
			dials: func(context.Context, int) error { time.Sleep(time.Second); return nil },
			job: func(ctx context.Context, _ int, since *int64, _ jobStream) error {
				asked <- shown(since)
				return untilTheClientLeaves(ctx)
			},
		}
		since := int64(5)
		jobclient.WatchJob(ctx, plane.serve(t), watchedJob, &since, endsWhenGone)
		since = 9
		if got := <-asked; got != "5" {
			t.Errorf("the watch asks for the events after %s, want 5, the seq at its start", got)
		}
	})
}
