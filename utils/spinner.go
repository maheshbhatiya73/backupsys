package utils

import (
	"fmt"
	"sync"
	"time"
)

type Spinner struct {
	stop   chan struct{}
	wg     sync.WaitGroup
	frames []rune
}

func NewSpinner() *Spinner {
	frames := []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}
	return &Spinner{stop: make(chan struct{}), frames: frames}
}

func (s *Spinner) Start(prefix string) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		i := 0
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				fmt.Printf("\r%s %c", prefix, s.frames[i%len(s.frames)])
				i++
			}
		}
	}()
}

func (s *Spinner) StopAndClear() {
	close(s.stop)
	s.wg.Wait()
	fmt.Print("\r")
}
