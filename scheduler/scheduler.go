package scheduler

import (
	"context"
	"math/rand"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type Job func(context.Context) error

type Options struct {
	Name      string
	Timezone  *time.Location
	Immediate bool
	NoOverlap bool
	Jitter    time.Duration
	Debug     bool
	Logger    *zerolog.Logger
}

func Start(spec string, job Job) (*cron.Cron, error) {
	opts := Options{
		Name:      "job",
		Timezone:  time.Local,
		NoOverlap: true, // safer default
		Jitter:    0,
		Debug:     false,
		Logger:    nil,
	}
	c, _, err := StartWithOptions(spec, job, opts)
	return c, err
}

func StartWithOptions(spec string, job Job, opts Options) (*cron.Cron, cron.EntryID, error) {
	logger := opts.Logger
	if logger == nil {
		l := log.Logger
		logger = &l
	}

	loc := opts.Timezone
	if loc == nil {
		loc = time.Local
	}

	wrappers := []cron.JobWrapper{
		cron.Recover(cron.DefaultLogger),
	}
	if opts.NoOverlap {
		wrappers = append([]cron.JobWrapper{cron.SkipIfStillRunning(cron.DefaultLogger)}, wrappers...)
	}

	c := cron.New(
		cron.WithSeconds(),
		cron.WithLocation(loc),
		cron.WithChain(wrappers...),
	)

	spec = resolveSpec(spec)

	wrapped := func() {
		start := time.Now()

		if opts.Jitter > 0 {
			j := time.Duration(rand.Int63n(int64(opts.Jitter)))
			if opts.Debug {
				logger.Debug().Str("job", opts.Name).Dur("jitter", j).Msg("scheduler: applying jitter")
			}
			time.Sleep(j)
		}

		ctx := context.Background()
		if opts.Debug {
			logger.Debug().Str("job", opts.Name).Time("start", start).Msg("scheduler: run begin")
		}

		if err := job(ctx); err != nil {
			logger.Error().
				Str("job", opts.Name).
				Err(err).
				Dur("took", time.Since(start)).
				Msg("scheduler: run failed")
			return
		}

		logger.Info().
			Str("job", opts.Name).
			Dur("took", time.Since(start)).
			Msg("scheduler: run success")
	}

	entryID, err := c.AddFunc(spec, wrapped)
	if err != nil {
		return nil, 0, err
	}
	c.Start()

	if opts.Immediate {
		go wrapped()
	}

	return c, entryID, nil
}

func SpecFromKeyword(k string) string {
	switch k {
	case "daily":
		return "0 0 2 * * *" // 02:00 daily
	case "weekly":
		return "0 0 3 * * 0" // Sun 03:00
	case "hourly":
		return "0 0 * * * *" // top of every hour
	case "monthly":
		return "0 0 4 1 * *"
	case "manual", "":
		return ""
	default:
		return k
	}
}

func resolveSpec(s string) string {
	if s == "" {
		return ""
	}
	kw := SpecFromKeyword(s)
	if kw != "" && kw != s {
		return kw
	}
	return s
}

func Stop(c *cron.Cron) {
	if c != nil {
		ctx := c.Stop()
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

func init() {
	rand.Seed(time.Now().UnixNano())
}
