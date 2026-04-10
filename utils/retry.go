package utils

import (
	"context"
	"time"
)

func Retry(ctx context.Context, attempts int, baseSleep time.Duration, fn func() error) error {
	sleep := baseSleep
	var err error
	for i := 0; i < attempts; i++ {
		if err = fn(); err == nil {
			return nil
		}
		select {
		case <-time.After(sleep):
			sleep *= 2
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}
