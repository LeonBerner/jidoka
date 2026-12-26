package jobclient_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobclient"
)

func TestTheCallerReadsItsListOnlyAfterTheFirstMessage(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{jobs: func(ctx context.Context, _ int, stream jobsStream) error {
			time.Sleep(5 * time.Second)
			named(stream, "")
			time.Sleep(5 * time.Second)
			named(stream, "j_1", "j_2")
			return untilTheClientLeaves(ctx)
		}}
		start := time.Now()
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		for _, update := range until(t, watch, func(update jobclient.JobsUpdate) bool { return update.ReadAgain }) {
			if early := time.Since(start) < 5*time.Second; early || update.ReadAgain != (update.Connection.State == jobclient.Connected) || len(update.Changed) > 0 {
				t.Errorf("after %s the update is %+v, want to read the list when the stream watches, and no change yet", time.Since(start), update)
			}
		}
		var changed []string
		for len(changed) < 2 {
			update := next(t, watch)
			if update.ReadAgain || update.Connection != (jobclient.Connection{State: jobclient.Connected}) {
				t.Errorf("the update is %+v, want only a change", update)
			}
			changed = append(changed, update.Changed...)
		}
		if !slices.Equal(changed, []string{"j_1", "j_2"}) {
			t.Errorf("the jobs that changed are %q, want j_1 and j_2", changed)
		}
	})
}

func TestEachNewConnectionTellsTheCallerToReadItsListAgain(t *testing.T) {
	onFakeClock(t, 24*time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{jobs: func(_ context.Context, connection int, stream jobsStream) error {
			named(stream, "")
			time.Sleep(time.Minute / 2)
			named(stream, fmt.Sprint("j_", connection))
			time.Sleep(time.Minute / 2)
			if connection%2 == 0 {
				return nil
			}
			return breaks()
		}}
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		for connection := 1; connection <= 6; connection++ {
			reads, changed := 0, []string(nil)
			for _, update := range until(t, watch, has(jobclient.Lost)) {
				if update.ReadAgain {
					reads++
				}
				changed = append(changed, update.Changed...)
				if lost := update.Connection.State == jobclient.Lost; lost && update.Connection.Why == nil {
					t.Errorf("connection %d is lost for no reason", connection)
				}
			}
			if reads != 1 || !slices.Equal(changed, []string{fmt.Sprint("j_", connection)}) {
				t.Errorf("connection %d says %d times to read again and names %q, want one time and its job", connection, reads, changed)
			}
		}
	})
}

func TestAHeartbeatKeepsAQuietConnectionAndIsNoUpdate(t *testing.T) {
	for _, every := range []time.Duration{30 * time.Second, 80 * time.Second} {
		t.Run(every.String(), func(t *testing.T) {
			onFakeClock(t, 48*time.Hour, func(t *testing.T, ctx context.Context) {
				plane := &plane{jobs: func(ctx context.Context, _ int, stream jobsStream) error {
					named(stream, "")
					beats(ctx, stream, every, 24*time.Hour)
					named(stream, "j_1")
					return untilTheClientLeaves(ctx)
				}}
				start := time.Now()
				watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
				until(t, watch, has(jobclient.Connected))
				if update := next(t, watch); !slices.Equal(update.Changed, []string{"j_1"}) || time.Since(start) < 24*time.Hour {
					t.Errorf("after %s the next update is %+v, want the change after a day", time.Since(start), update)
				}
				if tries := len(plane.tries()); tries != 1 {
					t.Errorf("the watch opened %d connections, want one", tries)
				}
			})
		})
	}
}

func TestAConnectionThatGoesSilentIsLost(t *testing.T) {
	for name, before := range map[string]func(ctx context.Context, stream jobsStream){
		"before the first message": func(context.Context, jobsStream) {},
		"after the first message":  func(_ context.Context, stream jobsStream) { named(stream, "") },
		"after a change":           func(_ context.Context, stream jobsStream) { named(stream, "", "j_1") },
		"after an hour": func(ctx context.Context, stream jobsStream) {
			named(stream, "")
			beats(ctx, stream, 30*time.Second, time.Hour)
		},
	} {
		t.Run(name, func(t *testing.T) {
			onFakeClock(t, 6*time.Hour, func(t *testing.T, ctx context.Context) {
				var silent time.Time
				plane := &plane{jobs: func(ctx context.Context, connection int, stream jobsStream) error {
					if connection == 1 {
						before(ctx, stream)
						silent = time.Now()
						return untilTheClientLeaves(ctx)
					}
					named(stream, "")
					beats(ctx, stream, 30*time.Second, 6*time.Hour)
					return nil
				}}
				watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
				seen := until(t, watch, has(jobclient.Lost))
				synctest.Wait()
				if after := time.Since(silent); after != 90*time.Second {
					t.Errorf("the connection is lost after %s of silence, want 1m30s", after)
				}
				if why := seen[len(seen)-1].Connection.Why; why == nil || !strings.Contains(why.Error(), "sent nothing for 1m30s") {
					t.Errorf("the connection is lost because of %v, want the silence and its length", why)
				}
				if open := plane.openNow(); open != 0 {
					t.Errorf("%d connections are still open, want the silent one closed", open)
				}
				until(t, watch, func(update jobclient.JobsUpdate) bool { return update.ReadAgain })
			})
		})
	}
}

func waits(tries []time.Time) (between []time.Duration) {
	for i := 1; i < len(tries); i++ {
		between = append(between, tries[i].Sub(tries[i-1]))
	}
	return between
}

func TestTheWaitBetweenTwoTriesGrowsToALimitWithSomeChance(t *testing.T) {
	for name, answer := range map[string]func(stream jobsStream) error{
		"nothing answers":     func(jobsStream) error { return breaks() },
		"there is no address": nil,
		"the server is not ready": func(jobsStream) error {
			return connect.NewError(connect.CodeUnavailable, errors.New("tsune is shutting down"))
		},
		"each stream ends after its first message": func(stream jobsStream) error {
			named(stream, "")
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			onFakeClock(t, 2*time.Hour, func(t *testing.T, ctx context.Context) {
				plane := &plane{jobs: func(_ context.Context, _ int, stream jobsStream) error { return answer(stream) }}
				if answer == nil {
					plane.dials = func(context.Context, int) error { return errors.New("no control plane runs") }
				}
				ended := inBackground(jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone))
				time.Sleep(time.Hour)
				select {
				case err := <-ended:
					t.Fatalf("the watch ended: %v", err)
				default:
				}
				between := waits(plane.tries())
				if len(between) < 40 {
					t.Fatalf("the watch tried %d times in an hour, want it to go on", len(between)+1)
				}
				if first := between[0]; first <= 0 || first > 3*time.Second {
					t.Errorf("the first wait is %s, want a short one", first)
				}
				late := between[len(between)-30:]
				if low, high := slices.Min(late), slices.Max(late); low < 10*time.Second || high > time.Minute || low == high {
					t.Errorf("the late waits are from %s to %s, want them from 10s to 1m and not all the same", low, high)
				}
			})
		})
	}
}

func TestTheWaitIsShortAgainAfterAConnectionThatHeld(t *testing.T) {
	onFakeClock(t, 3*time.Hour, func(t *testing.T, ctx context.Context) {
		var broke time.Time
		plane := &plane{jobs: func(ctx context.Context, connection int, stream jobsStream) error {
			if connection == 12 {
				named(stream, "")
				beats(ctx, stream, 30*time.Second, 10*time.Minute)
				broke = time.Now()
			}
			return breaks()
		}}
		inBackground(jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone))
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		tries := plane.tries()
		if len(tries) < 13 {
			t.Fatalf("the watch tried %d times, want more", len(tries))
		}
		if wait := tries[12].Sub(broke); wait <= 0 || wait > 3*time.Second {
			t.Errorf("the wait after a good connection is %s, want a short one", wait)
		}
	})
}

func TestTheConnectionSaysItsStateAndWhyTheLastOneWasLost(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{jobs: func(ctx context.Context, connection int, stream jobsStream) error {
			if connection == 2 {
				time.Sleep(20 * time.Second)
			}
			named(stream, "")
			if connection == 2 {
				return untilTheClientLeaves(ctx)
			}
			time.Sleep(time.Second)
			return connect.NewError(connect.CodeUnavailable, errors.New("tsune is shutting down"))
		}}
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		for _, want := range []struct {
			state jobclient.State
			why   string
		}{{jobclient.Connected, ""}, {jobclient.Lost, "shutting down"}, {jobclient.Trying, "shutting down"}, {jobclient.Connected, ""}} {
			seen := until(t, watch, has(want.state))
			got := seen[len(seen)-1].Connection
			if len(seen) > 2 || (got.Why == nil) != (want.why == "") || got.Why != nil && !strings.Contains(got.Why.Error(), want.why) {
				t.Errorf("the updates are %+v, want the state %d because of %q", seen, want.state, want.why)
			}
		}
	})
}

func TestAnErrorThatNoTryCanRepairEndsTheWatch(t *testing.T) {
	for name, before := range map[string][]string{"at the first try": nil, "after a change": {"", "j_1"}} {
		t.Run(name, func(t *testing.T) {
			onFakeClock(t, 2*time.Hour, func(t *testing.T, ctx context.Context) {
				plane := &plane{jobs: func(_ context.Context, _ int, stream jobsStream) error {
					named(stream, before...)
					return connect.NewError(connect.CodeNotFound, errors.New("it is gone"))
				}}
				watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
				time.Sleep(time.Hour)
				var changed []string
				var err error
				for err == nil {
					var update jobclient.JobsUpdate
					update, err = watch.Next()
					changed = append(changed, update.Changed...)
				}
				if before != nil && !slices.Equal(changed, []string{"j_1"}) {
					t.Errorf("the jobs that changed are %q, want the change from before the end", changed)
				}
				for range 2 {
					if !isGone(err) || !strings.Contains(err.Error(), "it is gone") {
						t.Fatalf("the watch ends with %v, want the error of the server each time", err)
					}
					_, err = watch.Next()
				}
				if tries := len(plane.tries()); tries != 1 {
					t.Errorf("the watch tried %d times, want one", tries)
				}
				requireNoGoroutineOfAWatch(t)
			})
		})
	}
}

func TestACancelEndsTheWatchAtOnceAndLeavesNothing(t *testing.T) {
	for name, answer := range map[string]func(ctx context.Context, stream jobsStream) error{
		"during the dial": nil,
		"while it is connected": func(ctx context.Context, stream jobsStream) error {
			named(stream, "", "j_1")
			beats(ctx, stream, 30*time.Second, time.Hour)
			return untilTheClientLeaves(ctx)
		},
		"while the server says nothing": func(ctx context.Context, _ jobsStream) error { return untilTheClientLeaves(ctx) },
		"between two tries":             func(context.Context, jobsStream) error { return breaks() },
	} {
		for reader, reads := range map[string]bool{"a caller that waits": true, "nobody reads": false} {
			t.Run(name+"/"+reader, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					plane := &plane{jobs: func(ctx context.Context, _ int, stream jobsStream) error { return answer(ctx, stream) }}
					if answer == nil {
						plane.dials = func(ctx context.Context, _ int) error { return untilTheClientLeaves(ctx) }
					}
					watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
					var ended <-chan error
					if reads {
						ended = inBackground(watch)
					}
					time.Sleep(10*time.Minute + 7*time.Second)
					if len(plane.tries()) == 0 {
						t.Fatal("the watch never opened a connection")
					}
					cancelled := time.Now()
					cancel()
					if !reads {
						ended = inBackground(watch)
					}
					if err := <-ended; !errors.Is(err, context.Canceled) || time.Since(cancelled) != 0 {
						t.Errorf("the watch ended %s after the cancel with %v, want the cancel at once", time.Since(cancelled), err)
					}
					requireNoGoroutineOfAWatch(t)
					if open := plane.openNow(); open != 0 {
						t.Errorf("%d connections are still open", open)
					}
				})
			})
		}
	}
}

func TestManyChangesOfOneJobAreOneForASlowReader(t *testing.T) {
	const times = 1000
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		sent := 0
		again := make(chan struct{})
		plane := &plane{jobs: func(ctx context.Context, _ int, stream jobsStream) error {
			named(stream, "")
			for range times {
				if err := stream.Send(&tsunev1.WatchJobsResponse{JobId: "j_1"}); err != nil {
					return err
				}
				named(stream, "j_2", "j_3")
				sent++
			}
			<-again
			named(stream, "j_2")
			return untilTheClientLeaves(ctx)
		}}
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		synctest.Wait()
		if sent != times {
			t.Fatalf("the server sent %d of %d rounds, want the watch to read on while nobody asks", sent, times)
		}
		update := next(t, watch)
		if !update.ReadAgain || update.Connection.State != jobclient.Connected || len(update.Changed) > 3 || len(slices.Compact(slices.Sorted(slices.Values(update.Changed)))) != len(update.Changed) {
			t.Errorf("the update has %d changes, want each of the three jobs at most once", len(update.Changed))
		}
		close(again)
		if update := next(t, watch); !slices.Equal(update.Changed, []string{"j_2"}) || update.ReadAgain {
			t.Errorf("the next update is %+v, want only the job that changed again", update)
		}
	})
}

func TestANewConnectionThatNobodySawStillSaysToReadAgain(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{jobs: func(ctx context.Context, connection int, stream jobsStream) error {
			named(stream, "")
			if connection == 2 {
				time.Sleep(time.Minute)
				return breaks()
			}
			if connection == 3 {
				time.Sleep(30 * time.Second)
				named(stream, "j_9")
				beats(ctx, stream, 30*time.Second, time.Hour)
				return nil
			}
			time.Sleep(time.Second)
			return breaks()
		}}
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		until(t, watch, func(update jobclient.JobsUpdate) bool { return update.ReadAgain })
		time.Sleep(20 * time.Minute)
		if update := next(t, watch); !update.ReadAgain || update.Connection != (jobclient.Connection{State: jobclient.Connected}) {
			t.Errorf("the update is %+v, want the state as it is now, and to read again", update)
		}
	})
}

func TestEachConnectionDialsAgain(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		serves := func(job string) jobclient.Dial {
			return (&plane{jobs: func(_ context.Context, _ int, stream jobsStream) error {
				named(stream, "")
				time.Sleep(time.Second)
				named(stream, job)
				time.Sleep(time.Second)
				return breaks()
			}}).serve(t)
		}
		servers := []jobclient.Dial{serves("j_1"), serves("j_2"), serves("j_3")}
		tries := 0
		watch := jobclient.WatchJobs(ctx, func(ctx context.Context) (jobclient.Streams, error) {
			tries++
			return servers[(tries-1)%len(servers)](ctx)
		}, endsWhenGone)
		for _, want := range []string{"j_1", "j_2", "j_3"} {
			until(t, watch, func(update jobclient.JobsUpdate) bool { return slices.Contains(update.Changed, want) })
		}
		synctest.Wait()
		if tries != 3 {
			t.Errorf("the watch dialed %d times, want one time for each of three connections", tries)
		}
	})
}

func TestADialThatFailsIsALostConnection(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{
			dials: func(ctx context.Context, try int) error {
				switch try {
				case 1:
					return errors.New("no control plane runs")
				case 2:
					return untilTheClientLeaves(ctx)
				}
				return nil
			},
			jobs: func(ctx context.Context, _ int, stream jobsStream) error {
				named(stream, "")
				return untilTheClientLeaves(ctx)
			},
		}
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		seen := until(t, watch, has(jobclient.Lost))
		if why := seen[len(seen)-1].Connection.Why; why == nil || !strings.Contains(why.Error(), "no control plane runs") {
			t.Errorf("the connection is lost because of %v, want the error of the dial", why)
		}
		hung := time.Now()
		until(t, watch, has(jobclient.Lost))
		if after := time.Since(hung); after < 90*time.Second || after > 95*time.Second {
			t.Errorf("a dial that hangs is lost after %s, want about 1m30s", after)
		}
		until(t, watch, func(update jobclient.JobsUpdate) bool { return update.ReadAgain })
	})
}

func TestAnErrorOfTheDialThatNoTryCanRepairEndsTheWatch(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{
			dials: func(_ context.Context, try int) error {
				if try == 1 {
					return nil
				}
				return connect.NewError(connect.CodeNotFound, errors.New("the revision is too old"))
			},
			jobs: func(context.Context, int, jobsStream) error { return breaks() },
		}
		if err := <-inBackground(jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)); !isGone(err) || len(plane.tries()) != 2 {
			t.Errorf("the watch ends after %d tries with %v, want the error of the second dial", len(plane.tries()), err)
		}
		requireNoGoroutineOfAWatch(t)
	})
}

func TestTheEndOfAWatchIsDecidedWithWhetherAConnectionWorked(t *testing.T) {
	onFakeClock(t, time.Hour, func(t *testing.T, ctx context.Context) {
		plane := &plane{
			dials: func(_ context.Context, try int) error {
				if try == 2 || try == 3 {
					return nil
				}
				return errors.New("no route")
			},
			jobs: func(_ context.Context, connection int, stream jobsStream) error {
				if connection == 2 {
					named(stream, "")
				}
				return breaks()
			},
		}
		var told []bool
		ends := func(_ error, worked bool) bool {
			told = append(told, worked)
			return len(told) == 4
		}
		<-inBackground(jobclient.WatchJobs(ctx, plane.serve(t), ends))
		if want := []bool{false, false, true, true}; !slices.Equal(told, want) {
			t.Errorf("a connection worked before each loss: %v, want %v", told, want)
		}
	})
}

func TestACancelDropsTheUpdatesThatNobodyRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		plane := &plane{jobs: func(ctx context.Context, _ int, stream jobsStream) error {
			named(stream, "", "j_1")
			return untilTheClientLeaves(ctx)
		}}
		watch := jobclient.WatchJobs(ctx, plane.serve(t), endsWhenGone)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if update, err := watch.Next(); !errors.Is(err, context.Canceled) {
			t.Errorf("Next gives %+v and %v, want only the cancel", update, err)
		}
	})
}
