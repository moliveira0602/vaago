package analytics

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
)

// PurgeArgs é o job diário que apaga eventos com mais de RetentionDays.
type PurgeArgs struct{}

func (PurgeArgs) Kind() string { return "analytics_purge" }

type PurgeWorker struct {
	river.WorkerDefaults[PurgeArgs]
	Store  *Store
	Logger *slog.Logger
}

func (w *PurgeWorker) Work(ctx context.Context, _ *river.Job[PurgeArgs]) error {
	n, err := w.Store.Purge(ctx, time.Now())
	if err != nil {
		return err
	}
	if n > 0 && w.Logger != nil {
		w.Logger.Info("eventos de analytics antigos removidos", "total", n)
	}
	return nil
}

func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return PurgeArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
	}
}
