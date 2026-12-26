package jobclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobclient"
)

func TestLargeEventsDoNotPileUpAndTheWaitForTheCallerIsNoLoss(t *testing.T) {
	const last, size, most = 40, 1 << 20, 12
	onFakeClock(t, 24*time.Hour, func(t *testing.T, ctx context.Context) {
		sent := 0
		plane := &plane{job: func(ctx context.Context, _ int, _ *int64, stream jobStream) error {
			_ = stream.Send(&tsunev1.WatchJobResponse{})
			for seq := int64(1); seq <= last; seq++ {
				large := event(seq)
				large.Event.Body = strings.Repeat("x", size)
				if err := stream.Send(large); err != nil {
					return err
				}
				sent++
			}
			return untilTheClientLeaves(ctx)
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, new(int64(0)), endsWhenGone)
		time.Sleep(time.Hour)
		synctest.Wait()
		if sent == 0 || sent > most {
			t.Fatalf("the watch took %d events of 1 MiB while nobody asked, want some and at most %d", sent, most)
		}
		got := 0
		for got < last {
			got += len(next(t, watch).Events)
		}
		if tries := len(plane.tries()); got != last || tries != 1 {
			t.Errorf("a slow reader gets %d events over %d connections, want %d over one", got, tries, last)
		}
	})
}

func TestACancelEndsAWatchThatWaitsForItsCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		plane := &plane{job: func(_ context.Context, _ int, _ *int64, stream jobStream) error {
			_ = stream.Send(&tsunev1.WatchJobResponse{})
			for seq := int64(1); ; seq++ {
				if err := stream.Send(event(seq)); err != nil {
					return err
				}
			}
		}}
		watch := jobclient.WatchJob(ctx, plane.serve(t), watchedJob, new(int64(0)), endsWhenGone)
		time.Sleep(time.Hour)
		cancel()
		requireNoGoroutineOfAWatch(t)
		if update, err := watch.Next(); !errors.Is(err, context.Canceled) {
			t.Errorf("Next gives %d events and %v, want only the cancel", len(update.Events), err)
		}
	})
}
